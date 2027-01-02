# PC-local ASR service (`asr/`)

Architecture B: the Zynq board sends PCM audio windows over HTTP to a PC-local ASR
service; the PC runs `faster-whisper` and returns UTF-8 text + language; the board
forwards the subtitles/lyrics to the client. No Python runs on the board.

Features:

- `POST /v1/transcribe`: raw S16LE interleaved PCM (`audio/L16`) in, JSON envelope out;
  mono or stereo, any rate 4 kHz–192 kHz, resampled to 16 kHz mono float32 with numpy
  only (anti-aliased).
- `GET /health`: readiness/config summary.
- Chinese + English (`zh`, `en`) with `auto` detection by Whisper; forced `zh`/`en`
  supported; any other `language` value is rejected.
- Pluggable backend: `faster-whisper` (default) or deterministic `mock` (`ASR_ENGINE=mock`)
  used by the test suite so tests need no model download.
- Opt-in vocal-only input: the API accepts mono PCM, so the board's existing vocal
  extraction (center-channel STFT mask) can be sent instead of the stereo mix.

## Files

```text
asr/
  pyproject.toml     uv project (fastapi, uvicorn, numpy, faster-whisper; dev: pytest, httpx)
  uv.lock            pinned resolution
  app.py             FastAPI app factory, /health, /v1/transcribe, UTF-8 JSON envelope
  audio.py           S16LE decode, stereo->mono, 16 kHz resampler, silence check
  backend.py         ASRBackend protocol, WhisperBackend (lazy faster-whisper), MockBackend
  config.py          env/CLI settings (ASR_MODEL, ASR_DEVICE, ASR_COMPUTE_TYPE, ...)
  server.py          CLI/uvicorn entrypoint (`python -m asr.server`)
  tests/             pytest suite (audio, API with mock backend, backend/config)
```

## Install and run on the PC

