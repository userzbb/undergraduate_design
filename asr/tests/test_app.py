"""HTTP API tests for /health and /v1/transcribe using the mock backend."""

from __future__ import annotations

import json

import numpy as np
import pytest
from fastapi.testclient import TestClient

import asr.app as app_module
from asr.app import create_app
from asr.backend import MockBackend, TranscriptionResult
from asr.config import Settings
from asr.tests.helpers import (
    pcm_bytes,
    silence_pcm,
    sine_pcm,
    sine_wave,
    transcribe_request,
)

ENVELOPE_KEYS = {
    "status",
    "text",
    "language",
    "window_start_ms",
    "window_end_ms",
    "error",
}


def make_client(backend=None) -> tuple[TestClient, MockBackend]:
    backend = backend if backend is not None else MockBackend()
    app = create_app(backend=backend, settings=Settings(engine="mock"))
    return TestClient(app), backend


def assert_envelope(resp, status: int | None = None) -> dict:
    assert resp.status_code == 200
    assert resp.headers["content-type"].startswith("application/json")
    assert "charset=utf-8" in resp.headers["content-type"].lower()
    data = resp.json()
    assert set(data.keys()) == ENVELOPE_KEYS
    assert isinstance(data["status"], int)
    assert isinstance(data["text"], str)
    assert isinstance(data["language"], str)
    assert isinstance(data["window_start_ms"], int)
    assert isinstance(data["window_end_ms"], int)
    assert isinstance(data["error"], str)
    if status is not None:
        assert data["status"] == status, data
    return data


# --------------------------------------------------------------------- health


def test_health_mock_backend():
    client, _ = make_client()
    resp = client.get("/health")
    assert resp.status_code == 200
    assert resp.json() == {"ok": True, "model": "mock", "device": "mock"}


def test_health_with_whisper_backend_config():
    from asr.backend import WhisperBackend

    backend = WhisperBackend(model="small", device="cpu", compute_type="int8")
    app = create_app(backend=backend, settings=Settings(engine="whisper"))
    client = TestClient(app)
    assert client.get("/health").json() == {"ok": True, "model": "small", "device": "cpu"}
    assert backend._model is None


# --------------------------------------------------------------- happy paths


def test_transcribe_english_mono_48k():
    client, backend = make_client(MockBackend(default_text="hello world", default_language="en"))
    body = sine_pcm(48000, 1.0, freq=440.0, amp=0.5, channels=1)
    resp = transcribe_request(
        client, body, start_ms="1000", window_ms="3000", rate="48000", channels="1", language="auto"
    )
    data = assert_envelope(resp, 0)
    assert data["text"] == "hello world"
    assert data["language"] == "en"
    assert data["window_start_ms"] == 1000
    assert data["window_end_ms"] == 2000
    assert data["error"] == ""
    assert len(backend.calls) == 1
    call = backend.calls[0]
    assert call.samples == 16000  # 1 s at 16 kHz
    assert call.duration_s == pytest.approx(1.0)
    assert call.language == "auto"
    assert call.rms == pytest.approx(0.5 / np.sqrt(2.0), rel=0.05)


def test_transcribe_english_explicit_language():
    client, backend = make_client()
    body = sine_pcm(48000, 0.5, channels=1)
    resp = transcribe_request(client, body, start_ms="0", rate="48000", channels="1", language="en")
    data = assert_envelope(resp, 0)
    assert data["language"] == "en"
    assert data["window_start_ms"] == 0
    assert data["window_end_ms"] == 500
    assert backend.calls[0].language == "en"
    assert backend.calls[0].samples == 8000


