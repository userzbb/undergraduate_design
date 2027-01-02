# CI and Release

The repository has four GitHub Actions workflows (`ci.yml`,
`release-client.yml`, `build-hardware.yml`, `build-image.yml`). Hosted CI never
runs Vivado or BitBake; hardware and image builds run on self-hosted runners
and are started manually. No workflow contains absolute machine paths; runner
labels and tool paths come from repository variables or `PATH`.

The concrete setup of the two build hosts (tool paths and versions, runner
start commands, the prepared EDF project, exact repository variable values)
is recorded in `docs/build-env.md`.

## 1. Workflow matrix

| Workflow | Trigger | Runner | Tooling | Artifacts | When to run |
|---|---|---|---|---|---|
| `.github/workflows/ci.yml` | `push`, `pull_request` (skipped when only paths under `docs/`, `specs/`, `README.md`, `Makefile`, `hardware/`, `linux/`, `scripts/` change), `workflow_dispatch` | `ubuntu-latest` + `windows-latest` (GitHub-hosted) | Go, Node/npm, Wails CLI, NSIS | `audio-link-windows` (`audio-link.exe`, `audio-link-amd64-installer.exe`) | Code changes under `cmd/`, `internal/`, `asr/`, `frontend/`, `go.mod`; docs/PL/layer/script-only pushes stay quiet |
| `.github/workflows/release-client.yml` | tag `v*` or `workflow_dispatch` | `windows-latest` (GitHub-hosted) | Go, Node/npm, Wails CLI, NSIS | GitHub Release assets (`audio-link-windows-amd64.exe`, `audio-link-windows-amd64-installer.exe`, `SHA256SUMS.txt`) | Publish a Windows client release |
| `.github/workflows/build-hardware.yml` | `workflow_dispatch` | Self-hosted Windows x64 | Vivado 2026.2, XSim, `sdtgen`, PowerShell 7, Go, Python | `audio-hardware-<run_number>` (`audio_routed.xsa`, `audio.xsa`, `audio_timing.rpt`, `audio_utilization.rpt`), `audio-sdt` (SDT directory) | Only RTL (`audio_ctrl`) / BD / XDC / 4-LED / DTS / PHY / bitstream changes |
| `.github/workflows/build-image.yml` | `workflow_dispatch` | Self-hosted Ubuntu x64 | Go, AMD EDF 2026.2 (BitBake), `gh` | `audio-edf-<run_number>` (`.wic.xz`, `BOOT.BIN`, `SHA256SUMS`) | Software, `audio-noded` ASR client/config, layer, systemd, network, or DTS/machine changes |

### Vivado vs BitBake decision table

| Change | Hosted `ci.yml` | `build-hardware.yml` (Vivado) | `build-image.yml` (EDF BitBake) |
|---|---|---|---|
| Frontend, Go host, docs | Yes | No | Optional |
| `cmd/audio-noded`, `internal/**`, `linux/image/meta-audio/**`, systemd/network scripts | Yes | No (reuse existing SDT) | Yes |
| `hardware/rtl/**` (`audio_ctrl`), `hardware/bd/rebuild.tcl`, XDC, 4-LED pin map | Yes | Yes | Yes, with `hardware_run_id` from the hardware run |
| `audio-board.dtsi` / machine DTS / PHY changes | Yes | Yes if the XSA or SDT must change | Yes, after hardware run |
| PC local ASR service (`asr/**`) / PC subtitle UI | Yes (Go/frontend checks; ASR runs on the operator PC) | No | No |

Software-only changes need only EDF BitBake. Run Vivado only when the hardware
handoff (XSA/bitstream/SDT) changes. The existing hardware job covers the
`audio_ctrl` AXI4-Lite LED/version block; the hardware-accelerated DSP engine
`audio_dsp_top` is a Vitis HLS generated IP integrated by the HW DSP BD gate
(see `docs/hw-dsp.md`). There is no model or bitstream ROM step. The local
ASR service (Chinese/English) runs on the PC at `192.168.7.1:8765`; it is not
installed in the board image and is not built by these workflows.

### `ci.yml` details

