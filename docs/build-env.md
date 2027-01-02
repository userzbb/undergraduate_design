# Build Environment and Toolchains

Concrete, verified setup of the two build machines, every tool they need, the
repository/runner configuration they consume, and the CI dispatch order. The
workflow matrix and input reference stay in `docs/ci.md`.

All values below were read from the actual hosts on 2027-01-02; none of these
paths are in the repository or the workflows — they only live on the machines
or in GitHub repository variables.

## 1. Hosts and roles

| Host | Address / login | Role |
|---|---|---|
| Windows 11 dev PC `DESKTOP-C0BNLNU` | local user `zizim` | Go client build, PL (Vivado 2026.2 + XSim), Go board cross-build, self-hosted runner `zcap-vivado-win11` |
| Ubuntu 24.04 VM `zior` | `ssh miku@192.168.159.150` | AMD EDF 2026.2 BitBake image build, self-hosted runner `zcap-edf-vm` |
| GitHub-hosted runners | — | `ci.yml` (Linux + Windows), `release-client.yml` |

## 2. Windows 11 host

### 2.1 Installed tools (verified)

| Tool | Where | Used by |
|---|---|---|
| Vivado 2026.2 (`vivado.bat`, `dtc.exe`) | `F:\AMDDesignTools\2026.2\Vivado\bin` (on `PATH`) | `hardware/bd/rebuild.tcl`, `scripts/sim-pl.ps1` |
| SDTGen (`sdtgen.bat`) | `F:\AMDDesignTools\2026.2\Vivado\bin` (on `PATH`) | `build-hardware.yml` SDT step |
| PowerShell 7 (`pwsh`) | `C:\Program Files\PowerShell\7\pwsh.exe` | XSim gate, workflow steps |
| Go | `go1.26.4 windows/amd64` (`go.mod` asks ≥ 1.24) | client, `audio-noded` cross-build, tests |
| Node / npm | v26.14.0 / 11.21.3 | frontend |
| Wails CLI v2 | v2.11.0 | client build |
| ffmpeg | `scoop` shim | client multi-format decode |
| uv / Python | uv 0.13.15 / Python 3.12 | PC ASR service, pytest |
| NSIS (`makensis`) | **not installed locally** | installer only; hosted `ci.yml` installs it (choco), or run `wails build` without `-nsis` |

Git for Windows ships with the GitHub runner (`F:\Program Files\Git`).

### 2.2 Go client build

```powershell
cd frontend
npm ci
npm run build                 # outputs cmd/audio-link/web

cd ../cmd/audio-link
wails build -platform windows/amd64          # -> build/bin/audio-link.exe
wails build -platform windows/amd64 -nsis    # + audio-link-amd64-installer.exe (needs NSIS)
```

Tests: `go vet ./...`, `go test ./...`, `frontend && npm run build`,
`uv run --project asr --frozen pytest -q`. The same commands run on hosted CI
(`.github/workflows/ci.yml`); its Windows job installs Wails CLI and NSIS and
uploads `audio-link-windows`.

### 2.3 Board daemon cross-build

```bash
bash scripts/build-board.sh
```

Runs `GOOS=linux GOARCH=arm GOARM=7 CGO_ENABLED=0 go build ./cmd/audio-noded`
and stages the binary into
`linux/image/meta-audio/recipes-apps/audio-noded/files/audio-noded`.
`build-image.yml` calls this script itself, so no manual step is needed before
dispatching the image workflow.

The optional hardware DSP accelerator also ships an out-of-tree kernel module
recipe `linux/image/meta-audio/recipes-kernel/audio-dma/audio-dma_0.1.bb`
(`inherit module`, `KERNEL_MODULE_AUTOLOAD += "audio_dma"`, source
`files/audio_dma.c` + `files/Makefile`); `audio-noded` `RRECOMMENDS` it, so a
normal `bitbake edf-linux-disk-image` builds and installs `audio_dma.ko` and
its `/dev/audio_dma` char device. The module is built by the kernel's own
kbuild via `module.bbclass` (`STAGING_KERNEL_DIR`/`STAGING_KERNEL_BUILDDIR`)
with the Yocto cross toolchain — no Go or host toolchain is involved. No
manual staging step is required for the `.bb` recipe.

Manual out-of-tree compile check (used to verify the module against the EDF
2026.2 kernel tree, Linux `6.18.40-xilinx` ARMv7, on the Ubuntu host; no
BitBake run): point `PATH` at the task's `gcc-cross-arm` and `binutils-cross-arm`
`usr/bin/arm-amd-linux-gnueabi` directories under
`$AUDIO_PROJECT/../tmp/sysroots-components/x86_64/`, then