def test_transcribe_chinese_utf8_stereo_3s():
    backend = MockBackend(responses=[TranscriptionResult("你好，世界！这是实时字幕。", "zh")])
    client, backend = make_client(backend)
    body = sine_pcm(48000, 3.0, freq=440.0, amp=0.5, channels=2)
    assert len(body) == 576000  # 3 s * 48 kHz * 2 ch * 2 bytes (contract example size)
    resp = transcribe_request(
        client, body, start_ms="2000", window_ms="3000", rate="48000", channels="2", language="auto"
    )
    data = assert_envelope(resp, 0)
    assert data["text"] == "你好，世界！这是实时字幕。"
    assert data["language"] == "zh"
    assert data["window_start_ms"] == 2000
    assert data["window_end_ms"] == 5000
    assert data["error"] == ""
    # UTF-8 body: Chinese text present as raw UTF-8 bytes, not \uXXXX escapes
    assert "你好，世界！这是实时字幕。".encode("utf-8") in resp.content
    assert b"\\u4f60" not in resp.content
    assert backend.calls[0].samples == 48000  # 3 s at 16 kHz
    assert backend.calls[0].duration_s == pytest.approx(3.0)


def test_transcribe_auto_detects_sequence_zh_then_en():
    backend = MockBackend(
        responses=[
            TranscriptionResult("今天天气很好", "zh"),
            TranscriptionResult("Good morning everyone", "en"),
        ]
    )
    client, backend = make_client(backend)
    body = sine_pcm(48000, 1.0, channels=1)
    r1 = transcribe_request(client, body, start_ms="0", language="auto")
    r2 = transcribe_request(client, body, start_ms="1000", language="auto")
    d1, d2 = assert_envelope(r1, 0), assert_envelope(r2, 0)
    assert (d1["text"], d1["language"]) == ("今天天气很好", "zh")
    assert (d2["text"], d2["language"]) == ("Good morning everyone", "en")
    assert d1["window_end_ms"] == 1000
    assert d2["window_end_ms"] == 2000
    assert len(backend.calls) == 2


def test_forced_language_overrides_backend_language():
    backend = MockBackend(default_text="你好世界", default_language="en")
    client, backend = make_client(backend)
    body = sine_pcm(16000, 1.0, channels=1)
    resp = transcribe_request(
        client, body, start_ms="0", window_ms="3000", rate="16000", channels="1", language="zh"
    )
    data = assert_envelope(resp, 0)
    assert data["text"] == "你好世界"
    assert data["language"] == "zh"
    assert backend.calls[0].language == "zh"
    assert backend.calls[0].samples == 16000


def test_normalized_chinese_language_variant():
    backend = MockBackend(responses=[TranscriptionResult("字幕测试", "zh-CN")])
    client, backend = make_client(backend)
    body = sine_pcm(48000, 0.5, channels=1)
    resp = transcribe_request(client, body, start_ms="100", language="auto")
    data = assert_envelope(resp, 0)
    assert data["language"] == "zh"


def test_stereo_mixdown_averages_left_right():
    left = sine_wave(48000, 1.0, 440.0, amp=0.4)
    right = sine_wave(48000, 1.0, 440.0, amp=0.2)
    body = pcm_bytes([left, right])
    client, backend = make_client()
    resp = transcribe_request(
        client, body, start_ms="0", window_ms="3000", rate="48000", channels="2", language="en"
    )
    assert_envelope(resp, 0)
    call = backend.calls[0]
    assert call.samples == 16000
    # average of 0.4 and 0.2 sine -> amp 0.3 -> rms 0.3/sqrt(2) ~= 0.2121
    assert call.rms == pytest.approx(0.3 / np.sqrt(2.0), rel=0.05)


def test_query_defaults_applied():
    client, backend = make_client(MockBackend(default_text="defaults ok", default_language="en"))
    body = sine_pcm(48000, 1.0, channels=1)
    resp = transcribe_request(
        client, body, start_ms="0", window_ms=None, rate=None, channels=None, language=None
    )
    data = assert_envelope(resp, 0)
    assert data["text"] == "defaults ok"
    assert data["window_end_ms"] == 1000
    call = backend.calls[0]
    assert call.samples == 16000
    assert call.language == "auto"