- Linux job: `go vet ./...`, `go test ./...`, `npm ci && npm run build` in
  `frontend/`, and `uv run --project asr --frozen pytest -q` (mock ASR tests).
- Windows job: installs the Wails CLI (`go install
  github.com/wailsapp/wails/v2/cmd/wails@latest`), runs `npm ci` in
  `frontend/`, ensures NSIS (`makensis`) is available, runs
  `wails build -platform windows/amd64 -nsis`, and uploads
  `audio-link.exe` + `audio-link-amd64-installer.exe` as artifact
  `audio-link-windows` (or `audio-link-windows-release` in the release workflow).
- No Vivado, no BitBake, no hardcoded paths.

## 2. Required self-hosted runners

### Hardware runner (Windows x64)

Suggested labels: `self-hosted`, `windows`, `x64`, `vivado` (override with
`AUDIO_HARDWARE_RUNNER_LABELS`).

Install and verify:

1. GitHub self-hosted runner service with labels matching the variable/default.
2. Vivado 2026.2 on `PATH` (command `vivado`) or set `AUDIO_VIVADO_BIN` to the
   full path of `vivado.bat`/`vivado`. The workflow needs batch mode and XSim.
3. EDF/Vitis 2026.2 `sdtgen` on `PATH` (command `sdtgen`) or set
   `AUDIO_SDTGEN_BIN` to its full path. The workflow calls
   `sdtgen scripts/gen_sdt.tcl -xsa_path <xsa> -outdir build/sdt
   -user_dts linux/image/meta-audio/recipes-bsp/audio-dts/files/audio-board.dtsi`
   and verifies the SDT includes `audio-board.dtsi` with `ethernet-phy@3` and
   `phy-handle`.
4. PowerShell 7 (`pwsh.exe`) on `PATH`; the workflow runs
   `pwsh -NoProfile -File scripts/sim-pl.ps1` as the XSim `audio_ctrl`
   LED/register gate.
5. Git, `gh`, and network access to GitHub (for actions, artifact upload, and
   optional releases). Go and Python are installed by `setup-go`/`setup-python`.
6. Checkout must be able to reach `https://github.com`. `actions/checkout`
   copies the runner user's global `~/.gitconfig`; if that file contains
   `url.git@github.com:.insteadOf = https://github.com/` the HTTPS remote is
   rewritten to SSH and checkout fails with `Host key verification failed`.
   Start the runner with `GIT_CONFIG_GLOBAL` pointing at an empty file (or
   remove the `insteadOf` entry) — see `docs/build-env.md`.

The hardware job order: `scripts/sim-pl.ps1` (audio_ctrl XSim gate) →
`hardware/rtl/hw_dsp/build_hls.ps1 -Flow all` (HLS csim + csynth + IP export
under `build/hls/audio_dsp_core/hls/impl/ip`) → `scripts/sim-hw-dsp-wrap.ps1`
(audio_dsp wrapper XSim protocol gate) → `hardware/bd/rebuild.tcl --bitstream`
(integrates `audio_dsp_top` + exported HLS core, AXI DMA, exports XSA and
timing/utilization reports) → `sdtgen scripts/gen_sdt.tcl -user_dts
audio-board.dtsi` (SDT with GEM0 PHY@3 nodes). The HLS step needs Vitis 2026.2
HLS: set repository variable `AUDIO_VITIS` to the Vitis install dir (or put
`v++.bat` on `PATH`); the script falls back to `F:\AMDDesignTools\2026.2\Vitis`
when `AUDIO_VITIS` is unset.

### Image runner (Ubuntu x64)

Suggested labels: `self-hosted`, `linux`, `x64`, `edf` (override with
`AUDIO_IMAGE_RUNNER_LABELS`).

Install and prepare:

1. GitHub self-hosted runner service with matching labels.
2. Git, `gh` (used by the SDT download and release-upload steps; must be on
   `PATH`), and network access to GitHub. Go is installed by
   `actions/setup-go@v5` inside the job.
3. AMD EDF 2026.2 installed; provide the environment initialisation script
   through `AUDIO_EDF_SOURCES` (a script path that can be `source`d, or a
   directory containing `settings.sh` or `environment-setup`).