```bash
export ARCH=arm CROSS_COMPILE=arm-amd-linux-gnueabi-
make -C <kernel-source-dir> O=<kernel-build-artifacts-dir> M=<audio-dma files dir> modules
```

The kernel module recipe itself was only statically reviewed outside BitBake;
the module `.ko` did compile cleanly with the EDF kernel build tree.

### 2.4 PL build and simulation

```powershell
make sim                                                  # XSim gate, requires TEST_PASS
make pl                                                   # Vivado project in build/vivado + bitstream/XSA
# direct equivalents:
pwsh -NoProfile -File scripts/sim-pl.ps1
vivado -mode batch -source hardware/bd/rebuild.tcl -tclargs --bitstream
```

`rebuild.tcl` writes `build/vivado/audio_routed.xsa`, `audio.xsa`,
`audio_timing.rpt`, `audio_utilization.rpt` and fails unless Vivado is 2026.2
with WNS ≥ 0 and zero unconstrained internal endpoints. `AUDIO_VIVADO_BIN` can
point at `vivado.bat` or its `bin` directory instead of relying on `PATH`.

### 2.5 Self-hosted Windows runner `zcap-vivado-win11`

- Directory: `C:\actions-runner-zcap` (agent `zcap-vivado-win11`), labels
  `self-hosted, Windows, X64, zcap-vivado`.
- **No Windows service is installed.** Start it manually (keep the window
  open, or run it from Task Scheduler / a terminal):

  ```powershell
  $env:GIT_CONFIG_GLOBAL = 'C:\actions-runner-zcap\.gitconfig-empty'
  cd C:\actions-runner-zcap
  .\bin\Runner.Listener.exe run
  ```

- `GIT_CONFIG_GLOBAL` is required on this host. The user's global
  `%USERPROFILE%\.gitconfig` contains
  `url.git@github.com:.insteadOf = https://github.com/`, and
  `actions/checkout@v4` copies that file into its temporary `HOME`, rewrites
  the HTTPS remote to SSH and fails with `Host key verification failed`.
  Pointing `GIT_CONFIG_GLOBAL` at an empty file hides the rewrite; the
  alternative is deleting the `insteadOf` entry from `.gitconfig` for the
  duration of the run (the old zcap workflow removed and restored it, the
  current workflows do not).
- `AUDIO_HARDWARE_RUNNER_LABELS` in the repository must match these labels
  because they differ from the workflow default (`vivado`).

## 3. Ubuntu EDF host (`zior`, `192.168.159.150`, user `miku`)

### 3.1 Layout

```
/home/miku/Projects/ax7z020-edf-2026.2/
├── audio-init.sh                  # sourced by build-image.yml (AUDIO_EDF_SOURCES)
├── sdt-audio/                     # SDT from the latest audio-sdt artifact
├── sources/
│   ├── edf-init-build-env         # EDF env script: must be sourced with build dir
│   ├── sources/                   # EDF 2026.2 Yocto/AMD repositories
│   └── build/                     # BitBake build dir (AUDIO_PROJECT)
│       ├── conf/bblayers.conf
│       ├── conf/local.conf
│       ├── conf/machine/zynq-ax7z020-zcap.conf (+ include/, dts/)
│       └── tmp/deploy/images/...
/home/miku/Projects/audio-link-src/linux/   # rsynced copy of linux/ from the workflow checkout
/home/miku/actions-runner/                  # GitHub runner (zcap-edf-vm)
```

Useful facts:

- `edf-init-build-env` sets `ROOT` from its own location and runs
  `oe-init-build-env "$@"`. Sourcing it **without** a build dir argument creates
  `build` in the current directory, so source it from `sources/` or pass
  `build`.
- After sourcing, `gen-machine-conf` is on `PATH` (`sources/sources/meta-xilinx/meta-xilinx-core/gen-machine-conf`).
- Domain file for Zynq Linux domain:
  `/home/miku/Projects/ax7z020-edf-2026.2/sources/sources/meta-xilinx/meta-xilinx-standalone-sdt/conf/domainyaml/zynq-linux-only-base.yaml`.
- EDF 2026.2 core reports `LAYERSERIES_CORENAMES = "wrynose"`; every added
  layer must list `wrynose` in `LAYERSERIES_COMPAT_<collection>`.
  `linux/image/meta-audio/conf/layer.conf` was fixed accordingly (commit
  `de003c7`).