Requirements: Python 3.11+ and [`uv`](https://docs.astral.sh/uv/). Run from the repository
root so the `asr` package is importable:

```powershell
uv sync --project asr                          # creates asr/.venv, installs deps
uv run --project asr python -m asr.server      # 0.0.0.0:8765, model=small, device=auto
```

Alternative (run script directly from `asr/`):

```powershell
cd asr
uv sync
uv run python server.py --model small --device auto
```

The desktop client can also start/stop this service from **连接与诊断 → 本机 ASR 服务**:
pick the `asr/` folder (it must contain `pyproject.toml`, `uv.lock` and `server.py`) and flip the switch. The client runs
`uv run --project <asr-dir> --frozen python server.py --model <asrModel> --host 0.0.0.0 --port 8765` in that folder, hides
the child console, polls `/health` until ready and kills the whole process tree on stop or app exit. `<asrModel>` is chosen
in the same card (`large-v3` default, `large-v3-turbo`, `medium`, `small`, `base`, `tiny`) and stored as `asrModel` in the
client's `settings.json` alongside `asrDir`; changing it restarts a client-managed service with the new `--model`. No path is
hardcoded. Local mode calls `http://127.0.0.1:8765` directly with 10 s windows every 2 s (overlap merged into a rolling
caption); board mode uses `--asr-url http://<PC-LAN-IP>:8765` and its own windowing.

Useful flags (override env vars):

```text
--host 0.0.0.0            bind address (ASR_HOST)
--port 8765               bind port (ASR_PORT)
--model small             Whisper model name or local model directory (ASR_MODEL)
--device auto             auto | cpu | cuda (ASR_DEVICE)
--compute-type int8       ctranslate2 compute type (ASR_COMPUTE_TYPE)
--engine whisper          whisper | mock (ASR_ENGINE)
--beam-size 1             Whisper beam size (ASR_BEAM_SIZE)
--cpu-threads 0           ctranslate2 CPU threads, 0 = auto (ASR_CPU_THREADS)
```

Defaults: `ASR_MODEL=small`, `ASR_DEVICE=auto` (CUDA if available, else CPU),
`ASR_COMPUTE_TYPE` unset → `int8` on CPU / `float16` on CUDA, `ASR_HOST=0.0.0.0`,
`ASR_PORT=8765`, `ASR_BEAM_SIZE=1`, `ASR_CPU_THREADS=0`.

### Model download / selection

`faster-whisper` downloads the model from Hugging Face on the **first transcribe call**
(`/health` does not download or load it), caching it under
`%USERPROFILE%\.cache\huggingface\hub\` (Linux/macOS: `~/.cache/huggingface/hub/`).
The first request therefore includes download + load time.

| Model | Disk (approx) | Recommended device / compute type |
|---|---|---|
| `tiny` | ~75 MB | CPU `int8` (smoke tests only, weak Chinese) |
| `base` | ~145 MB | CPU `int8` |
| `small` (default) | ~484 MB | CPU `int8` or GPU `float16` |
| `medium` | ~1.5 GB | GPU `float16` (CPU works but slow) |
| `large-v3` | ~3.1 GB | GPU `float16` (best accuracy for Chinese/English lyrics) |

For offline use, pre-download a faster-whisper model directory (e.g. the Hugging Face
snapshot with `model.bin`, `config.json`, `tokenizer.json`, `vocabulary.txt`) and set
`ASR_MODEL` to that local path. `ASR_COMPUTE_TYPE` accepts any ctranslate2 type the
device supports (`int8`, `float16`, `float32`, `int8_float16`, ...).

## HTTP API

### `GET /health`

```json
{"ok": true, "model": "small", "device": "cpu"}
```

`device` is the configured/resolved device (`cpu`/`cuda`, or `auto` if unresolved);
`model` is the configured model name/path.

### `POST /v1/transcribe`

Query parameters:

| Param | Default | Validation |
|---|---|---|
| `start_ms` | required | integer ≥ 0 (window start in the stream timeline) |
| `window_ms` | `3000` | integer 1..30000; body duration must not exceed it |
| `rate` | `48000` | integer 4000..192000 (input sample rate) |
| `channels` | `1` | `1` or `2` (interleaved S16LE; stereo is averaged to mono) |
| `language` | `auto` | `auto`, `zh`, or `en`; anything else → status 1 |

Body: raw S16LE little-endian interleaved PCM. Content-Type `audio/L16`
(parameters like `; rate=48000; channels=2` are accepted; `application/octet-stream`
and absent Content-Type are also accepted, other types are rejected). Max body 16 MiB.
Example: 3 s 48 kHz stereo = 144000 frames × 2 ch × 2 B = **576000 bytes**.

Processing:

1. Validate params/content-type/body length (even bytes, multiple of frame size).
2. Decode int16 → float32 `[-1, 1]`; average L/R for stereo.
3. Duration check: `duration_ms = round_half_up(frames * 1000 / rate)` must be ≤ `window_ms`.
4. Silence check: RMS < `1e-4` (~-80 dBFS) → status 2 without invoking the backend.
5. Resample to 16 kHz mono float32: pass-through at 16 kHz; for downsampling a 129-tap
   Hamming windowed-sinc low-pass at 7.2 kHz followed by exact decimation (integer
   ratios) or linear interpolation; upsample (<16 kHz) linear interpolation.
6. Run the ASR backend in a worker thread; strip text.
7. Envelope: status 0 if text is non-empty, status 2 if the backend returned empty text,
   status 1 on any validation/backend error.

Response (always HTTP 200 JSON envelope, UTF-8 without `\uXXXX` escaping):

```json
{
  "status": 0,
  "text": "你好，世界",
  "language": "zh",
  "window_start_ms": 1000,
  "window_end_ms": 4000,
  "error": ""
}
```

- `status`: `0` = transcription OK, `1` = error (`error` non-empty, `text` empty),
  `2` = no speech / empty text (`text` empty, `error` empty).
- `window_start_ms` = `start_ms`; `window_end_ms` = `start_ms + actual_ms`, where
  `actual_ms` is the duration of the received PCM.
- `language`: forced `zh`/`en` when requested; otherwise the normalized detected code
  (`zh`/`en`, other detected languages returned as their base code). For silence with
  `language=auto` it is `""`; if a forced language was supplied it is echoed.
- Every envelope always contains all six keys.

Example:

```powershell
# window.pcm = raw S16LE 48 kHz stereo 3 s (576000 bytes)
curl.exe -s -X POST "http://192.168.7.1:8765/v1/transcribe?start_ms=0&window_ms=3000&rate=48000&channels=2&language=auto" `
  -H "Content-Type: audio/L16" --data-binary "@window.pcm"
```

Notes / limits:

- The service is stateless per request: `condition_on_previous_text=False`,
  `vad_filter=False`, `beam_size=1` by default. Each 3 s window is transcribed
  independently.
- No authentication: bind to the direct-Ethernet/lab interface and do not expose the
  port to untrusted networks.
- Backend inference for the Whisper engine is serialized (`threading.Lock`); the
  FastAPI handler runs it in a threadpool so `/health` stays responsive.
- Errors are ASCII/UTF-8 text in `error`; an unexpected backend exception is returned as
  `{"status": 1, "error": "asr backend error: ..."}` with window fields preserved.

## Windows firewall and direct Ethernet

PC static IP on the direct-Ethernet interface: `192.168.7.1/24`; board: `192.168.7.2`.
Set the adapter network profile to Private, then allow inbound TCP 8765 (admin
PowerShell):

```powershell
New-NetFirewallRule -DisplayName "Zynq Audio Studio ASR (TCP 8765)" `
  -Direction Inbound -Protocol TCP -LocalPort 8765 -Action Allow -Profile Private
```

Verify from the PC:

```powershell
Invoke-RestMethod http://192.168.7.1:8765/health
```

and from the board:

```sh
curl http://192.168.7.1:8765/health
```

## Board integration

Start the board daemon with the ASR endpoint (flags defined by the board daemon):

```sh
audio-noded --asr-url http://192.168.7.1:8765 --asr-language auto
```

The board sends each window's raw PCM as the request body with query parameters
matching the stream format (`rate=48000`, `channels=2` for stereo mix, `window_ms=3000`,
`start_ms` = window start in the stream timeline). When vocal extraction is enabled on
the board, it may send the extracted vocal mono signal instead (`channels=1`,
`rate=48000`); the API accepts both. The response `status`/`text`/`language`/window fields
map directly onto the board's ASR result handling (`status` 0/1/2), and UTF-8 text is
forwarded to the client as subtitles.

### Streaming windows and latency expectations

- Suggested streaming: **3 s window, 1 s hop** (overlapping; each request carries the
  last 3 s ending at the current position, `start_ms = window_end - 3000`). Send windows
  sequentially; a slow response should not queue unbounded windows (drop stale windows
  on the board).
- End-to-end subtitle latency ≈ window fill time (up to 3 s) + upload + inference +
  display. With 1 s hop, new text appears about once per second once inference keeps up.
- Expected inference speed (guidance; only `tiny` was measured here): RTF
  (inference time / audio duration) on a desktop CPU is roughly 0.3–1.0 for `small`
  `int8`, so a 3 s window takes ~1–3 s; GPU `medium`/`large-v3` `float16` is typically
  well below real time (RTF ≪ 1). First request adds model load time.
- Accuracy vs. latency: `tiny` is for smoke tests only; use `small` (CPU) or
  `medium`/`large-v3` (GPU) for usable Chinese and English lyrics/subtitles.

### Optional vocal separation (Demucs)

Not implemented in this service. The board's existing center-channel STFT vocal
extraction can already be fed to `/v1/transcribe` as mono PCM. Running full AI source
separation (e.g. Demucs) on the PC before ASR is a possible future extension; it is not
a dependency of this code and has no accuracy claims here.

## Tests

```powershell
uv run --project asr python -m pytest asr/tests -q
# or
cd asr; uv run python -m pytest -q
```

The suite (73 tests) is fully offline and uses `MockBackend` for HTTP tests; it covers:

- PCM decode/validation, stereo→mono average, 48k→16k tone/length, 12 kHz attenuation
  (anti-alias), 44.1k and 8k resampling, silence threshold.
- `GET /health` with mock and whisper backends (no model load).
- `POST /v1/transcribe`: English and Chinese UTF-8 responses (raw UTF-8 bytes, no
  `\u` escapes), forced `zh`/`en` and auto detection, 3 s 48k stereo 576000-byte body,
  stereo mixdown level, 44.1k timing, defaults, content-type variants.
- Status 2: silence (backend not called), low energy, backend empty/whitespace text.
- Status 1: all invalid query values (missing/negative/non-int `start_ms`, bad
  `window_ms`/`rate`/`channels`/`language`, bad content-type), empty/odd/misaligned body,
  body longer than `window_ms`, oversized body, backend exception with UTF-8 error text.
- Backend/config: mock queue, whisper lazy model info (cpu int8 / cuda float16 / custom),
  engine dispatch, env parsing/validation, overrides, CLI parser.

### Real Whisper smoke test (executed once during development)

Run on Windows CPU (`--model tiny --device cpu --compute-type int8`), posting 48 kHz
stereo PCM converted from Windows SAPI TTS clips:

| Case | Result |
|---|---|
| `GET /health` | `{"ok": true, "model": "tiny", "device": "cpu"}` |
| 3 s 48k stereo silence (`window_ms=3000`) | `status=2`, `text=""`, `language=""`, `window_end_ms=3000` |
| English TTS 3.90 s (`language=auto`) | `status=0`, `language="en"`, `text="Hello, this is a test of real-time subtitles."`; latency 17.95 s (cold: includes ~75 MB model download + load) |
| Chinese TTS 4.09 s (`language=auto`) | `status=0`, `language="zh"`, `text="大家好,這是一段時時次穆特勢"` (tiny model mis-recognized part of the TTS sentence; `zh` detection correct); latency 1.60 s warm (RTF ≈ 0.39) |

Model cache: `C:/Users/zizim/.cache/huggingface/hub/models--Systran--faster-whisper-tiny`
(~75 MB), not committed. Note: the Chinese text above is the raw tiny-model output, not
a quality claim; use `small`/`medium`/`large-v3` for real Chinese subtitles.
