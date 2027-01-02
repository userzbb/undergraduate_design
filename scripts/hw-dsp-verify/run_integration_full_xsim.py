#!/usr/bin/env python3
"""Run the full wrapper + exported core RTL integration XSim test.

Covers: bypass 4-hop golden + backpressure, double soft reset + config
preservation + bit-identical rerun, CTRL[5] 1->1/abort semantics, and the
spectrum golden vector (22 hops, 512 output frames + 512 spectrum bins).
"""
from __future__ import annotations

import argparse
import glob
import os
import shutil
import subprocess
import sys
import tempfile
import time

HERE = os.path.dirname(os.path.abspath(__file__))
sys.path.insert(0, HERE)
from vec_tool import parse_vec  # noqa: E402

VIVADO = r"F:\AMDDesignTools\2026.2\Vivado"
SETTINGS = os.path.join(VIVADO, "settings64.bat")


def write_words(path: str, words) -> None:
    with open(path, "w") as f:
        for w in words:
            f.write(f"{int(w) & 0xFFFFFFFF:08x}\n")


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--wrapper", default="../hardware/rtl/hw_dsp/audio_dsp_top.sv")
    ap.add_argument("--core-rtl-dir",
                    default="../hw-dsp-hls/build/hls/audio_dsp_core/hls/impl/verilog")
    ap.add_argument("--vectors", default="hardware/sim/hwdsp/vectors")
    ap.add_argument("--tb", default=os.path.join(HERE, "tb_integration_full.sv"))
    ap.add_argument("--out", default="build/hw-dsp-verify/integration-xsim-full")
    ap.add_argument("--timeout", type=int, default=1800)
    args = ap.parse_args()

    wrapper = os.path.abspath(args.wrapper)
    rtl_dir = os.path.abspath(args.core_rtl_dir)
    vectors = os.path.abspath(args.vectors)
    out_dir = os.path.abspath(args.out)
    rtl_files = sorted(glob.glob(os.path.join(rtl_dir, "*.v")))
    if not rtl_files:
        print(f"no exported core RTL in {rtl_dir}", file=sys.stderr)
        return 2
    byp = parse_vec(os.path.join(vectors, "bypass.vec"))
    spec = parse_vec(os.path.join(vectors, "spectrum.vec"))
    if len(byp.input) < 512 or len(byp.output) < 128:
        print("bypass.vec too short", file=sys.stderr)
        return 2
    if len(spec.input) < 2816 or len(spec.output) < 512 or len(spec.spectrum) < 512:
        print("spectrum.vec too short", file=sys.stderr)
        return 2

    stage = tempfile.mkdtemp(prefix="hwdsp-integfull-", dir=tempfile.gettempdir())
    shutil.copy2(wrapper, os.path.join(stage, "audio_dsp_top.sv"))
    shutil.copy2(os.path.abspath(args.tb), os.path.join(stage, "tb_integration_full.sv"))
    srcs = ["audio_dsp_top.sv", "tb_integration_full.sv"]
    for f in sorted(glob.glob(os.path.join(rtl_dir, "*"))):
        if os.path.isfile(f):
            shutil.copy2(f, os.path.join(stage, os.path.basename(f)))
            if f.endswith(".v"):
                srcs.append(os.path.basename(f))
    write_words(os.path.join(stage, "bypass_in.mem"), byp.input[:512])
    write_words(os.path.join(stage, "bypass_out.mem"), byp.output[:128])
    write_words(os.path.join(stage, "spectrum_in.mem"), spec.input[:2816])
    write_words(os.path.join(stage, "spectrum_out.mem"), spec.output[:512])
    write_words(os.path.join(stage, "spectrum_bins.mem"), spec.spectrum[:512])
    with open(os.path.join(stage, "files.f"), "w") as f:
        for s in srcs:
            f.write(s.replace("\\", "/") + "\n")
    bat = os.path.join(stage, "run.bat")
    with open(bat, "w", encoding="ascii") as f:
        f.write("@echo off\r\n")
        f.write(f"call {SETTINGS} >nul 2>&1\r\n")
        f.write(f"cd /d {stage}\r\n")
        f.write("call xvlog.bat -sv -f files.f > xvlog_out.log 2>&1\r\n")
        f.write("echo XVLOG_RC=%ERRORLEVEL%\r\n")
        f.write("if errorlevel 1 exit /b %ERRORLEVEL%\r\n")
        f.write("call xelab.bat tb_integration_full -s tb_integration_full_sim -debug off > xelab_out.log 2>&1\r\n")
        f.write("echo XELAB_RC=%ERRORLEVEL%\r\n")
        f.write("if errorlevel 1 exit /b %ERRORLEVEL%\r\n")
        f.write("call xsim.bat tb_integration_full_sim -runall > xsim_out.log 2>&1\r\n")
        f.write("echo XSIM_RC=%ERRORLEVEL%\r\n")
        f.write("exit /b %ERRORLEVEL%\r\n")
    t0 = time.time()
    print(f"[xsim-integfull] stage={stage} rtl_files={len(rtl_files)}", flush=True)
    proc = subprocess.run(["cmd.exe", "/c", bat], cwd=stage,
                          stdout=subprocess.PIPE, stderr=subprocess.STDOUT, timeout=args.timeout)
    print(f"[xsim-integfull] rc={proc.returncode} elapsed={time.time()-t0:.1f}s", flush=True)
    os.makedirs(out_dir, exist_ok=True)
    for name in ("xvlog_out.log", "xelab_out.log", "xsim_out.log"):
        src = os.path.join(stage, name)
        if os.path.exists(src):
            shutil.copy2(src, os.path.join(out_dir, name))
    with open(os.path.join(out_dir, "console.log"), "wb") as f:
        f.write(proc.stdout)
    shutil.rmtree(stage, ignore_errors=True)
    xlog = os.path.join(out_dir, "xsim_out.log")
    if not os.path.exists(xlog):
        print("no xsim log; see", out_dir)
        return 1
    txt = open(xlog, encoding="utf-8", errors="replace").read()
    for line in txt.splitlines():
        if line.startswith(("CHECK ", "INFO ", "SUMMARY ")) or "Error" in line or "error" in line.lower():
            print(line)
    fail = sum(1 for line in txt.splitlines() if line.startswith("CHECK ") and " FAIL" in line)
    return 0 if fail == 0 and "watchdog=1" not in txt else 1


if __name__ == "__main__":
    raise SystemExit(main())
