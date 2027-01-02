"""Tests for backends and configuration (no model download required)."""

from __future__ import annotations

import numpy as np
import pytest

from asr import server
from asr.app import create_app
from asr.backend import (
    ASRBackend,
    WHISPER_DECODE_OPTIONS,
    WHISPER_VAD_PARAMETERS,
    BackendError,
    MockBackend,
    TranscriptionResult,
    WhisperBackend,
    create_backend,
    filter_segment_texts,
    is_known_hallucination_text,
    normalize_language,
    segment_should_keep,
)
from asr.config import Settings


def test_normalize_language():
    assert normalize_language("zh") == "zh"
    assert normalize_language("zh-CN") == "zh"
    assert normalize_language("ZH_cn") == "zh"
    assert normalize_language("chinese") == "zh"
    assert normalize_language("en") == "en"
    assert normalize_language("en-US") == "en"
    assert normalize_language("ja") == "ja"
    assert normalize_language("") == ""


def test_mock_backend_is_protocol_and_queues():
    backend = MockBackend(
        responses=[TranscriptionResult("你好世界", "zh"), TranscriptionResult("hello", "en")],
        default_text="fallback",
        default_language="en",
    )
    assert isinstance(backend, ASRBackend)
    audio = np.zeros(16000, dtype=np.float32)
    r1 = backend.transcribe(audio, "auto")
    assert (r1.text, r1.language) == ("你好世界", "zh")
    r2 = backend.transcribe(audio, "en")
    assert (r2.text, r2.language) == ("hello", "en")
    r3 = backend.transcribe(audio, "auto")
    assert (r3.text, r3.language) == ("fallback", "en")
    assert len(backend.calls) == 3
    assert backend.calls[0].samples == 16000
    assert backend.calls[0].duration_s == 1.0
    assert backend.info() == {"engine": "mock", "model": "mock", "device": "mock"}


def test_mock_backend_failure():
    backend = MockBackend(fail_with=BackendError("boom"))
    with pytest.raises(BackendError):
        backend.transcribe(np.ones(16000, dtype=np.float32) * 0.1, "auto")


def test_whisper_backend_lazy_info_cpu():
    backend = WhisperBackend(model="tiny", device="cpu", compute_type=None)
    assert backend._model is None  # model not loaded on construction
    info = backend.info()
    assert info == {
        "engine": "faster-whisper",
        "model": "tiny",
        "device": "cpu",
        "compute_type": "int8",
    }
    assert backend._model is None


def test_whisper_backend_info_cuda_and_custom_compute():
    b_cuda = WhisperBackend(model="medium", device="cuda", compute_type=None)
    assert b_cuda.info()["device"] == "cuda"
    assert b_cuda.info()["compute_type"] == "float16"
    b_custom = WhisperBackend(model="small", device="cpu", compute_type="float32")
    assert b_custom.info()["compute_type"] == "float32"


class _FakeSegment:
    def __init__(self, text, no_speech_prob=0.05, avg_logprob=-0.2, compression_ratio=1.2):
        self.text = text
        self.no_speech_prob = no_speech_prob
        self.avg_logprob = avg_logprob
        self.compression_ratio = compression_ratio


class _FakeInfo:
    language = "zh"


class _FakeModel:
    def __init__(self, segments):
        self._segments = segments
        self.kwargs = None

    def transcribe(self, audio, **kwargs):
        self.kwargs = kwargs
        return iter(self._segments), _FakeInfo()


def test_whisper_transcribe_enables_vad_and_decode_guards():
    model = _FakeModel(
        [
            _FakeSegment(" 歌词第一句"),
            _FakeSegment("优优独播剧场——YoYo Television Series Exclusive", no_speech_prob=0.2, avg_logprob=-0.3),
            _FakeSegment(" 歌词第二句"),
        ]
    )
    backend = WhisperBackend(model="tiny", device="cpu", compute_type="int8")
    backend._model = model
    result = backend.transcribe(np.zeros(16000, dtype=np.float32), "auto")
    assert result.text == "歌词第一句 歌词第二句"
    assert result.language == "zh"
    assert model.kwargs["vad_filter"] is True
    assert model.kwargs["vad_parameters"] == WHISPER_VAD_PARAMETERS
    assert model.kwargs["vad_parameters"]["threshold"] < 0.5
    assert model.kwargs["condition_on_previous_text"] is False
    assert model.kwargs["repetition_penalty"] > 1.0
    assert model.kwargs["no_repeat_ngram_size"] >= 6
    for key in ("compression_ratio_threshold", "log_prob_threshold", "no_speech_threshold"):
        assert model.kwargs[key] == WHISPER_DECODE_OPTIONS[key]