def test_content_type_with_parameters_and_octet_stream():
    client, backend = make_client()
    body = sine_pcm(48000, 0.5, channels=2)
    r1 = transcribe_request(
        client,
        body,
        start_ms="0",
        rate="48000",
        channels="2",
        language="en",
        content_type="audio/L16; rate=48000; channels=2",
    )
    assert_envelope(r1, 0)
    r2 = transcribe_request(
        client,
        body,
        start_ms="500",
        rate="48000",
        channels="2",
        language="en",
        content_type="application/octet-stream",
    )
    data2 = assert_envelope(r2, 0)
    assert data2["window_end_ms"] == 1000
    assert len(backend.calls) == 2


def test_resampling_44100_window_times():
    client, backend = make_client()
    body = sine_pcm(44100, 1.0, channels=1)  # 44100 frames -> 1000 ms
    resp = transcribe_request(
        client, body, start_ms="3000", window_ms="3000", rate="44100", channels="1", language="en"
    )
    data = assert_envelope(resp, 0)
    assert data["window_start_ms"] == 3000
    assert data["window_end_ms"] == 4000
    assert backend.calls[0].samples == 16000


# ------------------------------------------------------------- status 2 cases


def test_silence_returns_status_2_without_calling_backend():
    client, backend = make_client()
    body = silence_pcm(48000, 1.0, channels=2)  # 192000 bytes = 1 s stereo
    resp = transcribe_request(
        client, body, start_ms="500", window_ms="3000", rate="48000", channels="2", language="auto"
    )
    data = assert_envelope(resp, 2)
    assert data["text"] == ""
    assert data["language"] == ""
    assert data["window_start_ms"] == 500
    assert data["window_end_ms"] == 1500
    assert data["error"] == ""
    assert backend.calls == []


def test_silence_keeps_forced_language():
    client, backend = make_client()
    body = silence_pcm(16000, 0.5, channels=1)
    resp = transcribe_request(
        client, body, start_ms="100", window_ms="3000", rate="16000", channels="1", language="en"
    )
    data = assert_envelope(resp, 2)
    assert data["language"] == "en"
    assert data["window_end_ms"] == 600
    assert backend.calls == []


def test_low_energy_returns_status_2():
    client, backend = make_client()
    body = sine_pcm(48000, 1.0, freq=440.0, amp=1e-5, channels=1)
    resp = transcribe_request(client, body, start_ms="0", rate="48000", channels="1", language="en")
    data = assert_envelope(resp, 2)
    assert data["text"] == ""
    assert data["error"] == ""
    assert backend.calls == []


def test_empty_backend_text_returns_status_2():
    backend = MockBackend(default_text="", default_language="en")
    client, backend = make_client(backend)
    body = sine_pcm(48000, 1.0, channels=1)
    resp = transcribe_request(client, body, start_ms="0", rate="48000", channels="1", language="auto")
    data = assert_envelope(resp, 2)
    assert data["text"] == ""
    assert data["language"] == "en"
    assert data["error"] == ""
    assert len(backend.calls) == 1


def test_backend_whitespace_text_returns_status_2():
    backend = MockBackend(default_text="   \n ", default_language="zh")
    client, backend = make_client(backend)
    body = sine_pcm(48000, 0.5, channels=1)
    resp = transcribe_request(client, body, start_ms="0", rate="48000", channels="1", language="zh")
    data = assert_envelope(resp, 2)
    assert data["text"] == ""
    assert data["language"] == "zh"


# ---------------------------------------------------------------- error cases


