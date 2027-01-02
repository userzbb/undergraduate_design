#!/usr/bin/env python3
"""Build and run the independent golden-vector csim against the HLS core.

Copies the HLS core sources (read-only from the sibling worktree) plus this
worker's own testbench (`tb_hwdsp_vectors.cpp`) and the committed golden
vectors into a staging project, runs `vitis-run --mode hls --csim` through
the isolated C:-drive staging runner, parses the per-vector RESULT lines and
writes a JSON summary.

Usage:
  python scripts/hw-dsp-verify/run_vector_csim.py \
      [--hls-src ../hw-dsp-hls/hardware/hls] \
      [--vectors hardware/sim/hwdsp/vectors] \
      [--out build/hw-dsp-verify/csim]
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

VECTOR_NAMES = [
    "silence", "bypass", "vocal_mix", "vocal_colocated",
    "biquad_chain", "spectrum", "noise_learn_denoise", "stream_chunks",
]


def write_config(path: str) -> None:
    with open(path, "w", encoding="ascii") as f:
        f.write("part=xc7z020clg400-2\n")
        f.write("[hls]\n")
        f.write("syn.top=audio_dsp_core\n")
        f.write("syn.file=audio_dsp_core.cpp\n")
        f.write("tb.file=tb_hwdsp_vectors.cpp\n")
        f.write("clock=10\n")
        f.write("syn.cflags=-std=c++17\n")
        f.write("tb.cflags=-std=c++17\n")
        f.write("syn.compile.pipeline_loops=0\n")
        f.write("csim.argv=\n")


def parse_result(line: str) -> dict:
    out: dict = {}
    for m in re.finditer(r'(\w+)=("([^"]*)"|\S+)', line):
        key = m.group(1)
        val = m.group(3) if m.group(3) is not None else m.group(2)
        if val.isdigit() or (val.startswith("-") and val[1:].isdigit()):
            out[key] = int(val)
        else:
            try:
                out[key] = float(val)
            except ValueError:
                out[key] = val
    return out


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--hls-src", default="../hw-dsp-hls/hardware/hls")
    ap.add_argument("--vectors", default="hardware/sim/hwdsp/vectors")
    ap.add_argument("--project", default="build/hwdsp-csim-project")
    ap.add_argument("--out", default="build/hw-dsp-verify/csim")
    ap.add_argument("--timeout", type=int, default=3600)
    args = ap.parse_args()

    hls_src = os.path.abspath(args.hls_src)
    vectors = os.path.abspath(args.vectors)
    project = os.path.abspath(args.project)
    out_dir = os.path.abspath(args.out)

    for fn in ("audio_dsp_core.cpp", "audio_dsp_core.h", "hwdsp_tables.h"):
        if not os.path.exists(os.path.join(hls_src, fn)):
            print(f"missing HLS source: {hls_src}/{fn}", file=sys.stderr)
            return 2

    if os.path.isdir(project):
        shutil.rmtree(project)
    os.makedirs(os.path.join(project, "vectors"), exist_ok=True)
    for fn in ("audio_dsp_core.cpp", "audio_dsp_core.h", "hwdsp_tables.h"):
        shutil.copy2(os.path.join(hls_src, fn), os.path.join(project, fn))
    shutil.copy2(os.path.join(HERE, "tb_hwdsp_vectors.cpp"),
                 os.path.join(project, "tb_hwdsp_vectors.cpp"))
    for name in VECTOR_NAMES:
        src = os.path.join(vectors, name + ".vec")
        if not os.path.exists(src):
            print(f"missing vector: {src}", file=sys.stderr)
            return 2
        shutil.copy2(src, os.path.join(project, "vectors", name + ".vec"))
    write_config(os.path.join(project, "hls_config.cfg"))

    rc = run_flow(project, "csim", out_dir, timeout=args.timeout)
    log_path = os.path.join(out_dir, "console_csim.log")
    log = open(log_path, encoding="utf-8", errors="replace").read() if os.path.exists(log_path) else ""

    results = []
    edges = []
    summary_line = ""
    for line in log.splitlines():
        s = line.strip()
        if s.startswith("RESULT "):
            results.append(parse_result(s))
        elif s.startswith("EDGE "):
            edges.append(parse_result(s))
        elif s.startswith("SUMMARY "):
            summary_line = s
    ok = (
        rc == 0
        and "CSim done with 0 errors." in log
        and len(results) == len(VECTOR_NAMES)
        and all(r.get("status") == "PASS" for r in results)
        and summary_line.endswith("failed=0 edge=PASS")
    )
    # Hash the staged (actually compiled) sources, not the live sibling tree
    # (which may be edited concurrently by the core owner).
    hashes = {}
    for fn in ("audio_dsp_core.cpp", "audio_dsp_core.h", "hwdsp_tables.h"):
        data = open(os.path.join(project, fn), "rb").read()
        hashes[fn] = hashlib.sha256(data).hexdigest()
    report = {
        "flow": "csim",
        "hls_src": hls_src,
        "source_sha256": hashes,
        "rc": rc,
        "csim_done": "CSim done with 0 errors." in log,
        "results": results,
        "edges": edges,
        "summary_line": summary_line,
        "ok": ok,
    }
    os.makedirs(out_dir, exist_ok=True)
    with open(os.path.join(out_dir, "csim_results.json"), "w", encoding="utf-8") as f:
        json.dump(report, f, indent=2)

    print(f"{'vector':22s} {'status':6s} {'out':>5s} {'cmp':>5s} {'mis':>4s} {'max':>5s} {'snr':>8s} sched tlast spec seq status")
    for r in results:
        print(f"{str(r.get('vector','?')):22s} {str(r.get('status','?')):6s} "
              f"{int(r.get('total_out', -1)):5d} {int(r.get('compared', -1)):5d} "
              f"{int(r.get('mismatches', -1)):4d} {int(r.get('max_abs_diff', -1)):5d} "
              f"{r.get('snr_db', 0):8.2f} "
              f"{r.get('schedule_ok','?')} {r.get('tlast_ok','?')} {r.get('spectrum_ok','?')} "
              f"{r.get('spectrum_seq','?')} r{r.get('ready','?')}/l{r.get('learning','?')}/p{r.get('progress','?')}/e{r.get('err_sticky','?')} "
              f"{r.get('note','')}")
    for e in edges:
        print("EDGE", e)
    print(summary_line or "no SUMMARY line")
    print(f"csim rc={rc} csim_done={'CSim done with 0 errors.' in log} ok={ok}")
    return 0 if ok else 1


if __name__ == "__main__":
    raise SystemExit(main())
