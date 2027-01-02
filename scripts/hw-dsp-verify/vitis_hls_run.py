#!/usr/bin/env python3
"""Run a Vitis HLS flow in an isolated staging directory.

Why staging: Vitis HLS 2026.2 csim generates a makefile containing
`-include /dev/null`. A Windows-native GNU make resolves `/dev/null` on the
current drive; if `<drive>:\\dev\\null` exists as a regular file (environment
pollution observed on this host, E:\\dev\\null), csim fails with
"missing separator". Staging the project on the system drive (where no
`dev\\null` exists) avoids touching that file and keeps the repo clean.

Usage:
  python scripts/hw-dsp-verify/vitis_hls_run.py --project build/hwdsp-csim \
      --flow csim --out build/hw-dsp-verify/csim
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

VITIS = r"F:\AMDDesignTools\2026.2\Vitis"
SETTINGS = VITIS + r"\settings64.bat"


def safe_temp_root() -> str:
    root = tempfile.gettempdir()
    drive = os.path.splitdrive(root)[0]
    candidate = os.path.join(drive + os.sep, "dev", "null")
    if os.path.exists(candidate):
        # Prefer the system drive when the temp dir's drive is polluted.
        for letter in ("C:", "D:", "F:"):
            if not os.path.exists(letter + r"\dev\null") and os.path.isdir(letter + "\\"):
                base = os.path.join(letter + "\\", "Users", os.environ.get("USERNAME", "user"),
                                    "AppData", "Local", "Temp")
                if os.path.isdir(base):
                    return base
    return root


def run_flow(project: str, flow: str, out_dir: str, work_name: str = "work",
             config_name: str = "hls_config.cfg", keep_stage: bool = False,
             timeout: int = 3600) -> int:
    project = os.path.abspath(project)
    out_dir = os.path.abspath(out_dir)
    if not os.path.exists(os.path.join(project, config_name)):
        print(f"missing {config_name} in {project}", file=sys.stderr)
        return 2
    stage_root = safe_temp_root()
    stage = tempfile.mkdtemp(prefix="hwdsp-hls-", dir=stage_root)
    proj_stage = os.path.join(stage, "proj")
    shutil.copytree(project, proj_stage,
                    ignore=shutil.ignore_patterns(work_name, "*.log", "*.jou"))
    if flow == "csynth":
        tool_cmd = (f"v++ --compile --mode hls --config {config_name} "
                    f"--work_dir {work_name}")
    else:
        tool_cmd = (f"vitis-run --mode hls --config {config_name} "
                    f"--work_dir {work_name} --{flow}")
    bat = os.path.join(proj_stage, "run_flow.bat")
    with open(bat, "w", encoding="ascii") as f:
        f.write("@echo off\r\n")
        f.write(f"call {SETTINGS} >nul 2>&1\r\n")
        f.write(f"cd /d {proj_stage}\r\n")
        f.write(tool_cmd + "\r\n")
        f.write("echo VITIS_RC=%ERRORLEVEL%\r\n")
        f.write("exit /b %ERRORLEVEL%\r\n")
    t0 = time.time()
    print(f"[vitis_hls_run] stage={proj_stage}", flush=True)
    print(f"[vitis_hls_run] flow={flow} project={project}", flush=True)
    with open(os.path.join(project, f"console_{flow}.log"), "w", encoding="utf-8", errors="replace") as logf:
        p = subprocess.Popen(["cmd.exe", "/c", bat], cwd=proj_stage,
                             stdout=logf, stderr=subprocess.STDOUT)
        try:
            rc = p.wait(timeout=timeout)
        except subprocess.TimeoutExpired:
            p.kill()
            rc = 124
    elapsed = time.time() - t0
    print(f"[vitis_hls_run] rc={rc} elapsed={elapsed:.1f}s", flush=True)

    # Preserve console log + report/logs from the work dir.
    os.makedirs(out_dir, exist_ok=True)
    shutil.copy2(os.path.join(project, f"console_{flow}.log"), os.path.join(out_dir, f"console_{flow}.log"))
    work_stage = os.path.join(proj_stage, work_name)
    for sub in ("reports", "logs", os.path.join("hls", "csim", "report"),
                os.path.join("hls", "sim", "report"), os.path.join("hls", "syn", "report"),
                os.path.join("hls", "syn", "verilog"),
                os.path.join("hls", "impl", "report"),
                os.path.join("hls", "impl", "ip", "hdl", "verilog")):
        src = os.path.join(work_stage, sub)
        if os.path.isdir(src):
            dst = os.path.join(out_dir, "work", sub)
            shutil.copytree(src, dst, dirs_exist_ok=True)
    summary = os.path.join(work_stage, f"work.hlsrun_{flow}_summary")
    if os.path.exists(summary):
        shutil.copy2(summary, os.path.join(out_dir, os.path.basename(summary)))
    for z in glob.glob(os.path.join(work_stage, "*.zip")):
        shutil.copy2(z, os.path.join(out_dir, os.path.basename(z)))
    if keep_stage:
        print(f"[vitis_hls_run] stage kept at {proj_stage}", flush=True)
    else:
        shutil.rmtree(stage, ignore_errors=True)
    return rc


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--project", required=True)
    ap.add_argument("--flow", required=True, choices=["csim", "csynth", "cosim", "impl"])
    ap.add_argument("--out", required=True)
    ap.add_argument("--work-name", default="work")
    ap.add_argument("--config-name", default="hls_config.cfg")
    ap.add_argument("--keep-stage", action="store_true")
    ap.add_argument("--timeout", type=int, default=3600)
    args = ap.parse_args()
    return run_flow(args.project, args.flow, args.out, args.work_name,
                    args.config_name, args.keep_stage, args.timeout)


if __name__ == "__main__":
    raise SystemExit(main())
