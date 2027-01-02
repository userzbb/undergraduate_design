"""Shared test helpers: deterministic PCM synthesis and request posting."""

from __future__ import annotations

import numpy as np


def sine_wave(rate: int, seconds: float, freq: float = 440.0, amp: float = 0.5) -> np.ndarray:
    n = int(round(rate * seconds))
    t = np.arange(n, dtype=np.float64) / float(rate)
    return (amp * np.sin(2.0 * np.pi * freq * t)).astype(np.float64)


def pcm_bytes(signal, channels: int = 1) -> bytes:
    """Encode float mono signal (or [left, right] arrays) to S16LE interleaved bytes."""
    if isinstance(signal, (list, tuple)):
        arr = np.stack([np.asarray(c, dtype=np.float64).reshape(-1) for c in signal], axis=1)
    else:
        arr = np.asarray(signal, dtype=np.float64).reshape(-1, 1)
        if channels == 2:
            arr = np.repeat(arr, 2, axis=1)
    q = np.clip(np.round(arr * 32767.0), -32768, 32767).astype("<i2")
    return q.tobytes()


def sine_pcm(
    rate: int, seconds: float, freq: float = 440.0, amp: float = 0.5, channels: int = 1
) -> bytes:
    return pcm_bytes(sine_wave(rate, seconds, freq, amp), channels=channels)


def silence_pcm(rate: int, seconds: float, channels: int = 1) -> bytes:
    frames = int(round(rate * seconds))
    return bytes(frames * channels * 2)


def transcribe_request(
    client,
    body: bytes,
    *,
    start_ms="1000",
    window_ms="3000",
    rate="48000",
    channels="1",
    language="en",
    content_type="audio/L16",
):
    params = {}
    for key, value in (
        ("start_ms", start_ms),
        ("window_ms", window_ms),
        ("rate", rate),
        ("channels", channels),
        ("language", language),
    ):
        if value is not None:
            params[key] = str(value)
    headers = {}
    if content_type is not None:
        headers["Content-Type"] = content_type
    return client.post("/v1/transcribe", params=params, content=body, headers=headers)
