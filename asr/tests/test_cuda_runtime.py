"""Offline tests for CUDA DLL discovery/registration and GPU load paths (no model download)."""

from __future__ import annotations

import os
from pathlib import Path

import numpy as np
import pytest

from asr import cuda_runtime
from asr.backend import BackendError, WhisperBackend


def _touch(p: Path, data: bytes = b"MZ") -> None:
    p.parent.mkdir(parents=True, exist_ok=True)
    p.write_bytes(data)


def test_find_cuda_dll_dirs_empty(tmp_path, monkeypatch):
    monkeypatch.delenv("CUDA_PATH", raising=False)
    assert cuda_runtime.find_cuda_dll_dirs([tmp_path]) == []


def test_find_cuda_dll_dirs_from_nvidia_wheels(tmp_path, monkeypatch):
    monkeypatch.delenv("CUDA_PATH", raising=False)
    site = tmp_path / "site-packages"
    _touch(site / "nvidia" / "cublas" / "bin" / "cublas64_12.dll")
    _touch(site / "nvidia" / "cublas" / "bin" / "cublasLt64_12.dll")
    _touch(site / "nvidia" / "cudnn" / "bin" / "cudnn64_9.dll")
    _touch(site / "nvidia" / "cuda_nvrtc" / "bin" / "nvrtc64_120_0.dll")
    # empty directory must not be reported
    (site / "nvidia" / "cuda_runtime" / "bin").mkdir(parents=True)
    found = cuda_runtime.find_cuda_dll_dirs([site])
    assert len(found) == 3
    assert any(p.endswith(os.path.join("cublas", "bin")) for p in found)
    assert any(p.endswith(os.path.join("cudnn", "bin")) for p in found)
    assert any(p.endswith(os.path.join("cuda_nvrtc", "bin")) for p in found)
    assert not any(p.endswith(os.path.join("cuda_runtime", "bin")) for p in found)


def test_find_cuda_dll_dirs_cuda_path_fallback(tmp_path, monkeypatch):
    toolkit = tmp_path / "CUDA" / "v12.9"
    _touch(toolkit / "bin" / "cublas64_12.dll")
    monkeypatch.setenv("CUDA_PATH", str(toolkit))
    found = cuda_runtime.find_cuda_dll_dirs([tmp_path / "empty-site"])
    assert found == [str((toolkit / "bin").resolve())]


def test_find_cuda_dll_dirs_dedupes(tmp_path, monkeypatch):
    monkeypatch.delenv("CUDA_PATH", raising=False)
    site = tmp_path / "site-packages"
    _touch(site / "nvidia" / "cublas" / "bin" / "cublas64_12.dll")
    found = cuda_runtime.find_cuda_dll_dirs([site, site])
    assert len(found) == 1


def test_register_cuda_dll_dirs_idempotent_and_prepends_path(tmp_path, monkeypatch):
    d = tmp_path / "nvidia" / "cublas" / "bin"
    _touch(d / "cublas64_12.dll")
    monkeypatch.setattr(cuda_runtime, "_REGISTERED", [])
    monkeypatch.setattr(cuda_runtime, "_REGISTERED_KEYS", set())
    monkeypatch.setattr(cuda_runtime, "_DLL_HANDLES", [])
    monkeypatch.setenv("PATH", "C:\\existing")
    first = cuda_runtime.register_cuda_dll_dirs([str(d), str(d)])
    assert len(first) == 1
    assert first[0] == str(d.resolve())
    second = cuda_runtime.register_cuda_dll_dirs([str(d)])
    assert second == first
    assert os.environ["PATH"].startswith(str(d.resolve()) + os.pathsep)
    assert os.environ["PATH"].count(str(d.resolve())) == 1


def test_configure_cuda_runtime_uses_discovered_dirs(tmp_path, monkeypatch):
    monkeypatch.delenv("CUDA_PATH", raising=False)
    site = tmp_path / "site-packages"
    _touch(site / "nvidia" / "cudnn" / "bin" / "cudnn64_9.dll")
    monkeypatch.setattr(cuda_runtime, "_REGISTERED", [])
    monkeypatch.setattr(cuda_runtime, "_REGISTERED_KEYS", set())
    monkeypatch.setattr(cuda_runtime, "_DLL_HANDLES", [])
    dirs = cuda_runtime.configure_cuda_runtime([site])
    assert len(dirs) == 1
    assert dirs[0].endswith(os.path.join("cudnn", "bin"))


