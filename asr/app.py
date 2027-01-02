"""FastAPI application for the PC-local ASR service.

Endpoints:
  GET  /health          -> {"ok": true, "model": "...", "device": "..."}
  POST /v1/transcribe   ?start_ms=&window_ms=3000&rate=48000&channels=1&language=auto
                        body: raw S16LE interleaved PCM (audio/L16)
                        -> {"status": 0|1|2, "text": "...", "language": "zh|en",
                            "window_start_ms": ..., "window_end_ms": ..., "error": ""}

status: 0 = transcription OK, 1 = error (error message set), 2 = no speech / empty text.
All /v1/transcribe responses are HTTP 200 JSON envelopes (UTF-8, no ASCII escaping);
clients dispatch on the `status` field.
"""

from __future__ import annotations

import json
from typing import Any

import numpy as np
from fastapi import FastAPI, Request
from fastapi.responses import JSONResponse
from starlette.concurrency import run_in_threadpool

from . import __version__
from .audio import (
    SILENCE_RMS_THRESHOLD,
    AudioFormatError,
    is_silent,
    parse_pcm,
    resample_to_16k,
)
from .backend import (
    ASRBackend,
    create_backend,
    normalize_language,
)
from .config import Settings

DEFAULT_WINDOW_MS = 3000
DEFAULT_RATE = 48000
DEFAULT_CHANNELS = 1
DEFAULT_LANGUAGE = "auto"
ALLOWED_LANGUAGES = ("auto", "zh", "en")
MIN_RATE = 4000
MAX_RATE = 192000
MIN_WINDOW_MS = 1
MAX_WINDOW_MS = 30000
MAX_BODY_BYTES = 16 * 1024 * 1024
ALLOWED_CONTENT_TYPES = ("audio/l16", "application/octet-stream", "")


class Utf8JSONResponse(JSONResponse):
    """JSON response encoded as UTF-8 without \\uXXXX escaping (Chinese text readable)."""

    media_type = "application/json; charset=utf-8"

    def render(self, content: Any) -> bytes:
        return json.dumps(
            content,
            ensure_ascii=False,
            allow_nan=False,
            separators=(",", ":"),
        ).encode("utf-8")


def envelope(
    status: int,
    *,
    text: str = "",
    language: str = "",
    window_start_ms: int = 0,
    window_end_ms: int = 0,
    error: str = "",
) -> dict:
    return {
        "status": int(status),
        "text": text,
        "language": language,
        "window_start_ms": int(window_start_ms),
        "window_end_ms": int(window_end_ms),
        "error": error,
    }


def _error(
    message: str,
    start_ms: int = 0,
    end_ms: int | None = None,
    language: str = "",
) -> Utf8JSONResponse:
    if end_ms is None:
        end_ms = start_ms
    return Utf8JSONResponse(
        envelope(
            1,
            text="",
            language=language,
            window_start_ms=start_ms,
            window_end_ms=end_ms,
            error=message,
        )
    )


def _parse_int(raw: str | None, name: str) -> int:
    if raw is None:
        raise ValueError(f"missing query parameter: {name}")
    s = raw.strip()
    if not s:
        raise ValueError(f"empty query parameter: {name}")
    try:
        return int(s)
    except ValueError:
        raise ValueError(f"query parameter {name} must be an integer, got {raw!r}") from None