4. A prepared EDF BitBake project at `AUDIO_PROJECT`:
   - `bblayers.conf` includes this repository's
     `linux/image/meta-audio` layer (add with
     `bitbake-layers add-layer <repo>/linux/image/meta-audio`).
   - A bootstrap machine configuration exists for `AUDIO_BOARD_MACHINE`
     (`conf/machine/<machine>.conf`); it is generated once from an SDT with
     `gen-machine-conf parse-sdt`. The hardware SDT already includes
     `audio-board.dtsi` (GEM0 PHY@3); `build-image.yml` refreshes the machine
     configuration before every build by copying the resolved SDT into the
     `SDT_URI` directory recorded in `conf/machine/<machine>.conf` and rerunning
     `gen-machine-conf --force parse-sdt` with
     `CONFIG_SUBSYSTEM_BOOTMODE_5=y` and the Zynq Linux domain file (found in
     the active `meta-xilinx-standalone-sdt` layer, or set `AUDIO_DOMAIN_FILE`).
     The workflow then checks both generated DTS files contain
     `ethernet-phy@3` and `phy-handle`.
   - `MACHINE` can be overridden from the environment
     (`AUDIO_BOARD_MACHINE`).
   - `linux/image/meta-audio/conf/layer.conf` must list the core series of the
     EDF release in `LAYERSERIES_COMPAT_audio` (EDF 2026.2: `wrynose`).
   - `build-image.yml` runs `scripts/build-board.sh` in the runner checkout and
     then `bitbake` in `$AUDIO_PROJECT`; it does not copy `linux/` into the
     project. `bblayers.conf` must therefore reference a layer path that
     receives the checkout's `linux/` tree and the staged `audio-noded` binary
     (an init wrapper in `AUDIO_EDF_SOURCES` can rsync it, see
     `docs/build-env.md`).
5. `parallel`/BitBake build cache prepared on the runner as needed. The
   workflow does not hardcode any directory; it `cd`s into `AUDIO_PROJECT`
   after sourcing the EDF environment.

## 3. Repository variables

Configure under **Settings → Secrets and variables → Actions → Variables**.

| Variable | Required | Used by | Meaning |
|---|---|---|---|
| `AUDIO_HARDWARE_RUNNER_LABELS` | No | build-hardware | JSON array of runner labels, e.g. `["self-hosted","windows","x64","vivado"]`; defaults to `["self-hosted","windows","x64","vivado"]` |
| `AUDIO_VIVADO_BIN` | No | build-hardware | Vivado executable path/command; default `vivado` from `PATH` |
| `AUDIO_SDTGEN_BIN` | No | build-hardware | SDTGen executable path/command; default `sdtgen` from `PATH` |
| `AUDIO_IMAGE_RUNNER_LABELS` | No | build-image | JSON array of runner labels; defaults to `["self-hosted","linux","x64","edf"]` |
| `AUDIO_EDF_SOURCES` | **Yes** | build-image | Path to EDF 2026.2 init script, or a directory containing `settings.sh` or `environment-setup`; workflow fails clearly when empty/missing |
| `AUDIO_PROJECT` | **Yes** | build-image | Path to the prepared EDF BitBake project directory; workflow fails clearly when empty/missing |
| `AUDIO_BOARD_MACHINE` | **Yes** | build-image | Yocto `MACHINE` value generated for the AX7Z020 board |
| `AUDIO_SDT_DIR` | No | build-image | Existing SDT directory used when `hardware_run_id` is empty and `build/sdt` has no files |
| `AUDIO_DOMAIN_FILE` | No | build-image | Override for the Zynq Linux domain YAML used by `gen-machine-conf`; when unset the workflow finds `conf/domainyaml/zynq-linux-only-base.yaml` under the active `meta-xilinx-standalone-sdt` layer |

`github.token` is used with job permissions `contents: write` (optional
release upload) and `actions: read` (downloading `audio-sdt` from a hardware
run).

## 4. Trigger order and inputs

1. Push/PR: `ci.yml` runs automatically on hosted runners.
2. Hardware change: manually run **build-hardware**; optional input
   `release_tag` publishes assets. Note the run number and run ID.
