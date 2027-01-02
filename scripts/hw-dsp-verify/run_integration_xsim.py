#!/usr/bin/env python3
"""Run the wrapper + real HLS exported core RTL XSim integration test.

Stages audio_dsp_top.sv, the exported core Verilog, tb_integration.sv and
bypass_in.mem / bypass_out.mem (first 4 hops of the golden bypass vector),
then runs xvlog/xelab/xsim.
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


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--wrapper", default="../hardware/rtl/hw_dsp/audio_dsp_top.sv")
    ap.add_argument("--core-rtl-dir",
                    default="../hw-dsp-hls-ip/build/hls/audio_dsp_core/hls/impl/verilog")
    ap.add_argument("--vectors", default="hardware/sim/hwdsp/vectors")
    ap.add_argument("--tb", default=os.path.join(HERE, "tb_integration.sv"))
    ap.add_argument("--out", default="build/hw-dsp-verify/integration-xsim")
    ap.add_argument("--timeout", type=int, default=1800)
    ap.add_argument("--plusarg", default="")
    args = ap.parse_args()

    wrapper = os.path.abspath(args.wrapper)
    rtl_dir = os.path.abspath(args.core_rtl_dir)
    vectors = os.path.abspath(args.vectors)
    out_dir = os.path.abspath(args.out)
    rtl_files = sorted(glob.glob(os.path.join(rtl_dir, "*.v")))
    if not rtl_files:
        print(f"no exported core RTL in {rtl_dir}", file=sys.stderr)
        return 2
    v = parse_vec(os.path.join(vectors, "bypass.vec"))
    if len(v.input) < 512 or len(v.output) < 128:
        print("bypass.vec too short", file=sys.stderr)
        return 2

    stage = tempfile.mkdtemp(prefix="hwdsp-integ-", dir=tempfile.gettempdir())
    shutil.copy2(wrapper, os.path.join(stage, "audio_dsp_top.sv"))
    shutil.copy2(os.path.abspath(args.tb), os.path.join(stage, "tb_integration.sv"))
    srcs = ["audio_dsp_top.sv", "tb_integration.sv"]
    for f in sorted(glob.glob(os.path.join(rtl_dir, "*"))):
        if os.path.isfile(f):
            shutil.copy2(f, os.path.join(stage, os.path.basename(f)))
            if f.endswith(".v"):
                srcs.append(os.path.basename(f))
    with open(os.path.join(stage, "bypass_in.mem"), "w") as f:
        for w in v.input[:512]:
            f.write(f"{w:08x}\n")
    with open(os.path.join(stage, "bypass_out.mem"), "w") as f:
        for w in v.output[:128]:
            f.write(f"{w:08x}\n")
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
        f.write("call xelab.bat tb_integration -s tb_integration_sim -debug off > xelab_out.log 2>&1\r\n")
        f.write("echo XELAB_RC=%ERRORLEVEL%\r\n")
        f.write("if errorlevel 1 exit /b %ERRORLEVEL%\r\n")
        f.write(f"call xsim.bat tb_integration_sim -runall {args.plusarg} > xsim_out.log 2>&1\r\n")
        f.write("echo XSIM_RC=%ERRORLEVEL%\r\n")
        f.write("exit /b %ERRORLEVEL%\r\n")
    t0 = time.time()
    print(f"[xsim-integ] stage={stage} rtl_files={len(rtl_files)}", flush=True)
    proc = subprocess.run(["cmd.exe", "/c", bat], cwd=stage,
                          stdout=subprocess.PIPE, stderr=subprocess.STDOUT, timeout=args.timeout)
    print(f"[xsim-integ] rc={proc.returncode} elapsed={time.time()-t0:.1f}s", flush=True)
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
        if line.startswith(("CHECK ", "INFO ", "SUMMARY ", "PROBE ", "STUB_START")):
            print(line)
    m = [l for l in txt.splitlines() if l.startswith("SUMMARY ")]
    return 0 if m and "fail=0" in m[-1] and "watchdog=1" not in m[-1] else 1


if __name__ == "__main__":
    raise SystemExit(main())
