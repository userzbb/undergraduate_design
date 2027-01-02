"""PCM parsing, channel mixdown, anti-aliased resampling and silence detection.

Pure numpy; S16LE interleaved PCM input -> 16 kHz mono float32 [-1, 1].
"""

from __future__ import annotations

import math
from dataclasses import dataclass

import numpy as np

TARGET_RATE = 16000
SILENCE_RMS_THRESHOLD = 1e-4  # about -80 dBFS; below this the window is treated as no speech
DOWNSAMPLE_FILTER_TAPS = 129
DOWNSAMPLE_CUTOFF_RATIO = 0.45  # cutoff = 0.45 * 16000 Hz = 7200 Hz for anti-aliasing


class AudioFormatError(ValueError):
    """Invalid audio request body or parameters."""


@dataclass
class ParsedPcm:
    mono: np.ndarray  # float32 [-1, 1] at the input rate
    rate: int
    channels: int
    n_frames: int
    duration_ms: int


def decode_pcm(raw: bytes, channels: int) -> np.ndarray:
    """Decode S16LE interleaved PCM to float32 [-1, 1]. Stereo is averaged to mono."""
    if len(raw) == 0:
        raise AudioFormatError("empty audio body")
    if channels not in (1, 2):
        raise AudioFormatError(f"channels must be 1 or 2, got {channels}")
    if len(raw) % 2 != 0:
        raise AudioFormatError(
            f"audio body length {len(raw)} is not even; S16LE requires 2 bytes per sample"
        )
    frame_bytes = 2 * channels
    if len(raw) % frame_bytes != 0:
        raise AudioFormatError(
            f"audio body length {len(raw)} is not a multiple of {frame_bytes} bytes "
            f"(S16LE x {channels} channel(s))"
        )
    pcm = np.frombuffer(raw, dtype="<i2").astype(np.float32) / np.float32(32768.0)
    if channels == 2:
        frames = pcm.reshape(-1, 2)
        mono = frames.mean(axis=1, dtype=np.float32)
    else:
        mono = pcm
    return np.ascontiguousarray(mono, dtype=np.float32)


def parse_pcm(raw: bytes, rate: int, channels: int, max_window_ms: int | None = None) -> ParsedPcm:
    """Validate and decode a raw PCM request body."""
    mono = decode_pcm(raw, channels)
    n_frames = int(mono.shape[0])
    # half-up integer rounding of duration in ms
    duration_ms = (n_frames * 1000 + rate // 2) // rate
    if max_window_ms is not None and duration_ms > max_window_ms:
        raise AudioFormatError(
            f"audio duration {duration_ms} ms exceeds window_ms {max_window_ms}"
        )
    return ParsedPcm(
        mono=mono,
        rate=int(rate),
        channels=int(channels),
        n_frames=n_frames,
        duration_ms=int(duration_ms),
    )


def _design_lowpass(rate: float, cutoff_hz: float, num_taps: int = DOWNSAMPLE_FILTER_TAPS) -> np.ndarray:
    """Windowed-sinc (Hamming) low-pass FIR with unity DC gain."""
    fc = float(cutoff_hz) / float(rate)  # cycles per sample
    n = np.arange(num_taps, dtype=np.float64) - (num_taps - 1) / 2.0
    h = 2.0 * fc * np.sinc(2.0 * fc * n) * np.hamming(num_taps)
    s = float(h.sum())
    if s == 0.0:
        raise AudioFormatError("failed to design resampling filter")
    return h / s


def resample_to_16k(mono: np.ndarray, rate: int) -> np.ndarray:
    """Resample mono float audio at `rate` to 16 kHz float32.

    Downsampling uses a 129-tap Hamming windowed-sinc low-pass at 7.2 kHz
    (anti-aliasing) followed by exact decimation (integer ratios) or linear
    interpolation (fractional ratios). Upsampling (rate < 16 kHz) uses linear
    interpolation. No external DSP dependency.
    """
    x = np.asarray(mono, dtype=np.float32).reshape(-1)
    if rate == TARGET_RATE:
        return np.ascontiguousarray(x, dtype=np.float32)
    if rate <= 0:
        raise AudioFormatError(f"invalid sample rate {rate}")
    n = int(x.shape[0])
    if n == 0:
        raise AudioFormatError("empty audio cannot be resampled")
    xf = x.astype(np.float64)
    if rate > TARGET_RATE:
        cutoff_hz = DOWNSAMPLE_CUTOFF_RATIO * TARGET_RATE
        h = _design_lowpass(float(rate), cutoff_hz)
        xf = np.convolve(xf, h, mode="same")
    n_out = int(round(n * TARGET_RATE / float(rate)))
    if n_out <= 0:
        raise AudioFormatError("audio is too short to resample")
    if rate > TARGET_RATE and rate % TARGET_RATE == 0:
        step = rate // TARGET_RATE
        y = xf[::step]
        if y.shape[0] < n_out:
            y = np.pad(y, (0, n_out - y.shape[0]))
        elif y.shape[0] > n_out:
            y = y[:n_out]
    else:
        pos = np.arange(n_out, dtype=np.float64) * (float(rate) / TARGET_RATE)
        pos = np.clip(pos, 0.0, float(n - 1))
        y = np.interp(pos, np.arange(n, dtype=np.float64), xf)
    return np.ascontiguousarray(y, dtype=np.float32)


def rms(mono: np.ndarray) -> float:
    x = np.asarray(mono, dtype=np.float64).reshape(-1)
    if x.size == 0:
        return 0.0
    return math.sqrt(float(np.mean(x * x)))


def is_silent(mono: np.ndarray, threshold: float = SILENCE_RMS_THRESHOLD) -> bool:
    """True when audio energy is below the silence threshold (no speech / empty)."""
    return rms(mono) < float(threshold)