3. Image build: manually run **build-image** with:
   - `ref`: Git ref to build (empty = triggering branch/ref).
   - `hardware_run_id`: run ID of the hardware workflow whose `audio-sdt`
     artifact should be downloaded. Leave empty only when reusing an existing
     SDT in `build/sdt` or `AUDIO_SDT_DIR`.
   - `release_tag`: optional release tag; the workflow creates the release if
     missing and uploads assets with `gh release upload --clobber`.

The workflow steps are:

- `scripts/build-board.sh` (cross-build `audio-noded` and stage the binary
  into the layer; no model files are staged).
- Resolve SDT (`gh run download <hardware_run_id> -n audio-sdt -D build/sdt` or
  reuse existing).
- Source `AUDIO_EDF_SOURCES`, `cd "$AUDIO_PROJECT"`, sync `build/sdt` into the
  `SDT_URI` path recorded in `conf/machine/$AUDIO_BOARD_MACHINE.conf`, and rerun
  `gen-machine-conf --force parse-sdt --domain-file <zynq-linux-only-base.yaml>`
  so the machine configuration and both DTS files match the downloaded SDT
  (they must contain `ethernet-phy@3` and `phy-handle`).
- Build `bitbake edf-linux-disk-image` and
  `MACHINE="$AUDIO_BOARD_MACHINE" bitbake packagegroup-boot-artifacts`.
- Collect the newest `*.wic.xz` and `boot.bin` from under `AUDIO_PROJECT`;
  rename the boot binary to uppercase `BOOT.BIN`; generate `SHA256SUMS`.
- Upload artifact `audio-edf-<run_number>`.

## 5. Downloading artifacts with `gh` (no hardcoded run IDs)

Always resolve the newest successful run from `gh run list`; never copy a run
ID or run number into scripts or docs. With `-n <artifact>`, files are extracted
directly into `-D <dir>`; without `-n`, each artifact gets its own subdirectory
named after the artifact.

### Makefile shortcuts (idempotent)

`make` downloads the newest successful run of each workflow on `main`, wipes
the destination directory first, and (for the image) verifies `SHA256SUMS`:

| Target | Source workflow | Destination |
|---|---|---|
| `make download` | all three below | `build/{client,hardware,image}` |
| `make download-client` | `ci.yml` (hosted) | `build/client/` (`audio-link.exe`, `audio-link-amd64-installer.exe`) |
| `make download-hardware` | `build-hardware.yml` | `build/hardware/audio-hardware-<run_number>/`, `build/hardware/audio-sdt/` |
| `make download-image` | `build-image.yml` | `build/image/` (`*.wic.xz`, `BOOT.BIN`, `SHA256SUMS`) |
| `make clean` | — | removes `build/`, `dist/`, Wails output, staged `audio-noded` |
| `make clean-<part>` | — | removes one part only: `clean-client`, `clean-hardware`, `clean-image`, `clean-sim`, `clean-pl`, `clean-dist`, `clean-wails`, `clean-board` |

Re-running a target deletes the previous download first, so old artifacts never
mix with new ones. Needs `gh` (and GNU `make`) on the host; override
`GH=`, `BUILD_DIR=`, `BRANCH=` if needed.

PowerShell (Windows):

```powershell
# Windows client exe + NSIS installer (hosted ci.yml)
$run = (gh run list --workflow ci.yml --branch main --status success --limit 1 --json databaseId | ConvertFrom-Json).databaseId
gh run download $run -n audio-link-windows -D build/client

# Hardware XSA + reports + SDT (self-hosted build-hardware.yml, newest success)
$hw = (gh run list --workflow build-hardware.yml --status success --limit 1 --json databaseId | ConvertFrom-Json).databaseId
gh run download $hw -D build/hardware

# Board image .wic.xz + BOOT.BIN + SHA256SUMS (self-hosted build-image.yml)
$img = (gh run list --workflow build-image.yml --status success --limit 1 --json databaseId | ConvertFrom-Json).databaseId
gh run download $img -D build/image

# Any published release (client exe/installer or board image/hardware)
$tag = (gh release list --limit 1 --json tagName | ConvertFrom-Json).tagName
gh release download $tag -D build/release
```

