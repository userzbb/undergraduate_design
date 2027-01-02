"""Unit tests for PCM decoding, channel mixdown, resampling and silence detection."""

from __future__ import annotations

import numpy as np
import pytest

from asr import audio
from asr.tests.helpers import sine_wave


def test_decode_pcm_mono_values():
    raw = np.array([-32768, 0, 32767, 16384], dtype="<i2").tobytes()
    x = audio.decode_pcm(raw, channels=1)
    assert x.dtype == np.float32
    assert x.shape == (4,)
    assert x[0] == pytest.approx(-1.0, abs=1e-6)
    assert x[1] == 0.0
    assert x[2] == pytest.approx(32767 / 32768, abs=1e-6)
    assert x[3] == pytest.approx(0.5, abs=1e-6)


def test_decode_pcm_stereo_averages_channels():
    # frames: (L=10000, R=30000) -> avg 20000; (L=-32768, R=0) -> avg -16384
    raw = np.array([10000, 30000, -32768, 0], dtype="<i2").tobytes()
    x = audio.decode_pcm(raw, channels=2)
    assert x.shape == (2,)
    assert x[0] == pytest.approx(20000 / 32768, abs=1e-6)
    assert x[1] == pytest.approx(-16384 / 32768, abs=1e-6)


def test_decode_pcm_rejects_bad_lengths():
    with pytest.raises(audio.AudioFormatError):
        audio.decode_pcm(b"", channels=1)
    with pytest.raises(audio.AudioFormatError):
        audio.decode_pcm(b"\x01\x02\x03", channels=1)  # odd byte count
    with pytest.raises(audio.AudioFormatError):
        audio.decode_pcm(b"\x00\x00\x00\x00\x00\x00", channels=2)  # 6 bytes, not multiple of 4
    with pytest.raises(audio.AudioFormatError):
        audio.decode_pcm(b"\x00\x00", channels=3)


def test_parse_pcm_duration_rounding_and_window_limit():
    raw = np.zeros(144000, dtype="<i2").tobytes()  # 3 s @ 48 kHz mono
    parsed = audio.parse_pcm(raw, rate=48000, channels=1, max_window_ms=3000)
    assert parsed.n_frames == 144000
    assert parsed.duration_ms == 3000

    raw_small = np.zeros(1000, dtype="<i2").tobytes()
    parsed_small = audio.parse_pcm(raw_small, rate=48000, channels=1, max_window_ms=3000)
    assert parsed_small.duration_ms == 21  # round(1000/48)

    with pytest.raises(audio.AudioFormatError) as ei:
        audio.parse_pcm(raw, rate=48000, channels=1, max_window_ms=2999)
    assert "exceeds window_ms" in str(ei.value)


def test_resample_16k_passthrough():
    x = sine_wave(16000, 0.1, 1000.0)
    y = audio.resample_to_16k(x.astype(np.float32), 16000)
    assert y.dtype == np.float32
    assert np.array_equal(y, x.astype(np.float32))


def test_resample_48k_to_16k_length_and_tone():
    x = sine_wave(48000, 1.0, 1000.0, amp=0.5).astype(np.float32)
    y = audio.resample_to_16k(x, 48000)
    assert y.dtype == np.float32
    assert y.shape == (16000,)
    spec = np.abs(np.fft.rfft(y.astype(np.float64)))
    freqs = np.fft.rfftfreq(y.shape[0], d=1.0 / 16000.0)
    peak = float(freqs[int(np.argmax(spec))])
    assert abs(peak - 1000.0) <= 15.0
    # amplitude preserved (~0.5 -> rms ~0.3536)
    assert audio.rms(y) == pytest.approx(0.5 / np.sqrt(2.0), rel=0.05)


def test_resample_attenuates_above_nyquist():
    # 12 kHz at 48 kHz would alias to 4 kHz if not low-pass filtered before decimation
    x = sine_wave(48000, 0.5, 12000.0, amp=0.5).astype(np.float32)
    y = audio.resample_to_16k(x, 48000)
    assert y.shape == (8000,)
    rms_in = audio.rms(x)
    rms_out = audio.rms(y)
    assert rms_out < rms_in * 10 ** (-30.0 / 20.0)


def test_resample_44100_to_16k():
    x = sine_wave(44100, 0.5, 1000.0, amp=0.5).astype(np.float32)
    y = audio.resample_to_16k(x, 44100)
    assert y.shape == (8000,)
    spec = np.abs(np.fft.rfft(y.astype(np.float64)))
    freqs = np.fft.rfftfreq(y.shape[0], d=1.0 / 16000.0)
    peak = float(freqs[int(np.argmax(spec))])
    assert abs(peak - 1000.0) <= 20.0


def test_resample_8k_upsample_length():
    x = sine_wave(8000, 0.25, 1000.0, amp=0.5).astype(np.float32)
    y = audio.resample_to_16k(x, 8000)
    assert y.shape == (4000,)
    assert y.dtype == np.float32


def test_silence_detection():
    assert audio.is_silent(np.zeros(16000, dtype=np.float32))
    assert audio.is_silent(sine_wave(16000, 0.5, 440.0, amp=1e-5).astype(np.float32))
    assert not audio.is_silent(sine_wave(16000, 0.5, 440.0, amp=0.2).astype(np.float32))


def test_lowpass_filter_dc_gain():
    h = audio._design_lowpass(48000.0, 7200.0)
    assert h.shape == (audio.DOWNSAMPLE_FILTER_TAPS,)
    assert float(h.sum()) == pytest.approx(1.0, abs=1e-12)
    assert np.allclose(h, h[::-1], atol=1e-12)  # symmetric FIR
