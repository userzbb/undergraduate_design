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
- GPU acceleration (CUDA 12 + cuDNN 9) on Windows via pip `nvidia-*` wheels and an
  automatic DLL-path setup in `asr/cuda_runtime.py`; CPU-only installs still work.
- Pluggable backend: `faster-whisper` (default) or deterministic `mock` (`ASR_ENGINE=mock`)
  used by the test suite so tests need no model download, GPU, or network.
- Opt-in vocal-only input: the API accepts mono PCM, so the board's existing vocal
  extraction (center-channel STFT mask) can be sent instead of the stereo mix.
- Default model/decoding: **`large-v3`**, device `auto` (CUDA when available),
  `float16` on CUDA / `int8` on CPU, beam size **5** — chosen from GPU measurements
  below for the best Chinese + English quality that fits an 8 GB RTX 4060.

## Files

```text
asr/
  pyproject.toml     uv project (fastapi, uvicorn, numpy, faster-whisper; dev: pytest, httpx)
                     optional extra `gpu` (Windows: nvidia-cublas-cu12==12.9.2.10, nvidia-cudnn-cu12==9.29.0.40)
  uv.lock            pinned resolution
  app.py             FastAPI app factory, /health, /v1/transcribe, UTF-8 JSON envelope
  audio.py           S16LE decode, stereo->mono, 16 kHz resampler, silence check
  backend.py         ASRBackend protocol, WhisperBackend (lazy faster-whisper), MockBackend
  cuda_runtime.py    Windows CUDA/cuDNN DLL discovery + os.add_dll_directory registration
  config.py          env/CLI settings (defaults: large-v3, auto, beam 5, 0.0.0.0:8765)
  server.py          CLI/uvicorn entrypoint (`python -m asr.server`)
  benchmark.py       reproducible latency / VRAM benchmark script (nvidia-smi sampling)
  tests/             pytest suite (audio, API with mock backend, backend/config, CUDA runtime)
```

## Install and run on the PC