bash / Linux:

```bash
run=$(gh run list --workflow ci.yml --branch main --status success --limit 1 --json databaseId --jq '.[0].databaseId')
gh run download "$run" -n audio-link-windows -D build/client

hw=$(gh run list --workflow build-hardware.yml --status success --limit 1 --json databaseId --jq '.[0].databaseId')
gh run download "$hw" -D build/hardware

img=$(gh run list --workflow build-image.yml --status success --limit 1 --json databaseId --jq '.[0].databaseId')
gh run download "$img" -D build/image

tag=$(gh release list --limit 1 --json tagName --jq '.[0].tagName')
gh release download "$tag" -D build/release
```

- `ci.yml` downloads `build/client/` containing `audio-link.exe` and
  `audio-link-amd64-installer.exe` (because `-n audio-link-windows` extracts
  directly).
- `build-hardware.yml` downloads `build/hardware/audio-hardware-<run_number>/`
  and `build/hardware/audio-sdt/`.
- `make download-image` extracts the single `audio-edf-<run_number>` artifact
  directly into `build/image/` (`.wic.xz`, `BOOT.BIN`, `SHA256SUMS`); the raw
  bash `gh run download "$img" -D build/image` without `--name` nests it under
  `build/image/audio-edf-<run_number>/` instead.
- Workflow artifacts expire under GitHub's retention policy; published
  Releases are permanent and are the recommended source for flashing.

Verify image hashes before flashing:

```bash
cd out/image
sha256sum -c SHA256SUMS
```

Then follow `docs/board-setup.md` for SD card flashing and first boot.

## 6. Release notes

End-to-end release guide: `docs/release.md`.

Make shortcuts (set `TAG=vX.Y.Z`; `release` runs all three in order — client,
then hardware with `release_tag`, then image with the new hardware run id —
waiting for each and aborting on failure, so one GitHub Release ends up with
every asset):

```bash
make release TAG=v0.1.0           # full: client -> hardware -> image, all in one release
make release-client TAG=v0.1.0    # workflow_dispatch release-client.yml -f tag=$TAG
make release-hardware TAG=v0.1.0  # workflow_dispatch build-hardware.yml -f release_tag=$TAG
make release-image TAG=v0.1.0     # workflow_dispatch build-image.yml -f release_tag=$TAG -f hardware_run_id=... (HARDWARE_RUN overrides)
make release TAG=v0.1.0 HARDWARE_RUN=<id>  # reuse an existing hardware run, skip build-hardware
```

`git push origin v0.1.0` triggers only `release-client.yml`; hardware/image
releases are workflow_dispatch with `release_tag`.

- **build-hardware** with `release_tag`: creates/updates the release and
  uploads `audio_routed.xsa`, `audio.xsa`, `audio_timing.rpt`,
  `audio_utilization.rpt`, and `audio-sdt.zip` (zipped SDT directory) using
  `--clobber`.
- **build-image** with `release_tag`: creates/updates the release and uploads
  the `.wic.xz`, `BOOT.BIN`, and `SHA256SUMS` from `build/image/` using
  `--clobber`.
- Hosted `ci.yml` uploads `audio-link.exe` + `audio-link-amd64-installer.exe`
  as a workflow artifact. `release-client.yml` (tag `v*` or manual
  `workflow_dispatch` with `tag`) publishes both plus `SHA256SUMS.txt` to the
  GitHub Release; it creates the release when it does not exist and uploads
  with `--clobber`.
- Release notes should list the artifact hashes from `SHA256SUMS`, the commit
  SHA, and the known limitations (ASR runs on the PC local service and needs
  TCP 8765 from the board; vocal extraction is stereo center masking; denoise
  is stationary spectral subtraction; audio is UDP-only; PL is the `audio_ctrl`
  LED/version block).

## 7. Validation limits

This repository's hosted CI does not run Vivado, XSim, `sdtgen`, or BitBake.
Do not claim a hardware or image workflow passed until it has actually run on
the self-hosted runners. The files here are statically checked for YAML,
PowerShell, and bash syntax only.
