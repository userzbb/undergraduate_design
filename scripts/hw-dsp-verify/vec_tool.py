#!/usr/bin/env python3
"""Independent parser / analyzer for `hwdsp-vector` v1 golden vectors.

This tool does not import or reuse the Go reference model or any HLS source.
It reads `hardware/sim/hwdsp/vectors/*.vec` and the contract constants
(`docs/hw-dsp.md`, `specs/001-audio-studio/contracts/hw-dsp.md`) directly so
the verification scripts can independently check golden-vector geometry,
streaming release schedule and signal statistics.
"""
from __future__ import annotations

import argparse
import glob
import json
import math
import os
import sys
from dataclasses import dataclass, field

BIN = 65536
SPEC_BINS = 512


@dataclass
class Vector:
    path: str
    name: str
    ctrl: int
    strength: int
    coefs: list[int]
    input_kind: str
    input_frames_n: int = 0
    lcg_seed: int = 0
    lcg_amp: int = 0
    output_start: int = -1
    output_frames: int = -1
    spectrum_seq: int = 0
    chunks: list[int] = field(default_factory=list)
    notes: str = ""
    input: list[int] = field(default_factory=list)
    output: list[int] = field(default_factory=list)
    spectrum: list[int] = field(default_factory=list)


def lcg_input(seed: int, amp: int, n: int) -> list[int]:
    state = seed & 0xFFFFFFFF
    out: list[int] = []
    for _ in range(n):
        frame = 0
        for shift in (0, 16):
            state = (state * 1664525 + 1013904223) & 0xFFFFFFFF
            s16 = (state >> 16) & 0xFFFF
            if s16 >= 0x8000:
                s16 -= 0x10000
            sample = (s16 * amp) >> 15
            frame |= (sample & 0xFFFF) << shift
        out.append(frame)
    return out


def parse_vec(path: str) -> Vector:
    v = Vector(path=path, name="", ctrl=0, strength=0, coefs=[], input_kind="")
    section = ""
    for raw in open(path, "r", encoding="utf-8"):
        line = raw.strip()
        if not line or line.startswith("#"):
            continue
        if line.startswith("[") and line.endswith("]"):
            section = line[1:-1]
            continue
        if not section:
            key, _, val = line.partition(":")
            key = key.strip()
            val = val.strip()
            if key == "name":
                v.name = val
            elif key == "ctrl":
                v.ctrl = int(val, 0)
            elif key == "strength":
                v.strength = int(val, 0)
            elif key == "coefs":
                v.coefs = [int(x, 0) for x in val.split()]
            elif key == "input":
                parts = val.split()
                v.input_kind = parts[0]
                if v.input_kind == "zeros":
                    v.input_frames_n = int(parts[1])
                elif v.input_kind == "lcg":
                    v.lcg_seed = int(parts[1], 0)
                    v.lcg_amp = int(parts[2], 0)
                    v.input_frames_n = int(parts[3])
                elif v.input_kind != "file":
                    raise ValueError(f"{path}: unknown input kind {v.input_kind}")
            elif key == "output_start":
                v.output_start = int(val, 0)
            elif key == "output_frames":
                v.output_frames = int(val, 0)
            elif key == "spectrum_seq":
                v.spectrum_seq = int(val, 0)
            elif key == "chunks":
                v.chunks = [int(x, 0) for x in val.split()]
            elif key == "notes":
                v.notes = val
            else:
                raise ValueError(f"{path}: unknown header key {key}")
        else:
            words = [int(x, 16) for x in line.split()]
            if section == "INPUT":
                v.input.extend(words)
            elif section == "OUTPUT":
                v.output.extend(words)
            elif section == "SPECTRUM":
                v.spectrum.extend(words)
            else:
                raise ValueError(f"{path}: unknown section {section}")
    if v.input_kind == "zeros":
        v.input = [0] * v.input_frames_n
    elif v.input_kind == "lcg":
        v.input = lcg_input(v.lcg_seed, v.lcg_amp, v.input_frames_n)
    elif v.input_kind == "file":
        v.input_frames_n = len(v.input)
    if len(v.coefs) != 30:
        raise ValueError(f"{path}: expected 30 coefs, got {len(v.coefs)}")
    return v


def s16(word: int, high: bool = False) -> int:
    x = ((word >> 16) if high else word) & 0xFFFF
    return x - 0x10000 if x >= 0x8000 else x


