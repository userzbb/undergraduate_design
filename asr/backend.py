"""Pluggable ASR backends: faster-whisper (real) and deterministic mock (tests/dev)."""

from __future__ import annotations

import threading
from dataclasses import dataclass
from typing import Protocol, runtime_checkable

import numpy as np

from .config import DEFAULT_BEAM_SIZE, DEFAULT_DEVICE, DEFAULT_MODEL
from .cuda_runtime import configure_cuda_runtime, registered_cuda_dll_dirs

TARGET_RATE = 16000

# Silero VAD parameters used to skip music/silence windows before decode.
# threshold is lower than the 0.5 speech default so quiet sung vocals still
# count as speech; short pauses split phrases without cutting syllables.
WHISPER_VAD_PARAMETERS = {
    "threshold": 0.4,
    "min_speech_duration_ms": 100,
    "min_silence_duration_ms": 500,
    "speech_pad_ms": 200,
}

# Decode guards against Whisper repetition loops and silence hallucinations.
# condition_on_previous_text stays off so one hallucinated window cannot seed
# the next 10 s window; no_repeat_ngram_size=8 allows doubled 4-7 token lyric
# phrases while blocking longer loops; the client collapses remaining repeats.
# (hallucination_silence_threshold only takes effect with word_timestamps,
# which is too costly for rolling 10 s windows.)
WHISPER_DECODE_OPTIONS = {
    "condition_on_previous_text": False,
    "repetition_penalty": 1.05,
    "no_repeat_ngram_size": 8,
    "compression_ratio_threshold": 2.4,
    "log_prob_threshold": -1.0,
    "no_speech_threshold": 0.6,
}

# Result-layer guard thresholds applied per decoded segment.
WHISPER_SEGMENT_NO_SPEECH_THRESHOLD = 0.6
WHISPER_SEGMENT_LOG_PROB_THRESHOLD = -1.0
WHISPER_SEGMENT_COMPRESSION_RATIO_THRESHOLD = 2.4
WHISPER_SEGMENT_NO_SPEECH_LOG_PROB_FLOOR = -0.5

# Subtitle-credit / boilerplate strings Whisper emits on music and silence.
# Matched after removing whitespace and case, so spacing variants still hit.
# Real lyrics never contain these, so a segment carrying one is dropped.
_WHISPER_HALLUCINATION_MARKERS = (
    "字幕志愿者",
    "优优独播剧场",
    "yoyotelevisionseriesexclusive",
    "请不吝点赞",
    "明镜与点点栏目",
    "amara.org",
)


def normalize_for_marker(text: str) -> str:
    """Lower-case text and drop all whitespace for marker matching."""
    return "".join((text or "").casefold().split())


def is_known_hallucination_text(text: str) -> bool:
    """Report whether text carries a known Whisper subtitle-credit hallucination."""
    norm = normalize_for_marker(text)
    if not norm:
        return False
    return any(marker in norm for marker in _WHISPER_HALLUCINATION_MARKERS)


def segment_should_keep(
    text: str,
    no_speech_prob: float | None = None,
    avg_logprob: float | None = None,
    compression_ratio: float | None = None,
) -> bool:
    """Conservative per-segment filter for decoded Whisper segments.

    Drops empty text, known subtitle-credit hallucinations, very low
    confidence segments, repetitive/over-compressed (looping) segments, and
    segments that look like non-speech with low confidence. Missing metrics
    (None) are treated as unknown rather than failing the segment.
    """
    t = (text or "").strip()
    if not t:
        return False
    if is_known_hallucination_text(t):
        return False
    if avg_logprob is not None and avg_logprob < WHISPER_SEGMENT_LOG_PROB_THRESHOLD:
        return False
    if (
        compression_ratio is not None
        and compression_ratio > WHISPER_SEGMENT_COMPRESSION_RATIO_THRESHOLD
    ):
        return False
    if (
        no_speech_prob is not None
        and no_speech_prob > WHISPER_SEGMENT_NO_SPEECH_THRESHOLD
        and (
            avg_logprob is None
            or avg_logprob < WHISPER_SEGMENT_NO_SPEECH_LOG_PROB_FLOOR
        )
    ):
        return False
    return True


