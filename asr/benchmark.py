"""Benchmark the ASR backend: cold model load, warm transcription latency and GPU VRAM.

Example (from the repository root, after `uv sync --project asr --extra gpu`):

  uv run --project asr python -m asr.benchmark \
      --wav clips/en3.wav clips/en5.wav clips/zh3.wav clips/zh5.wav \
      --models medium large-v3 --compute-types float16 int8_float16 \
      --beam-sizes 1 --device cuda --reps 3

The script downloads the requested models into the Hugging Face cache if needed
(not committed), measures cold load time (model already on disk), warms up once,
then times `reps` runs per clip. Peak VRAM is sampled from `nvidia-smi` while the
model is loaded and transcribing. Run one case per process for the cleanest VRAM
numbers (the `--models`/`--compute-types` loops free each backend before the next).
"""

from __future__ import annotations

import argparse
import gc
import json
import statistics
import subprocess
import threading
import time
import wave
from pathlib import Path

import numpy as np

from .audio import resample_to_16k
from .backend import WhisperBackend


def gpu_memory_mb() -> dict | None:
    try:
        out = subprocess.check_output(
            ["nvidia-smi", "--query-gpu=memory.used,memory.total", "--format=csv,noheader,nounits"],
            text=True,
            timeout=5,
        )
        first = next(ln for ln in out.strip().splitlines() if ln.strip())
        used, total = [int(v.strip()) for v in first.split(",")[:2]]
        return {"used_mb": used, "total_mb": total}
    except Exception:
        return None


class VramSampler(threading.Thread):
    def __init__(self, interval: float = 0.05):
        super().__init__(daemon=True)
        self.interval = interval
        self._stop = threading.Event()
        self.peak_used_mb = 0
        self.samples = 0

    def run(self) -> None:
        while not self._stop.is_set():
            m = gpu_memory_mb()
            if m is not None:
                self.peak_used_mb = max(self.peak_used_mb, m["used_mb"])
                self.samples += 1
            self._stop.wait(self.interval)

    def stop(self) -> None:
        self._stop.set()
        self.join(timeout=2)


def load_wav_16k(path: Path) -> tuple[np.ndarray, float]:
    with wave.open(str(path), "rb") as w:
        sr = w.getframerate()
        nch = w.getnchannels()
        raw = w.readframes(w.getnframes())
    x = np.frombuffer(raw, dtype="<i2").astype(np.float32) / np.float32(32768.0)
    if nch > 1:
        x = x.reshape(-1, nch).mean(axis=1)
    y = resample_to_16k(x, sr)
    return y, y.shape[0] / 16000.0


def main(argv=None) -> int:
    ap = argparse.ArgumentParser(description="Benchmark faster-whisper models on wav clips")
    ap.add_argument("--wav", nargs="+", required=True, help="16 kHz/any-rate mono/stereo wav clips")
    ap.add_argument("--models", nargs="+", default=["medium"])
    ap.add_argument("--compute-types", nargs="+", default=["float16"])
    ap.add_argument("--beam-sizes", nargs="+", type=int, default=[1])
    ap.add_argument("--device", default="cuda")
    ap.add_argument("--language", default="auto")
    ap.add_argument("--reps", type=int, default=3)
    ap.add_argument("--json-out", default=None)
    args = ap.parse_args(argv)

    clips = []
    for raw in args.wav:
        p = Path(raw)
        audio, dur = load_wav_16k(p)
        clips.append((p.stem, audio, dur))
        print(f"[clip] {p.name}: {dur:.2f} s @16k mono ({audio.shape[0]} samples)", flush=True)

    from faster_whisper.utils import download_model

    download_s = {}
    for model in args.models:
        t0 = time.time()
        download_model(model)
        download_s[model] = round(time.time() - t0, 2)
        print(f"[download] {model}: {download_s[model]} s (cached)", flush=True)

    results = []
    for model in args.models:
        for compute_type in args.compute_types:
            for beam_size in args.beam_sizes:
                gc.collect()
                time.sleep(1.0)
                base = gpu_memory_mb()
                baseline_mb = base["used_mb"] if base else None
                total_mb = base["total_mb"] if base else None
                sampler = VramSampler()
                sampler.start()
                backend = WhisperBackend(
                    model=model,
                    device=args.device,
                    compute_type=compute_type,
                    beam_size=beam_size,
                )
                t0 = time.time()
                backend._ensure_model()
                load_s = time.time() - t0
                after_load = gpu_memory_mb()
                t0 = time.time()
                backend.transcribe(clips[0][1], args.language)
                warmup_s = time.time() - t0
                clip_results = []
                for name, audio, dur in clips:
                    times = []
                    text = ""
                    lang = ""
                    for _ in range(args.reps):
                        t0 = time.time()
                        res = backend.transcribe(audio, args.language)
                        times.append(time.time() - t0)
                        text = res.text
                        lang = res.language
                    med = statistics.median(times)
                    clip_results.append(
                        {
                            "clip": name,
                            "duration_s": round(dur, 3),
                            "warm_median_s": round(med, 3),
                            "warm_min_s": round(min(times), 3),
                            "warm_max_s": round(max(times), 3),
                            "rtf_median": round(med / dur, 3),
                            "text": text,
                            "language": lang,
                        }
                    )
                sampler.stop()
                info = backend.info()
                after_load_used = after_load["used_mb"] if after_load else None
                record = {
                    "model": model,
                    "device": info.get("device"),
                    "compute_type": info.get("compute_type"),
                    "beam_size": beam_size,
                    "load_s": round(load_s, 3),
                    "warmup_s": round(warmup_s, 3),
                    "gpu_total_mb": total_mb,
                    "gpu_baseline_used_mb": baseline_mb,
                    "gpu_after_load_used_mb": after_load_used,
                    "gpu_peak_used_mb": sampler.peak_used_mb if sampler.samples else None,
                    "gpu_model_delta_mb": (after_load_used - baseline_mb)
                    if (after_load_used is not None and baseline_mb is not None)
                    else None,
                    "gpu_peak_delta_mb": (sampler.peak_used_mb - baseline_mb)
                    if (sampler.samples and baseline_mb is not None)
                    else None,
                    "vram_samples": sampler.samples,
                    "clips": clip_results,
                }
                results.append(record)
                print("BENCH " + json.dumps(record, ensure_ascii=False), flush=True)
                del backend
                gc.collect()
                time.sleep(1.0)

    if args.json_out:
        Path(args.json_out).write_text(json.dumps(results, ensure_ascii=False, indent=2), encoding="utf-8")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