def create_app(backend: ASRBackend | None = None, settings: Settings | None = None) -> FastAPI:
    settings = settings or Settings.from_env()
    if backend is None:
        backend = create_backend(
            engine=settings.engine,
            model=settings.model,
            device=settings.device,
            compute_type=settings.compute_type,
            beam_size=settings.beam_size,
            cpu_threads=settings.cpu_threads,
        )

    app = FastAPI(
        title="Zynq Audio Studio ASR service",
        description="PC-local speech recognition service for live lyrics/subtitles (zh/en).",
        version=__version__,
    )
    app.state.settings = settings
    app.state.backend = backend

    @app.get("/health")
    def health() -> dict:
        info = backend.info()
        return {
            "ok": True,
            "model": str(info.get("model", settings.model)),
            "device": str(info.get("device", settings.device)),
        }

    @app.post("/v1/transcribe")
    async def transcribe(request: Request) -> Utf8JSONResponse:
        start_ms = 0
        try:
            qp = request.query_params
            raw_start = qp.get("start_ms")
            if raw_start is None:
                return _error("missing required query parameter: start_ms")
            try:
                start_ms = _parse_int(raw_start, "start_ms")
            except ValueError as exc:
                return _error(str(exc))
            if start_ms < 0:
                return _error(f"start_ms must be >= 0, got {start_ms}", start_ms)

            try:
                window_ms = _parse_int(qp.get("window_ms", str(DEFAULT_WINDOW_MS)), "window_ms")
                if not (MIN_WINDOW_MS <= window_ms <= MAX_WINDOW_MS):
                    raise ValueError(
                        f"window_ms must be in [{MIN_WINDOW_MS}, {MAX_WINDOW_MS}], got {window_ms}"
                    )
                rate = _parse_int(qp.get("rate", str(DEFAULT_RATE)), "rate")
                if not (MIN_RATE <= rate <= MAX_RATE):
                    raise ValueError(f"rate must be in [{MIN_RATE}, {MAX_RATE}], got {rate}")
                channels = _parse_int(qp.get("channels", str(DEFAULT_CHANNELS)), "channels")
                if channels not in (1, 2):
                    raise ValueError(f"channels must be 1 or 2, got {channels}")
                language = (qp.get("language", DEFAULT_LANGUAGE) or DEFAULT_LANGUAGE).strip().lower()
                if language not in ALLOWED_LANGUAGES:
                    raise ValueError(
                        f"unsupported language {language!r}; allowed values: auto, zh, en"
                    )
            except ValueError as exc:
                return _error(str(exc), start_ms)

            forced_lang = language if language != "auto" else ""
            ctype_raw = request.headers.get("content-type", "")
            ctype = ctype_raw.split(";", 1)[0].strip().lower()
            if ctype not in ALLOWED_CONTENT_TYPES:
                return _error(
                    f"unsupported content-type {ctype_raw!r}; expected audio/L16",
                    start_ms,
                    language=forced_lang,
                )

            try:
                raw = await request.body()
            except Exception as exc:
                return _error(f"failed to read request body: {exc}", start_ms, language=forced_lang)
            if len(raw) == 0:
                return _error("empty audio body", start_ms, language=forced_lang)
            if len(raw) > MAX_BODY_BYTES:
                return _error(
                    f"audio body too large: {len(raw)} bytes exceeds {MAX_BODY_BYTES}",
                    start_ms,
                    language=forced_lang,
                )

            try:
                pcm = parse_pcm(raw, rate=rate, channels=channels, max_window_ms=window_ms)
            except AudioFormatError as exc:
                return _error(str(exc), start_ms, language=forced_lang)
            window_end_ms = start_ms + pcm.duration_ms

            if is_silent(pcm.mono, SILENCE_RMS_THRESHOLD):
                return Utf8JSONResponse(
                    envelope(
                        2,
                        text="",
                        language=forced_lang,
                        window_start_ms=start_ms,
                        window_end_ms=window_end_ms,
                        error="",
                    )
                )

            try:
                audio16 = resample_to_16k(pcm.mono, rate)
            except AudioFormatError as exc:
                return _error(str(exc), start_ms, window_end_ms, forced_lang)

            try:
                result = await run_in_threadpool(backend.transcribe, audio16, language)
            except Exception as exc:
                return _error(
                    f"asr backend error: {exc}",
                    start_ms,
                    window_end_ms,
                    forced_lang,
                )

            text = (result.text or "").strip()
            if language != "auto":
                out_lang = language
            else:
                out_lang = normalize_language(result.language or "")

            if not text:
                return Utf8JSONResponse(
                    envelope(
                        2,
                        text="",
                        language=out_lang,
                        window_start_ms=start_ms,
                        window_end_ms=window_end_ms,
                        error="",
                    )
                )
            return Utf8JSONResponse(
                envelope(
                    0,
                    text=text,
                    language=out_lang,
                    window_start_ms=start_ms,
                    window_end_ms=window_end_ms,
                    error="",
                )
            )
        except Exception as exc:  # defensive: never leak a non-envelope 500 on transcribe
            return _error(f"internal error: {exc}", start_ms)

    return app


app = create_app()