def test_resolve_device_auto_follows_cuda_count(monkeypatch):
    import ctranslate2

    monkeypatch.setattr(ctranslate2, "get_cuda_device_count", lambda: 1)
    assert WhisperBackend(model="medium", device="auto").resolve_device() == "cuda"
    monkeypatch.setattr(ctranslate2, "get_cuda_device_count", lambda: 0)
    assert WhisperBackend(model="medium", device="auto").resolve_device() == "cpu"
    assert WhisperBackend(model="medium", device="cpu").resolve_device() == "cpu"
    assert WhisperBackend(model="medium", device="cuda").resolve_device() == "cuda"


class _Seg:
    text = " fake text"


class _Info:
    language = "en"


class _FakeWhisperModel:
    calls: list = []
    last_transcribe: dict = {}

    def __init__(self, model, device, compute_type, **kwargs):
        _FakeWhisperModel.calls.append(
            {"model": model, "device": device, "compute_type": compute_type, "kwargs": kwargs}
        )

    def transcribe(self, audio, **kwargs):
        _FakeWhisperModel.last_transcribe = {"audio_shape": tuple(audio.shape), **kwargs}
        return iter([_Seg()]), _Info()


def _patch_fake_model(monkeypatch, cls=_FakeWhisperModel):
    import faster_whisper

    _FakeWhisperModel.calls = []
    _FakeWhisperModel.last_transcribe = {}
    monkeypatch.setattr(faster_whisper, "WhisperModel", cls)


def test_auto_device_constructs_cuda_model_with_registered_dlls(monkeypatch):
    import ctranslate2

    monkeypatch.setattr(ctranslate2, "get_cuda_device_count", lambda: 1)
    _patch_fake_model(monkeypatch)
    backend = WhisperBackend(model="medium", device="auto", compute_type=None, beam_size=2)
    assert backend.info()["device"] == "cuda"
    assert backend.info()["compute_type"] == "float16"
    res = backend.transcribe(np.zeros(1600, dtype=np.float32) + 0.1, "auto")
    assert (res.text, res.language) == ("fake text", "en")
    assert len(_FakeWhisperModel.calls) == 1
    call = _FakeWhisperModel.calls[0]
    assert call["model"] == "medium"
    assert call["device"] == "cuda"
    assert call["compute_type"] == "float16"
    assert _FakeWhisperModel.last_transcribe["beam_size"] == 2
    assert _FakeWhisperModel.last_transcribe["condition_on_previous_text"] is False
    assert _FakeWhisperModel.last_transcribe["vad_filter"] is True
    assert _FakeWhisperModel.last_transcribe["vad_parameters"]["threshold"] < 0.5
    assert _FakeWhisperModel.last_transcribe["language"] is None  # auto
    assert backend.info()["device"] == "cuda"


def test_cpu_model_construction_no_cuda(monkeypatch):
    _patch_fake_model(monkeypatch)
    backend = WhisperBackend(model="base", device="cpu", compute_type=None)
    backend.transcribe(np.zeros(1600, dtype=np.float32) + 0.1, "zh")
    call = _FakeWhisperModel.calls[0]
    assert call["device"] == "cpu"
    assert call["compute_type"] == "int8"
    assert _FakeWhisperModel.last_transcribe["language"] == "zh"
    assert backend.info()["compute_type"] == "int8"


def test_cuda_model_load_failure_gives_clear_setup_error(monkeypatch):
    class _CudaBrokenModel:
        def __init__(self, model, device, compute_type, **kwargs):
            raise RuntimeError("Library cublas64_12.dll is not found or cannot be loaded")

    _patch_fake_model(monkeypatch, _CudaBrokenModel)
    backend = WhisperBackend(model="medium", device="cuda", compute_type="float16")
    with pytest.raises(BackendError) as ei:
        backend._ensure_model()
    msg = str(ei.value)
    assert "CUDA init failed" in msg
    assert "cublas64_12.dll" in msg
    assert "--extra gpu" in msg
    assert "nvidia-cublas-cu12" in msg
    assert "ASR_DEVICE=cpu" in msg
    assert "registered CUDA DLL dirs" in msg or "no nvidia-* CUDA DLL dirs found" in msg
    assert backend._model is None


def test_cpu_model_load_failure_not_cuda_message(monkeypatch):
    class _CpuBrokenModel:
        def __init__(self, model, device, compute_type, **kwargs):
            raise RuntimeError("model files missing")

    _patch_fake_model(monkeypatch, _CpuBrokenModel)
    backend = WhisperBackend(model="base", device="cpu", compute_type="int8")
    with pytest.raises(BackendError) as ei:
        backend._ensure_model()
    msg = str(ei.value)
    assert "failed to load Whisper model" in msg
    assert "CUDA init failed" not in msg
    assert "model files missing" in msg