Requirements: Python 3.11+ (tested on 3.14.3) and [`uv`](https://docs.astral.sh/uv/).

### GPU (recommended; Windows + NVIDIA RTX)

```powershell
# From the repository root
uv sync --project asr --extra gpu          # installs app deps + CUDA 12 cuBLAS/cuDNN 9 wheels
uv run --project asr --extra gpu python -m asr.server --host 0.0.0.0 --port 8765
```

Or from `asr/`:

```powershell
cd asr
uv sync --extra gpu
uv run --extra gpu python server.py --host 0.0.0.0 --port 8765
```

`uv sync` without `--extra gpu` prunes the GPU wheels, so keep `--extra gpu` on the
`uv run` command when using GPU. No system-wide CUDA toolkit is required:

The desktop client can also start/stop this service from **连接与诊断 → 本机 ASR 服务**:
pick the `asr/` folder (it must contain `pyproject.toml`, `uv.lock` and `server.py`) and flip the switch. The client runs
`uv run --project <asr-dir> --frozen --extra gpu python server.py --model <asrModel> --host 0.0.0.0 --port 8765` in that folder, hides
the child console, polls `/health` until ready and kills the whole process tree on stop or app exit. `<asrModel>` is chosen
in the same card (`large-v3` default, `large-v3-turbo`, `medium`, `small`, `base`, `tiny`) and stored as `asrModel` in the
client's `settings.json` alongside `asrDir`; changing it restarts a client-managed service with the new `--model`. No path is
hardcoded. Local mode calls `http://127.0.0.1:8765` directly with 10 s windows every 2 s (overlap merged into a rolling
caption); board mode uses `--asr-url http://<PC-LAN-IP>:8765` and its own 10 s/2 s windowing.

- `pyproject.toml` optional extra `gpu` pins the Windows wheels that contain CUDA 12
  cuBLAS and cuDNN 9 DLLs:
  `nvidia-cublas-cu12==12.9.2.10` (pulls `nvidia-cuda-nvrtc-cu12==12.9.86`) and
  `nvidia-cudnn-cu12==9.29.0.40`. They are pinned because newer
  `nvidia-cublas-cu12` releases (e.g. 12.9.3.13) have no `win_amd64` wheel.
- `asr/cuda_runtime.py` locates `nvidia/cublas/bin`, `nvidia/cudnn/bin`,
  `nvidia/cuda_runtime/bin`, `nvidia/cuda_nvrtc/bin` inside site-packages (plus
  `%CUDA_PATH%\bin` if a system toolkit is installed), calls `os.add_dll_directory`
  (handles kept alive) and prepends the dirs to `PATH` **before** faster-whisper loads
  the CUDA model on Windows. Without this ctranslate2 fails with
  `Library cublas64_12.dll is not found or cannot be loaded`.
- Verified versions on the test machine (RTX 4060 Laptop 8 GB, driver 621.40):
  `nvidia-cublas-cu12 12.9.2.10`, `nvidia-cudnn-cu12 9.29.0.40`,
  `nvidia-cuda-nvrtc-cu12 12.9.86`, `ctranslate2 4.9.5`, `faster-whisper 1.2.1`.
- `ASR_DEVICE=auto` resolves to CUDA when `ctranslate2` reports a CUDA device, else CPU.
  If CUDA init/model load fails (e.g. GPU wheels not installed, driver mismatch), the
  backend raises a clear error listing registered DLL dirs and the fix:
  `uv sync --project asr --extra gpu` (or system CUDA 12 toolkit + cuDNN 9 via
  `CUDA_PATH`), or force CPU with `ASR_DEVICE=cpu`. It does not silently downgrade.
- Verify GPU readiness:

```powershell
uv run --project asr --extra gpu python -c "from asr.backend import WhisperBackend; print(WhisperBackend().info())"
# {'engine': 'faster-whisper', 'model': 'large-v3', 'device': 'cuda', 'compute_type': 'float16'}
```

Linux GPU hosts use the system NVIDIA driver + CUDA 12 / cuDNN 9 runtime
(see the faster-whisper/ctranslate2 GPU docs); the Windows pip-extra path above is what
was implemented and measured here.

### CPU-only

```powershell
uv sync --project asr
uv run --project asr python -m asr.server --host 0.0.0.0 --port 8765 --model small --device cpu --compute-type int8
```

CPU-only installs need no `nvidia-*` packages. `large-v3` is the code default; on CPU
override `ASR_MODEL=base` or `small` (large models are slow on CPU). `small` CPU `int8`
RTF was ~0.4 for a 4 s clip in the earlier dev smoke; `large-v3` CPU is not real-time.

### Flags and environment variables

CLI flags override environment variables; both override code defaults:

| Env | CLI flag | Default | Meaning |
|---|---|---|---|
| `ASR_MODEL` | `--model` | `large-v3` | Whisper model name (`tiny`/`base`/`small`/`medium`/`large-v3`) or local model dir |
| `ASR_DEVICE` | `--device` | `auto` | `auto` (CUDA if available, else CPU), `cpu`, `cuda` |
| `ASR_COMPUTE_TYPE` | `--compute-type` | unset | ctranslate2 compute type; unset → `float16` on CUDA, `int8` on CPU (`int8`, `float16`, `float32`, `int8_float16`, ...) |
| `ASR_BEAM_SIZE` | `--beam-size` | `5` | Whisper beam size (`1` for lowest latency) |
| `ASR_ENGINE` | `--engine` | `whisper` | `whisper` or `mock` (deterministic tests/dev) |
| `ASR_HOST` | `--host` | `0.0.0.0` | bind address |
| `ASR_PORT` | `--port` | `8765` | bind port |
| `ASR_CPU_THREADS` | `--cpu-threads` | `0` | ctranslate2 CPU threads (0 = auto) |

Model download: `faster-whisper` downloads the model from Hugging Face on the **first
transcribe call** (`/health` does not load or download it), caching under
`%USERPROFILE%\.cache\huggingface\hub\` (Linux/macOS `~/.cache/huggingface/hub/`).
`large-v3` `model.bin` is ~3.09 GB (`medium` ~1.5 GB, `small` ~484 MB, `base` ~145 MB,
`tiny` ~75 MB). If the hub download stalls on your network, either
`uv pip install hf_transfer` and set `HF_HUB_ENABLE_HF_TRANSFER=1`, or pre-download the
snapshot and pass its local directory as `ASR_MODEL`. Model files stay in the cache
and are never committed.

## Recommended model and measured GPU results

Test machine: NVIDIA GeForce RTX 4060 Laptop GPU (8188 MiB), driver 621.40, Windows 11,
Python 3.14.3, ctranslate2 4.9.5, faster-whisper 1.2.1, CUDA 12 cuBLAS + cuDNN 9 from
the `gpu` extra. Desktop GPU usage baseline during the runs was ~2.3–2.6 GB, so
"peak total" is against 8188 MiB.

Clips were synthesized with Windows SAPI TTS voices (Zira en-US, Huihui zh-CN), converted
to 16 kHz mono; **no real song/music clip was available, so singing/lyrics accuracy is
not measured here**. Latencies are warm median of 3 runs after one warmup call; `load`
is cold model load from disk (model already cached); VRAM is sampled from `nvidia-smi`
every 50 ms.

| Model / compute / beam | load | model VRAM Δ | peak VRAM Δ (total peak) | en 2.94 s | en 5.32 s | zh 3.16 s | zh 5.30 s |
|---|---|---|---|---|---|---|---|
| `medium` float16 beam1 | 4.55 s | 1555 MB | 1830 MB (4261 MB) | 0.695 s (RTF 0.24) | 0.972 s (0.18) | 0.774 s (0.25) | 1.148 s (0.22) |
| `medium` int8_float16 beam1 | 8.11 s | — | 1049 MB | not timed | not timed | not timed | not timed |
| `large-v3` float16 beam1 | 10.01 s | 3056 MB | 3484 MB (5967 MB) | 1.025 s (0.35) | 1.349 s (0.25) | 1.141 s (0.36) | 1.645 s (0.31) |
| `large-v3` int8_float16 beam1 | 16.95 s | 1620 MB | 2198 MB (4688 MB) | 1.198 s (0.41) | 1.495 s (0.28) | 1.372 s (0.44) | 2.111 s (0.40) |
| `large-v3` float16 beam5 | 10.30 s | 3034 MB | 3529 MB (5846 MB) | 1.090 s (0.37) | 1.585 s (0.30) | 1.222 s (0.39) | 1.941 s (0.37) |

Clip texts and transcripts (all four models produced the same transcript on the clean
clips): en3 "Hello everyone, welcome to the audio studio."; en5 same + "Today we test
real-time subtitles."; zh3 "大家好,欢迎使用音频工作室。"; zh5 "大家好,欢迎使用音频工作室,今天测试实时字幕系统。".

Clean-clip transcripts did not separate the models, so a harder set was compared
(`medium` vs `large-v3`, float16/int8_float16, beam 1, same TTS voices; noisy clips add
synthetic Gaussian noise):

| Clip | Transcript | `medium` float16 | `large-v3` float16 | `large-v3` int8_float16 |
|---|---|---|---|---|
| zh_hard 7.28 s (numbers/date/weather) | 二零二七年一月二日，星期六，气温零下三度，请记得带伞。 | `2027年1月2日,星期六,氣溫零下3度,請記得帶傘。` (Traditional) | `2027年1月2日,星期六,气温零下3度,请记得带伞。` (Simplified) | same as large-v3 float16 |
| zh_mixed 6.95 s (zh + English) | 今天我们来测试 Whisper 模型对中文和 English 混合语音的识别效果。 | `...中文和英文混合...` (translated "English") | `...中文和English混合...` (kept code-switch) | same as large-v3 float16 |
| en_hard 5.53 s (tongue twister) | The sixth sheikhs sixth sheep is said to be the hardest tongue twister in the English language. | correct | correct | correct |
| en5_noisy (SNR 10 dB) | same as en5 | correct | correct | correct |
| zh5_noisy (SNR 15 dB) | same as zh5 | correct | correct | correct |

Full HTTP service check with default settings (`create_app()`, real GPU, 48 kHz stereo
PCM from the TTS clips): `/health` → `{"ok":true,"model":"large-v3","device":"cuda"}`;
silence → `status=2`; first English call 13.51 s (cold model load ~10 s included),
then warm Chinese 3.16 s clip 1.29 s, hard 7.28 s Chinese clip 2.03 s, Simplified
Chinese transcripts as above.

### Why `large-v3` float16 beam 5 is the default

- `large-v3` produced faithful Simplified Chinese and preserved code-switched English
  where `medium` produced Traditional characters / translated the English word; both
  were accurate on clean English/Chinese TTS and noisy clips.
- On the 8 GB RTX 4060, `large-v3` `float16` peaks at ~5.8–6.0 GB total GPU use
  (including ~2.4 GB desktop baseline), leaving ~2.2 GB headroom; cold load ~10 s,
  warm RTF 0.31–0.39.
- Beam 5 costs only ~6–18% over beam 1 on these clips and gives better decoding on
  ambiguous speech; set `ASR_BEAM_SIZE=1` (or `--beam-size 1`) for minimum latency.
- If VRAM is tighter (e.g. a browser/game using several GB), use
  `ASR_COMPUTE_TYPE=int8_float16`: similar transcript quality, peak model delta
  ~2.2 GB (vs ~3.5 GB), but ~17 s cold load and ~10–30% slower warm inference in the
  table above. For faster CPU-side/GPU inference at some quality cost use
  `ASR_MODEL=medium` (peak ~1.8 GB, ~0.7–1.15 s warm for 3–5 s clips). `tiny`/`base`
  are not recommended for Chinese subtitles.

Reproduce the benchmark (model files cached, not committed):

```powershell
uv run --project asr --extra gpu python -m asr.benchmark `
  --wav clips/en3.wav clips/en5.wav clips/zh3.wav clips/zh5.wav `
  --models medium large-v3 --compute-types float16 int8_float16 `
  --beam-sizes 1 --device cuda --reps 3
```

## HTTP API

### `GET /health`

```json
{"ok": true, "model": "large-v3", "device": "cuda"}
```

`device` is the configured/resolved device (`cpu`/`cuda`, or `auto` if unresolved);
`model` is the configured model name/path. Health does not load the model.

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
  "text": "大家好，欢迎使用音频工作室。",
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
  `vad_filter=False`, beam size from settings (default 5). Each window is transcribed
  independently.
- No authentication: bind to the direct-Ethernet/lab interface and do not expose the
  port to untrusted networks.
- Whisper inference is serialized per backend (`threading.Lock`); the FastAPI handler
  runs it in a threadpool so `/health` stays responsive.
- Backend errors (including CUDA init failures) are returned as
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

PC service command for the board (defaults already bind `0.0.0.0:8765`, `large-v3`,
CUDA `float16`, beam 5):

```powershell
uv run --project asr --extra gpu python -m asr.server --host 0.0.0.0 --port 8765
# model override examples:
#   --model medium            or  ASR_MODEL=medium
#   --compute-type int8_float16
#   --beam-size 1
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
  sequentially; if inference cannot keep up with the hop, keep only the latest window
  and drop stale ones instead of queuing unbounded.
- End-to-end subtitle latency ≈ window fill time (up to 3 s) + upload + inference +
  display. First request after server start also includes cold model load
  (~10 s for `large-v3` float16 from disk; model download on first run is extra).
- Measured inference on the RTX 4060: `large-v3` float16 beam 5 takes ~1.1–1.2 s for a
  3 s clip and ~1.6–1.9 s for a 5 s clip (RTF 0.31–0.39); `medium` float16 beam 1 takes
  ~0.7–0.8 s (3 s) and ~1.0–1.15 s (5 s). With a 1 s hop, `medium` has more headroom;
  for `large-v3` use a 1.5–2 s hop or drop stale windows, or lower the beam size.
- Quality vs. speed: `large-v3` float16 beam 5 (default) for best Chinese/English
  quality; `medium` float16 (lower VRAM/latency) or `large-v3` int8_float16 (lower
  VRAM) as alternatives. `tiny`/`base` are only for smoke tests / CPU fallback.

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

The suite (**84 tests**, ~3 s) is fully offline and deterministic — no model downloads,
no network, no GPU required. HTTP tests use `MockBackend`; GPU tests use fake Whisper
model classes. Coverage:

- PCM decode/validation, stereo→mono average, 48k→16k tone/length, 12 kHz attenuation
  (anti-alias), 44.1k and 8k resampling, silence threshold.
- `GET /health` with mock and whisper backends (no model load); defaults
  (`large-v3`, auto device, beam 5).
- `POST /v1/transcribe`: English and Chinese UTF-8 responses (raw UTF-8 bytes, no
  `\u` escapes), forced `zh`/`en` and auto detection, 3 s 48k stereo 576000-byte body,
  stereo mixdown level, 44.1k timing, defaults, content-type variants.
- Status 2: silence (backend not called), low energy, backend empty/whitespace text.
- Status 1: all invalid query values, empty/odd/misaligned body, body longer than
  `window_ms`, oversized body, backend exception with UTF-8 error text.
- CUDA runtime: discovery of `nvidia/*/bin` DLL dirs from site-packages, `CUDA_PATH`
  fallback, dedupe, idempotent `os.add_dll_directory`/PATH registration; device `auto`
  resolves CUDA via `ctranslate2.get_cuda_device_count()`; fake-model construction
  checks `device=cuda`, `compute_type=float16`, beam/vad/condition flags; CUDA model
  load failure raises a clear `BackendError` with install guidance (`--extra gpu`,
  `ASR_DEVICE=cpu`) while CPU load failure stays a normal load error.
- Backend/config: mock queue, lazy whisper info (cpu int8 / cuda float16 / custom),
  engine dispatch, env parsing/validation, overrides, CLI parser.