def filter_segment_texts(segments) -> str:
    """Join the text of segments that pass segment_should_keep."""
    kept = []
    for seg in segments:
        text = getattr(seg, "text", "") or ""
        if segment_should_keep(
            text,
            no_speech_prob=getattr(seg, "no_speech_prob", None),
            avg_logprob=getattr(seg, "avg_logprob", None),
            compression_ratio=getattr(seg, "compression_ratio", None),
        ):
            kept.append(text)
    return "".join(kept).strip()


class BackendError(RuntimeError):
    """Raised when the ASR engine fails to load or transcribe."""


@dataclass
class TranscriptionResult:
    text: str = ""
    language: str = ""


def normalize_language(code: str) -> str:
    """Normalize a detected language code to 'zh' / 'en' (or the base code)."""
    c = (code or "").strip().lower().replace("_", "-")
    if not c:
        return ""
    base = c.split("-", 1)[0]
    if base in ("zh", "cmn", "yue", "chinese"):
        return "zh"
    if base in ("en", "english"):
        return "en"
    return base


@runtime_checkable
class ASRBackend(Protocol):
    def transcribe(self, audio: np.ndarray, language: str) -> TranscriptionResult:
        """Transcribe 16 kHz mono float32 audio. `language` is 'auto', 'zh' or 'en'."""
        ...

    def info(self) -> dict:
        """Engine metadata: at least engine/model/device."""
        ...


@dataclass
class MockCall:
    samples: int
    duration_s: float
    language: str
    rms: float
    peak: float


class MockBackend:
    """Deterministic backend for tests and offline development; no model required."""

    def __init__(
        self,
        responses: list[TranscriptionResult] | None = None,
        default_text: str = "hello world",
        default_language: str = "en",
        fail_with: Exception | None = None,
    ):
        self._responses = list(responses or [])
        self.default_text = default_text
        self.default_language = default_language
        self.fail_with = fail_with
        self.calls: list[MockCall] = []
        self.received_audio: list[np.ndarray] = []

    def transcribe(self, audio: np.ndarray, language: str) -> TranscriptionResult:
        a = np.asarray(audio, dtype=np.float32).reshape(-1)
        x = a.astype(np.float64)
        sample_rms = float(np.sqrt(np.mean(x * x))) if a.size else 0.0
        peak = float(np.max(np.abs(a))) if a.size else 0.0
        self.calls.append(
            MockCall(
                samples=int(a.size),
                duration_s=a.size / float(TARGET_RATE),
                language=language,
                rms=sample_rms,
                peak=peak,
            )
        )
        self.received_audio.append(a.copy())
        if self.fail_with is not None:
            raise self.fail_with
        if self._responses:
            r = self._responses.pop(0)
            return TranscriptionResult(r.text, r.language)
        return TranscriptionResult(self.default_text, self.default_language)

    def info(self) -> dict:
        return {"engine": "mock", "model": "mock", "device": "mock"}


