#!/usr/bin/env python3
"""Compile and run an XSim simulation of the audio_dsp_top wrapper.

Two modes:
  --core stub    : behavioral audio_dsp_core stub (fast wrapper contract tests)
  --core rtl     : HLS-generated audio_dsp_core RTL (passed with --core-rtl-dir)

Stages on the system temp drive (avoids the E:\\dev\\null gnu-make/`/dev/null`
pollution seen with Vitis tools), runs xvlog/xelab/xsim, copies logs and any
result summary back to --out.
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

VIVADO = r"F:\AMDDesignTools\2026.2\Vivado"
SETTINGS = os.path.join(VIVADO, "settings64.bat")


def stage_root() -> str:
    root = tempfile.gettempdir()
    return root


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--wrapper", required=True)
    ap.add_argument("--tb", required=True)
    ap.add_argument("--core", choices=["stub", "rtl"], default="stub")
    ap.add_argument("--core-rtl-dir", default="")
    ap.add_argument("--stub", default=os.path.join(os.path.dirname(os.path.abspath(__file__)),
                                                   "stub_audio_dsp_core.sv"))
    ap.add_argument("--out", required=True)
    ap.add_argument("--top", default="tb_wrapper")
    ap.add_argument("--timeout", type=int, default=3600)
    args = ap.parse_args()

    wrapper = os.path.abspath(args.wrapper)
    tb = os.path.abspath(args.tb)
    out_dir = os.path.abspath(args.out)
    stage = tempfile.mkdtemp(prefix="hwdsp-xsim-", dir=stage_root())
    srcs: list[str] = []
    shutil.copy2(wrapper, os.path.join(stage, os.path.basename(wrapper)))
    srcs.append(os.path.basename(wrapper))
    if args.core == "stub":
        shutil.copy2(os.path.abspath(args.stub), os.path.join(stage, "stub_audio_dsp_core.sv"))
        srcs.append("stub_audio_dsp_core.sv")
    else:
        rtl_files = sorted(glob.glob(os.path.join(os.path.abspath(args.core_rtl_dir), "*.v")))
        if not rtl_files:
            print(f"no RTL .v files in {args.core_rtl_dir}", file=sys.stderr)
            return 2
        os.makedirs(os.path.join(stage, "rtl"), exist_ok=True)
        for f in rtl_files:
            shutil.copy2(f, os.path.join(stage, "rtl", os.path.basename(f)))
            srcs.append(os.path.join("rtl", os.path.basename(f)))
    shutil.copy2(tb, os.path.join(stage, os.path.basename(tb)))
    srcs.append(os.path.basename(tb))
    # File list (keeps command line short for many RTL files).
    flist = os.path.join(stage, "files.f")
    with open(flist, "w", encoding="ascii") as f:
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
        f.write(f"call xelab.bat {args.top} -s {args.top}_sim -debug off > xelab_out.log 2>&1\r\n")
        f.write("echo XELAB_RC=%ERRORLEVEL%\r\n")
        f.write("if errorlevel 1 exit /b %ERRORLEVEL%\r\n")
        f.write(f"call xsim.bat {args.top}_sim -runall > xsim_out.log 2>&1\r\n")
        f.write("echo XSIM_RC=%ERRORLEVEL%\r\n")
        f.write("exit /b %ERRORLEVEL%\r\n")
    t0 = time.time()
    print(f"[xsim] stage={stage}", flush=True)
    os.makedirs(out_dir, exist_ok=True)
    proc = subprocess.run(["cmd.exe", "/c", bat], cwd=stage,
                          stdout=subprocess.PIPE, stderr=subprocess.STDOUT, timeout=args.timeout)
    print(f"[xsim] rc={proc.returncode} elapsed={time.time()-t0:.1f}s", flush=True)
    for name in ("xvlog_out.log", "xelab_out.log", "xsim_out.log"):
        src = os.path.join(stage, name)
        if os.path.exists(src):
            shutil.copy2(src, os.path.join(out_dir, name))
    with open(os.path.join(out_dir, "console.log"), "wb") as f:
        f.write(proc.stdout)
    shutil.rmtree(stage, ignore_errors=True)
    xsim_log = os.path.join(out_dir, "xsim_out.log")
    if os.path.exists(xsim_log):
        txt = open(xsim_log, encoding="utf-8", errors="replace").read()
        for line in txt.splitlines():
            if line.startswith(("CHECK ", "DEADLOCK ", "SUMMARY ")):
                print(line)
        if "SUMMARY " not in txt:
            print("no SUMMARY line; see", out_dir)
            return 1
        fail_line = [l for l in txt.splitlines() if l.startswith("SUMMARY ")]
        if fail_line:
            m = fail_line[-1]
            import re
            fm = re.search(r"fail=(\d+)", m)
            wd = "watchdog_timeout=1" in m
            if (fm and int(fm.group(1)) != 0) or wd:
                return 1
    return proc.returncode


if __name__ == "__main__":
    raise SystemExit(main())