def output_frames_available(n: int) -> int:
    """Contract O(N) = 128 * max(0, floor(N/128) - 3)."""
    if n < 512:
        return 0
    return (n // 128 - 3) * 128


def rms(vals: list[int]) -> float:
    if not vals:
        return 0.0
    return math.sqrt(sum(x * x for x in vals) / len(vals))


def snr_db(ref: list[int], test: list[int]) -> float:
    if not ref or len(ref) != len(test):
        return float("-inf")
    sp = sum(x * x for x in ref)
    sn = sum((a - b) ** 2 for a, b in zip(ref, test))
    if sp == 0:
        return float("inf") if sn == 0 else float("-inf")
    if sn == 0:
        return float("inf")
    return 10.0 * math.log10(sp / sn)


def analyze(v: Vector) -> dict:
    out = v.output
    lo = [s16(w, False) for w in out]
    hi = [s16(w, True) for w in out]
    in_words = v.input
    # Content alignment: output frame k corresponds to processed input x[k].
    in_lo = [s16(w, False) for w in in_words]
    in_hi = [s16(w, True) for w in in_words]
    start = v.output_start
    end = start + v.output_frames
    info = {
        "name": v.name,
        "ctrl": f"0x{v.ctrl:08x}",
        "flags": {
            "enable": bool(v.ctrl & 1),
            "vocal": bool(v.ctrl & 2),
            "denoise": bool(v.ctrl & 4),
            "spectrum": bool(v.ctrl & 8),
            "biquad": bool(v.ctrl & 16),
            "noise_learn": bool(v.ctrl & 32),
        },
        "strength": v.strength,
        "input_kind": v.input_kind,
        "input_frames": len(in_words),
        "output_frames_stored": len(out),
        "output_start": start,
        "output_frames": v.output_frames,
        "expected_total_outputs": output_frames_available(len(in_words)),
        "window_end": end,
        "window_in_bounds": 0 <= start and v.output_frames == len(out) and end <= output_frames_available(len(in_words)),
        "spectrum_seq": v.spectrum_seq,
        "spectrum_bins": len(v.spectrum),
        "chunks": v.chunks,
        "chunks_sum": sum(v.chunks) if v.chunks else None,
        "notes": v.notes,
    }
    info["output_s16"] = {
        "zero_frames": sum(1 for l, r in zip(lo, hi) if l == 0 and r == 0),
        "rms": round(rms(lo + hi), 3),
        "max_abs": max([abs(x) for x in lo + hi] or [0]),
        "clipped_samples": sum(1 for x in lo + hi if x in (-32768, 32767)),
    }
    if v.input_kind != "zeros" and start + v.output_frames <= len(in_words):
        ref_l = in_lo[start:end]
        ref_r = in_hi[start:end]
        info["output_vs_input"] = {
            "snr_db": round(snr_db(ref_l + ref_r, lo + hi), 2),
            "rms_ratio": round(rms(lo + hi) / (rms(ref_l + ref_r) or 1.0), 4),
            "max_abs_diff": max([abs(a - b) for a, b in zip(ref_l + ref_r, lo + hi)] or [0]),
        }
    if v.spectrum:
        peak_bin = max(range(len(v.spectrum)), key=lambda k: v.spectrum[k])
        info["spectrum"] = {
            "peak_bin": peak_bin,
            "peak_freq_hz": round(peak_bin * 46.875, 2),
            "peak_mag": v.spectrum[peak_bin],
            "nonzero_bins": sum(1 for m in v.spectrum if m != 0),
        }
    return info


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--dir", default="hardware/sim/hwdsp/vectors")
    ap.add_argument("--json", default="")
    ap.add_argument("--brief", action="store_true")
    args = ap.parse_args()
    paths = sorted(glob.glob(os.path.join(args.dir, "*.vec")))
    if not paths:
        print(f"no .vec files under {args.dir}", file=sys.stderr)
        return 2
    rows = [analyze(parse_vec(p)) for p in paths]
    if args.brief:
        for r in rows:
            print(f"{r['name']:20s} in={r['input_frames']:5d} out={r['output_frames']:4d} "
                  f"start={r['output_start']:5d} O(N)={r['expected_total_outputs']:5d} "
                  f"ok={r['window_in_bounds']} seq={r['spectrum_seq']}")
    else:
        print(json.dumps(rows, indent=2))
    if args.json:
        os.makedirs(os.path.dirname(args.json), exist_ok=True)
        with open(args.json, "w", encoding="utf-8") as f:
            json.dump(rows, f, indent=2)
    bad = [r["name"] for r in rows if not r["window_in_bounds"]]
    if bad:
        print(f"FAIL window bounds: {bad}", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
