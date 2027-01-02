#!/usr/bin/env python3
"""Run Vitis HLS C synthesis (csynth) on the audio_dsp_core HLS C++ core and
extract resource / timing / latency summary from csynth.rpt.

The sibling worktree source is copied read-only into a staging project and
built in an isolated C:-drive directory (see vitis_hls_run.py). Results are
copied to the out dir and summarized in JSON.

Usage:
  python scripts/hw-dsp-verify/run_core_csynth.py \
      [--hls-src ../hw-dsp-hls/hardware/hls] \
      [--out build/hw-dsp-verify/csynth] [--timeout 3600]
"""
from __future__ import annotations

import argparse
import hashlib
import json
import os
import re
import shutil
import sys

HERE = os.path.dirname(os.path.abspath(__file__))
sys.path.insert(0, HERE)
from vitis_hls_run import run_flow  # noqa: E402


def write_config(path: str) -> None:
    with open(path, "w", encoding="ascii") as f:
        f.write("part=xc7z020clg400-2\n")
        f.write("[hls]\n")
        f.write("syn.top=audio_dsp_core\n")
        f.write("syn.file=audio_dsp_core.cpp\n")
        f.write("clock=10\n")
        f.write("syn.cflags=-std=c++17\n")
        f.write("syn.compile.pipeline_loops=0\n")
        f.write("package.output.format=ip\n")


def num(v: str) -> int:
    try:
        return int(v)
    except ValueError:
        return -1


def parse_report(rpt: str, console_log: str = "") -> dict:
    info: dict = {"modules": {}}
    for line in rpt.splitlines():
        if line.startswith("|+ audio_dsp_core"):
            cells = [c.strip() for c in line.split("|")]
            # [1]=+ audio_dsp_core [2]Issue [3]Violation [4]IterLat [5]Interval
            # [6]Trip [7]Pipelined [8]Latency(cycles) [9]ns [10]Slack
            # [11]BRAM [12]DSP [13]FF [14]LUT [15]URAM
            if len(cells) >= 16:
                info["top_interval_cycles"] = num(cells[5])
                info["top_latency_cycles"] = num(cells[8])
                info["top_latency_ns"] = cells[9]
                info["slack_ns"] = cells[10]
                for key, idx in (("bram", 11), ("dsp", 12), ("ff", 13), ("lut", 14)):
                    m = re.match(r"(\d+)", cells[idx])
                    info[key] = int(m.group(1)) if m else -1
            break
    # Per-module rows (only the top-level summary table lines starting '| + ').
    for line in rpt.splitlines():
        if line.startswith("| + ") or line.startswith("|  + "):
            cells = [c.strip() for c in line.split("|")]
            name = cells[1].lstrip("+ ").strip() if len(cells) > 1 else ""
            if len(cells) >= 16 and name in (
                "fft_fixed_512_s", "fft_fixed_1024_s", "vocal_process",
                "denoise_apply_frame", "denoise_accumulate_frame",
                "denoise_finish_learning", "spectrum_compute", "biquad_process",
                "reset_state", "vocal_mask_q16", "div_u_bits_48_s", "isqrt48",
            ):
                info["modules"][name] = {
                    "latency_cycles": num(cells[8]),
                    "interval_cycles": num(cells[5]) if cells[5] != "-" else None,
                    "issue": cells[2],
                }
        # loops inside key modules: rows starting '|  o ' or '|   o '
        m = re.match(r"\|\s*o\s+(\S+)\s*\|(.*)", line)
    if console_log:
        m = re.search(r"Estimated Fmax:\s*([\d.]+)\s*MHz", console_log)
        if m:
            info["fmax_mhz"] = float(m.group(1))
    return info


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--hls-src", default="../hw-dsp-hls/hardware/hls")
    ap.add_argument("--project", default="build/hwdsp-csynth-project")
    ap.add_argument("--out", default="build/hw-dsp-verify/csynth")
    ap.add_argument("--timeout", type=int, default=3600)
    ap.add_argument("--from-out", default="", help="parse existing out dir instead of running csynth")
    args = ap.parse_args()

    hls_src = os.path.abspath(args.hls_src)
    project = os.path.abspath(args.project)
    out_dir = os.path.abspath(args.out)
    rc = 0
    if not args.from_out:
        for fn in ("audio_dsp_core.cpp", "audio_dsp_core.h", "hwdsp_tables.h"):
            if not os.path.exists(os.path.join(hls_src, fn)):
                print(f"missing HLS source: {hls_src}/{fn}", file=sys.stderr)
                return 2
        if os.path.isdir(project):
            shutil.rmtree(project)
        os.makedirs(project, exist_ok=True)
        for fn in ("audio_dsp_core.cpp", "audio_dsp_core.h", "hwdsp_tables.h"):
            shutil.copy2(os.path.join(hls_src, fn), os.path.join(project, fn))
        write_config(os.path.join(project, "hls_config.cfg"))
        rc = run_flow(project, "csynth", out_dir, timeout=args.timeout)

    rpt_path = None
    for root, _dirs, files in os.walk(out_dir):
        for fn in files:
            if fn == "csynth.rpt":
                rpt_path = os.path.join(root, fn)
                break
        if rpt_path:
            break
    info: dict = {"rc": rc, "report": rpt_path, "source_sha256": {}}
    if not args.from_out:
        for fn in ("audio_dsp_core.cpp", "audio_dsp_core.h", "hwdsp_tables.h"):
            info["source_sha256"][fn] = hashlib.sha256(
                open(os.path.join(project, fn), "rb").read()).hexdigest()
    else:
        prev = os.path.join(out_dir, "csynth_summary.json")
        if os.path.exists(prev):
            try:
                info["source_sha256"] = json.load(open(prev)).get("source_sha256", {})
            except Exception:
                pass
    if rpt_path:
        rpt = open(rpt_path, encoding="utf-8", errors="replace").read()
        clog_path = os.path.join(out_dir, "console_csynth.log")
        clog = open(clog_path, encoding="utf-8", errors="replace").read() if os.path.exists(clog_path) else ""
        info.update(parse_report(rpt, clog))
        info["report_head"] = "\n".join(rpt.splitlines()[:120])
    # Also capture compile log error lines.
    info["errors"] = []
    for root, _dirs, files in os.walk(out_dir):
        for fn in files:
            if fn.endswith(".log") and ("compile" in fn or "console" in fn):
                txt = open(os.path.join(root, fn), encoding="utf-8", errors="replace").read()
                info["errors"] += [l for l in txt.splitlines() if "ERROR" in l][:20]
    os.makedirs(out_dir, exist_ok=True)
    with open(os.path.join(out_dir, "csynth_summary.json"), "w", encoding="utf-8") as f:
        json.dump(info, f, indent=2)
    print(json.dumps({k: v for k, v in info.items() if k not in ("report_head",)}, indent=2))
    return 0 if rc == 0 and rpt_path else 1


if __name__ == "__main__":
    raise SystemExit(main())