### 3.2 Runner `zcap-edf-vm`

- Installed at `/home/miku/actions-runner`, labels
  `self-hosted, Linux, X64, zcap-edf` (differs from the default `edf`, so
  `AUDIO_IMAGE_RUNNER_LABELS` must match).
- `go` is **not** installed on the VM; `build-image.yml` uses
  `actions/setup-go@v5`, which installs Go into the runner job.
- `gh` is installed on the VM (`apt-get install gh`, 2.45.0) because the
  workflow's SDT step calls `gh run download`; the runner had no `gh` until
  2027-01-02 and the first `build-image` dispatch failed with exit 127 there.
- BitBake runs as the runner's user without extra AppArmor wrapping; the old
  zcap workflow's `aa-exec -p zcap-edf-bitbake` wrapper is not needed.

### 3.3 `audio-init.sh` (value of `AUDIO_EDF_SOURCES`)

`build-image.yml` builds `audio-noded` in the runner checkout and never copies
`linux/` into the EDF project (the old zcap workflow did an explicit `rsync`).
The wrapper closes that gap and pins the build directory:

```sh
#!/bin/sh
# Sourced by build-image.yml with CWD = the runner checkout (GITHUB_WORKSPACE).
AUDIO_LAYER_SYNC=/home/miku/Projects/audio-link-src
mkdir -p "$AUDIO_LAYER_SYNC"
if [ -d "$PWD/linux" ]; then
  rsync -a --delete --exclude '\.git' "$PWD/linux/" "$AUDIO_LAYER_SYNC/linux/"
fi
cd /home/miku/Projects/ax7z020-edf-2026.2/sources
. ./edf-init-build-env build
```

### 3.4 Project configuration prepared for `meta-audio`

- `sources/build/conf/bblayers.conf`: the old
  `.../undergraduate_design/linux/image/meta-zcap` line was replaced by
  `/home/miku/Projects/audio-link-src/linux/image/meta-audio` (the stable path
  written by `audio-init.sh`; collection `audio`, priority 10).
- `sources/build/conf/local.conf`:
  `IMAGE_INSTALL:append:amd-cortexa9thf-neon-common = " audio-noded"`
  (was `" zcap"`; the recipe package is `audio-noded`).
- The `meta-zcap` layer is no longer in `BBLAYERS`; its recipes and the old
  daemon must not be built.
- Backups from the switch: `bblayers.conf.bak-20270102`,
  `local.conf.bak-20270102`.

### 3.5 SDT + machine configuration regeneration

`build-hardware.yml` runs `scripts/gen_sdt.tcl` through `sdtgen` with
`-user_dts linux/image/meta-audio/recipes-bsp/audio-dts/files/audio-board.dtsi`
(the driver equivalent to the skill's `gen_sdt.sh --custom-dts` /
`gen_sdt.tcl -user_dts`). The artifact already contains the board DTSI copy,
`#include "audio-board.dtsi"` in `system-top.dts`, and the GEM0
`ethernet-phy@3` / `phy-handle` nodes; the workflow fails if any is missing.
No manual edit of the SDT is needed.

`build-image.yml` keeps the machine configuration in sync automatically: after
sourcing `AUDIO_EDF_SOURCES` it reads the `SDT_URI` directory from
`$AUDIO_PROJECT/conf/machine/$AUDIO_BOARD_MACHINE.conf`, rsyncs the resolved SDT
(`build/sdt`) there, reruns `gen-machine-conf --force parse-sdt` with
`CONFIG_SUBSYSTEM_BOOTMODE_5=y` and the Zynq Linux domain file, then checks both
generated DTS files for `ethernet-phy@3` and `phy-handle` before BitBake.
The domain file is taken from `AUDIO_DOMAIN_FILE` when set, otherwise from
`<layer>/conf/domainyaml/zynq-linux-only-base.yaml` in the active
`meta-xilinx-standalone-sdt` layer (`bitbake-layers show-layers`).

Manual equivalent (same commands the workflows run; `$AUDIO_EDF_SOURCES`,
`$AUDIO_PROJECT`, `$AUDIO_BOARD_MACHINE` from the repository variables):