@pytest.mark.parametrize(
    "params,fragment",
    [
        ({"start_ms": None}, "start_ms"),
        ({"start_ms": "abc"}, "start_ms"),
        ({"start_ms": "-5"}, "start_ms"),
        ({"window_ms": "0"}, "window_ms"),
        ({"window_ms": "30001"}, "window_ms"),
        ({"window_ms": "x"}, "window_ms"),
        ({"rate": "3999"}, "rate"),
        ({"rate": "192001"}, "rate"),
        ({"rate": "abc"}, "rate"),
        ({"channels": "3"}, "channels"),
        ({"channels": "0"}, "channels"),
        ({"channels": "two"}, "channels"),
        ({"language": "fr"}, "language"),
        ({"language": "zh-CN"}, "language"),
        ({"language": "en-US"}, "language"),
        ({"content_type": "text/plain"}, "content-type"),
        ({"content_type": "application/json"}, "content-type"),
    ],
)
def test_invalid_query_or_content_type(params, fragment):
    client, backend = make_client()
    body = sine_pcm(48000, 1.0, channels=1)
    kwargs = {"start_ms": "1000", "window_ms": "3000", "rate": "48000", "channels": "1", "language": "en"}
    kwargs.update(params)
    resp = transcribe_request(client, body, **kwargs)
    data = assert_envelope(resp, 1)
    assert data["text"] == ""
    assert data["error"] != ""
    assert fragment in data["error"]
    assert backend.calls == []


def test_error_envelope_keeps_start_ms_when_known():
    client, _ = make_client()
    body = sine_pcm(48000, 1.0, channels=1)
    resp = transcribe_request(client, body, start_ms="1234", language="fr")
    data = assert_envelope(resp, 1)
    assert data["window_start_ms"] == 1234
    assert data["window_end_ms"] == 1234


def test_empty_body_rejected():
    client, backend = make_client()
    resp = transcribe_request(client, b"", start_ms="1000")
    data = assert_envelope(resp, 1)
    assert "empty" in data["error"]
    assert backend.calls == []


def test_odd_byte_body_rejected():
    client, backend = make_client()
    resp = transcribe_request(client, b"\x00\x00\x00", start_ms="1000")
    data = assert_envelope(resp, 1)
    assert "even" in data["error"]
    assert backend.calls == []


def test_stereo_misaligned_body_rejected():
    client, backend = make_client()
    resp = transcribe_request(client, b"\x00" * 6, start_ms="1000", channels="2")
    data = assert_envelope(resp, 1)
    assert "multiple of 4" in data["error"]
    assert backend.calls == []


def test_audio_longer_than_window_rejected():
    client, backend = make_client()
    body = sine_pcm(48000, 1.0, channels=1)  # 1000 ms
    resp = transcribe_request(
        client, body, start_ms="0", window_ms="500", rate="48000", channels="1", language="en"
    )
    data = assert_envelope(resp, 1)
    assert "exceeds window_ms" in data["error"]
    assert data["window_start_ms"] == 0
    assert data["window_end_ms"] == 0
    assert backend.calls == []


def test_body_too_large_rejected(monkeypatch):
    monkeypatch.setattr(app_module, "MAX_BODY_BYTES", 1024)
    client, backend = make_client()
    body = sine_pcm(48000, 0.1, channels=1)  # 9600 bytes > 1024
    resp = transcribe_request(client, body, start_ms="0", rate="48000", channels="1", language="en")
    data = assert_envelope(resp, 1)
    assert "too large" in data["error"]
    assert backend.calls == []


def test_backend_exception_returns_status_1_utf8():
    backend = MockBackend(fail_with=RuntimeError("模型加载失败"))
    client, backend = make_client(backend)
    body = sine_pcm(48000, 1.0, channels=1)
    resp = transcribe_request(
        client, body, start_ms="500", window_ms="3000", rate="48000", channels="1", language="auto"
    )
    data = assert_envelope(resp, 1)
    assert data["text"] == ""
    assert "模型加载失败" in data["error"]
    assert data["window_start_ms"] == 500
    assert data["window_end_ms"] == 1500
    assert "模型加载失败".encode("utf-8") in resp.content
    assert b"\\u6a21" not in resp.content


def test_error_body_has_no_escaped_unicode():
    client, _ = make_client()
    body = sine_pcm(48000, 1.0, channels=1)
    resp = transcribe_request(client, body, start_ms="0", language="fr")
    text = resp.content.decode("utf-8")
    assert json.loads(text)["status"] == 1
    assert "\\u" not in text


def test_unknown_route_404():
    client, _ = make_client()
    assert client.get("/nope").status_code == 404
    assert client.get("/v1/transcribe").status_code == 405
