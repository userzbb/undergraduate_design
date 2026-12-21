"""Run the Ross source-level XSim checks with native Windows launchers."""

import argparse
import os
import runpy
import subprocess
import sys
from pathlib import Path
from unittest.mock import patch


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--vivado-bin", type=Path, required=True)
    parser.add_argument("--ross", type=Path, required=True, help="Vivado simulation skill directory")
    args = parser.parse_args()
    root = Path(__file__).resolve().parents[1]
    vivado_bin = args.vivado_bin.resolve(strict=True)
    runner = (args.ross / "scripts" / "simrtl.py").resolve(strict=True)
    tools = {name: vivado_bin / (f"{name}.bat" if os.name == "nt" else name)
             for name in ("xvlog", "xvhdl", "xelab", "xsim")}
    for launcher in tools.values():
        if not launcher.is_file():
            parser.error(f"Vivado launcher missing: {launcher}")

    original_run = subprocess.run

    def run_with_launcher(command, *positional, **kwargs):
        if isinstance(command, (list, tuple)) and command and command[0] in tools:
            command = [str(tools[command[0]]), *command[1:]]
        return original_run(command, *positional, **kwargs)

    os.chdir(root)
    os.environ["PATH"] = str(vivado_bin) + os.pathsep + os.environ["PATH"]
    sys.path.insert(0, str(runner.parent))
    sys.argv = [str(runner), "xsim-files", "hardware/rtl/zcap_core.sv", "hardware/sim/zcap_core_tb.sv",
                "--out", "build/xsim", "--name", "zcap_core", "--contract"]
    with patch("subprocess.run", side_effect=run_with_launcher):
        runpy.run_path(str(runner), run_name="__main__")


if __name__ == "__main__":
    main()