class WhisperBackend:
    """faster-whisper backend. Model loading is lazy (first transcribe call)."""

    def __init__(
        self,
        model: str = DEFAULT_MODEL,
        device: str = DEFAULT_DEVICE,
        compute_type: str | None = None,
        beam_size: int = DEFAULT_BEAM_SIZE,
        cpu_threads: int = 0,
    ):
        self.model_name = model
        self.device_cfg = device
        self.compute_type_cfg = compute_type
        self.beam_size = int(beam_size)
        self.cpu_threads = int(cpu_threads)
        self._model = None
        self._device: str | None = None
        self._compute_type: str | None = None
        self._load_lock = threading.Lock()
        self._infer_lock = threading.Lock()

    def resolve_device(self) -> str:
        if self.device_cfg != "auto":
            return self.device_cfg
        try:
            import ctranslate2

            return "cuda" if int(ctranslate2.get_cuda_device_count()) > 0 else "cpu"
        except Exception:
            return "auto"

    def resolve_compute_type(self, device: str) -> str:
        if self.compute_type_cfg:
            return self.compute_type_cfg
        return "float16" if device == "cuda" else "int8"

    def _ensure_model(self):
        if self._model is not None:
            return self._model
        with self._load_lock:
            if self._model is None:
                device = self.resolve_device()
                if device == "auto":
                    device = "cpu"
                compute_type = self.resolve_compute_type(device)
                if device == "cuda":
                    configure_cuda_runtime()
                try:
                    from faster_whisper import WhisperModel
                except Exception as exc:  # pragma: no cover - depends on install
                    raise BackendError(
                        f"faster-whisper is not installed: {exc}. "
                        "Install the ASR dependencies with `uv sync --project asr`."
                    ) from exc
                kwargs = {}
                if self.cpu_threads > 0:
                    kwargs["cpu_threads"] = self.cpu_threads
                try:
                    model = WhisperModel(
                        self.model_name,
                        device=device,
                        compute_type=compute_type,
                        **kwargs,
                    )
                except Exception as exc:
                    if device == "cuda":
                        dirs = registered_cuda_dll_dirs()
                        dirs_note = (
                            f"registered CUDA DLL dirs: {dirs}"
                            if dirs
                            else "no nvidia-* CUDA DLL dirs found in site-packages (or CUDA_PATH/bin)"
                        )
                        raise BackendError(
                            f"CUDA init failed while loading Whisper model {self.model_name!r} "
                            f"(device=cuda, compute_type={compute_type}): {exc}. "
                            f"[{dirs_note}] Install the CUDA 12/cuDNN 9 runtime with "
                            "`uv sync --project asr --extra gpu` (nvidia-cublas-cu12 + nvidia-cudnn-cu12), "
                            "or install a system CUDA 12 toolkit + cuDNN 9 and set CUDA_PATH, "
                            "or force CPU with ASR_DEVICE=cpu."
                        ) from exc
                    raise BackendError(
                        f"failed to load Whisper model {self.model_name!r} "
                        f"(device={device}, compute_type={compute_type}): {exc}"
                    ) from exc
                self._model = model
                self._device = device
                self._compute_type = compute_type
        return self._model

    def transcribe(self, audio: np.ndarray, language: str) -> TranscriptionResult:
        model = self._ensure_model()
        lang = None if language == "auto" else language
        x = np.asarray(audio, dtype=np.float32).reshape(-1)
        try:
            with self._infer_lock:
                segments, info = model.transcribe(
                    x,
                    language=lang,
                    beam_size=self.beam_size,
                    vad_filter=True,
                    vad_parameters=dict(WHISPER_VAD_PARAMETERS),
                    **WHISPER_DECODE_OPTIONS,
                )
                text = filter_segment_texts(segments)
        except BackendError:
            raise
        except Exception as exc:
            raise BackendError(f"whisper transcription failed: {exc}") from exc
        detected = normalize_language(getattr(info, "language", "") or "")
        return TranscriptionResult(text=text, language=(lang or detected))

    def info(self) -> dict:
        device = self._device or self.resolve_device()
        if self._compute_type is not None:
            compute_type = self._compute_type
        elif self.compute_type_cfg:
            compute_type = self.compute_type_cfg
        elif device in ("cpu", "cuda"):
            compute_type = self.resolve_compute_type(device)
        else:
            compute_type = "auto"
        return {
            "engine": "faster-whisper",
            "model": self.model_name,
            "device": device,
            "compute_type": compute_type,
        }


def create_backend(
    engine: str = "whisper",
    model: str = DEFAULT_MODEL,
    device: str = DEFAULT_DEVICE,
    compute_type: str | None = None,
    beam_size: int = DEFAULT_BEAM_SIZE,
    cpu_threads: int = 0,
) -> ASRBackend:
    eng = (engine or "").strip().lower()
    if eng == "mock":
        return MockBackend()
    if eng == "whisper":
        return WhisperBackend(
            model=model,
            device=device,
            compute_type=compute_type,
            beam_size=beam_size,
            cpu_threads=cpu_threads,
        )
    raise ValueError(f"unknown ASR engine {engine!r}; expected 'whisper' or 'mock'")