```bash
# audio-sdt artifact extracted to build/sdt (contains system-top.dts, audio-board.dtsi, audio_routed.bit, ...)
source "$AUDIO_EDF_SOURCES"
cd "$AUDIO_PROJECT"
machine_conf="$AUDIO_PROJECT/conf/machine/$AUDIO_BOARD_MACHINE.conf"
sdt_dir="$(sed -n 's/^SDT_URI = "file:\/\/\(.*\)"/\1/p' "$machine_conf" | head -n 1)"
rsync -a --delete "$OLDPWD/build/sdt/" "$sdt_dir/"
domain_file="${AUDIO_DOMAIN_FILE:-$(find "$(dirname "$AUDIO_PROJECT")" -path '*/meta-xilinx-standalone-sdt/conf/domainyaml/zynq-linux-only-base.yaml' -print -quit)}"
gen-machine-conf --hw-description "$sdt_dir" \
  --machine-name "$AUDIO_BOARD_MACHINE" \
  --add-config CONFIG_SUBSYSTEM_BOOTMODE_5=y --force parse-sdt \
  --domain-file "$domain_file"
```

- Outputs: `conf/machine/<machine>.conf`, `conf/machine/include/<machine>/`,
  `conf/dts/<machine>/{cortexa9-linux.dts,<machine>-cortexa9-fsbl.dts}`; both
  DTS files must contain the `ethernet-phy@3` node and `phy-handle`.
- The machine name is kept unchanged so the existing sstate cache stays valid
  (incremental rebuild instead of a full kernel/rootfs rebuild).
- `SDT_URI` in the generated machine `.conf` points at the SDT directory staged
  above. Back up `conf/machine/`, `conf/dts/` and the previous SDT directory
  before regenerating if a rollback point is needed.

Manual equivalent of the workflow's BitBake step:

```bash
cd "$AUDIO_PROJECT"
MACHINE="$AUDIO_BOARD_MACHINE" bitbake edf-linux-disk-image
MACHINE="$AUDIO_BOARD_MACHINE" bitbake packagegroup-boot-artifacts
```

Newest outputs live under `$(bitbake-getvar --value DEPLOY_DIR_IMAGE)`, e.g.
`edf-linux-disk-image-<machine>.wic.xz` and `boot.bin`; the workflow copies the
newest `*.wic.xz` and `boot.bin` (renamed `BOOT.BIN`) into its
`audio-edf-<run_number>` artifact with `SHA256SUMS`.

## 4. GitHub repository configuration

Settings → Secrets and variables → Actions → **Variables** (values for the two
existing runners; secrets are not used by these workflows):

| Variable | Value |
|---|---|
| `AUDIO_HARDWARE_RUNNER_LABELS` | `["self-hosted","Windows","X64","zcap-vivado"]` |
| `AUDIO_IMAGE_RUNNER_LABELS` | `["self-hosted","Linux","X64","zcap-edf"]` |
| `AUDIO_EDF_SOURCES` | `/home/miku/Projects/ax7z020-edf-2026.2/audio-init.sh` |
| `AUDIO_PROJECT` | `/home/miku/Projects/ax7z020-edf-2026.2/sources/build` |
| `AUDIO_BOARD_MACHINE` | `zynq-ax7z020-zcap` |
| `AUDIO_VIVADO_BIN` | unset — `vivado` is on `PATH` |
| `AUDIO_SDTGEN_BIN` | unset — `sdtgen` is on `PATH` |
| `AUDIO_SDT_DIR` | unset — SDT comes from `hardware_run_id` |
| `AUDIO_DOMAIN_FILE` | unset — workflow finds `zynq-linux-only-base.yaml` in the active `meta-xilinx-standalone-sdt` layer |

## 5. End-to-end image pipeline (manual dispatch order)

```bash
# 1. Hardware: XSim gate -> Vivado -> XSA + SDT artifacts
gh workflow run build-hardware.yml --ref main
gh run list --workflow=build-hardware.yml --limit 1          # note the run ID

# 2. SDT -> machine config: build-image.yml refreshes it from the downloaded SDT (section 3.5)

# 3. Image: audio-noded + BitBake -> .wic.xz + BOOT.BIN + SHA256SUMS
gh workflow run build-image.yml --ref main -f hardware_run_id=<hardware run ID>

# 4. Download artifacts
gh run download <hardware run ID> -n audio-sdt -D build/sdt
gh run download <hardware run ID> -n audio-hardware-<run_number> -D build/hardware
gh run download <image run ID>   -n audio-edf-<run_number> -D build/image
```

`release_tag` on either workflow (or the `v*` tag for `release-client.yml`)
additionally publishes the artifacts to a GitHub Release. Client artifacts
(`audio-link-windows`) come from hosted `ci.yml` on every push.