def test_segment_should_keep_filters_hallucinations_and_low_confidence():
    assert segment_should_keep(
        "正常歌词", no_speech_prob=0.1, avg_logprob=-0.3, compression_ratio=1.2
    )
    assert segment_should_keep("没有置信度字段的文本")
    # Quiet singing with a moderate no-speech probability but good logprob stays.
    assert segment_should_keep("轻声唱段", no_speech_prob=0.7, avg_logprob=-0.2)
    assert not segment_should_keep("   ")
    assert not segment_should_keep("纯伴奏", avg_logprob=-1.5)
    assert not segment_should_keep("重复重复重复", compression_ratio=3.0)
    assert not segment_should_keep("疑似静音", no_speech_prob=0.9, avg_logprob=-0.6)
    assert not segment_should_keep("字幕志愿者 杨茜茜")
    assert not segment_should_keep("请不吝点赞 订阅 转发 打赏支持明镜与点点栏目")
    assert is_known_hallucination_text("优优独播剧场——YoYo Television Series Exclusive")
    assert not is_known_hallucination_text("我就这一颗心")
    assert filter_segment_texts(
        [
            _FakeSegment(" 好"),
            _FakeSegment("优优独播剧场", no_speech_prob=0.9, avg_logprob=-0.8),
            _FakeSegment(" 的"),
        ]
    ) == "好 的"


def test_whisper_backend_auto_device_info():
    backend = WhisperBackend(model="small", device="auto")
    info = backend.info()
    assert info["model"] == "small"
    assert info["device"] in ("cpu", "cuda", "auto")
    assert backend._model is None


def test_create_backend_dispatch():
    assert isinstance(create_backend("mock"), MockBackend)
    w = create_backend("whisper", model="base", device="cpu", compute_type="int8")
    assert isinstance(w, WhisperBackend)
    assert w.model_name == "base"
    default = create_backend()
    assert isinstance(default, WhisperBackend)
    assert default.model_name == "large-v3"
    assert default.device_cfg == "auto"
    assert default.beam_size == 5
    with pytest.raises(ValueError):
        create_backend("unknown")


def test_settings_defaults_and_env():
    s = Settings.from_env({})
    assert s.model == "large-v3"
    assert s.device == "auto"
    assert s.compute_type is None
    assert s.engine == "whisper"
    assert s.host == "0.0.0.0"
    assert s.port == 8765
    assert s.beam_size == 5

    s2 = Settings.from_env(
        {
            "ASR_MODEL": "medium",
            "ASR_DEVICE": "CUDA",
            "ASR_COMPUTE_TYPE": "float16",
            "ASR_HOST": "192.168.7.1",
            "ASR_PORT": "9000",
            "ASR_ENGINE": "mock",
            "ASR_BEAM_SIZE": "1",
            "ASR_CPU_THREADS": "4",
        }
    )
    assert s2.model == "medium"
    assert s2.device == "cuda"
    assert s2.compute_type == "float16"
    assert s2.host == "192.168.7.1"
    assert s2.port == 9000
    assert s2.engine == "mock"
    assert s2.cpu_threads == 4

    s3 = s.with_overrides(port=8766, model="base", compute_type=None, device=None)
    assert s3.port == 8766
    assert s3.model == "base"
    assert s3.compute_type is None
    assert s3.device == "auto"


@pytest.mark.parametrize(
    "env",
    [
        {"ASR_DEVICE": "tpu"},
        {"ASR_ENGINE": "nope"},
        {"ASR_MODEL": "  "},
        {"ASR_PORT": "0"},
        {"ASR_PORT": "70000"},
        {"ASR_PORT": "abc"},
        {"ASR_BEAM_SIZE": "0"},
        {"ASR_CPU_THREADS": "-1"},
    ],
)
def test_settings_rejects_invalid(env):
    with pytest.raises(ValueError):
        Settings.from_env(env)


def test_settings_with_overrides_rejects_unknown_key():
    with pytest.raises(ValueError):
        Settings().with_overrides(bogus=1)


def test_server_cli_parser():
    parser = server.build_parser()
    args = parser.parse_args(
        [
            "--host", "127.0.0.1",
            "--port", "8765",
            "--model", "base",
            "--device", "cpu",
            "--compute-type", "int8",
            "--engine", "mock",
            "--beam-size", "2",
            "--cpu-threads", "2",
        ]
    )
    assert args.host == "127.0.0.1"
    assert args.port == 8765
    assert args.model == "base"
    assert args.device == "cpu"
    assert args.compute_type == "int8"
    assert args.engine == "mock"
    assert args.beam_size == 2
    assert args.cpu_threads == 2
    defaults = parser.parse_args([])
    assert defaults.model is None and defaults.port is None


def test_health_with_whisper_backend_no_model_load():
    from fastapi.testclient import TestClient

    backend = WhisperBackend(model="tiny", device="cpu", compute_type="int8")
    app = create_app(backend=backend, settings=Settings(engine="mock"))
    client = TestClient(app)
    resp = client.get("/health")
    assert resp.status_code == 200
    assert resp.json() == {"ok": True, "model": "tiny", "device": "cpu"}
    assert backend._model is None
