# CI and Release

The repository has three GitHub Actions workflows. Hosted CI never runs Vivado
or BitBake; hardware and image builds run on self-hosted runners and are
started manually. No workflow contains absolute machine paths; runner labels
and tool paths come from repository variables or `PATH`.

## 1. Workflow matrix

| Workflow | Trigger | Runner | Tooling | Artifacts | When to run |
|---|---|---|---|---|---|
| `.github/workflows/ci.yml` | `push`, `pull_request` | `ubuntu-latest` + `windows-latest` (GitHub-hosted) | Go, Node/npm, Wails CLI | `audio-link-windows` (`build/bin/audio-link.exe`) | Every push/PR; always safe |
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
handoff (XSA/bitstream/SDT) changes. The PL is the simple `audio_ctrl` AXI4-Lite
LED/version block; there is no model or bitstream ROM step. The local
ASR service (Chinese/English) runs on the PC at `192.168.7.1:8765`; it is not
installed in the board image and is not built by these workflows.

### `ci.yml` details

- Linux job: `go vet ./...`, `go test ./...`, and `npm ci && npm run build` in
  `frontend/` when `frontend/package.json` exists.
- Windows job: installs the Wails CLI (`go install
  github.com/wailsapp/wails/v2/cmd/wails@latest`), runs `npm ci` in
  `frontend/`, runs `wails build -platform windows/amd64`, and uploads
  `build/bin/audio-link.exe` as artifact `audio-link-windows`.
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
   `sdtgen -xsa build/vivado/audio_routed.xsa -dir build/sdt`.
4. PowerShell 7 (`pwsh.exe`) on `PATH`; the workflow runs
   `pwsh -NoProfile -File scripts/sim-pl.ps1` as the XSim `audio_ctrl`
   LED/register gate.
5. Git, `gh`, and network access to GitHub (for actions, artifact upload, and
   optional releases). Go and Python are installed by `setup-go`/`setup-python`.

The hardware job requires the RTL/PC scripts owned by the other workers:
`scripts/sim-pl.ps1` and `hardware/bd/rebuild.tcl` (rebuilds the `audio_ctrl`
PL design, exports XSA and timing/utilization reports; `sdtgen` then produces
the SDT).

### Image runner (Ubuntu x64)

Suggested labels: `self-hosted`, `linux`, `x64`, `edf` (override with
`AUDIO_IMAGE_RUNNER_LABELS`).

Install and prepare:

1. GitHub self-hosted runner service with matching labels.
2. Git, `gh`, Go (the workflow also uses `actions/setup-go`), and network
   access to GitHub.
3. AMD EDF 2026.2 installed; provide the environment initialisation script
   through `AUDIO_EDF_SOURCES` (a script path that can be `source`d, or a
   directory containing `settings.sh` or `environment-setup`).
4. A prepared EDF BitBake project at `AUDIO_PROJECT`:
   - `bblayers.conf` includes this repository's
     `linux/image/meta-audio` layer (add with
     `bitbake-layers add-layer <repo>/linux/image/meta-audio`).
   - The machine configuration was generated from the hardware SDT
     (`sdtgen` then `gen-machine-conf parse-sdt`), including the
     `audio-board.dtsi` PHY-3 settings as described in
     `linux/image/meta-audio/recipes-bsp/audio-dts/README.md`.
   - `MACHINE` can be overridden from the environment
     (`AUDIO_BOARD_MACHINE`).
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
- Source `AUDIO_EDF_SOURCES`, `cd "$AUDIO_PROJECT"`, then
  `bitbake edf-linux-disk-image` and
  `MACHINE="$AUDIO_BOARD_MACHINE" bitbake packagegroup-boot-artifacts`.
- Collect the newest `*.wic.xz` and `boot.bin` from under `AUDIO_PROJECT`;
  rename the boot binary to uppercase `BOOT.BIN`; generate `SHA256SUMS`.
- Upload artifact `audio-edf-<run_number>`.

## 5. Downloading artifacts with `gh`

```bash
# List runs and copy a run ID
gh run list --workflow build-hardware.yml --limit 5
gh run list --workflow build-image.yml --limit 5

# Hardware XSA + reports (artifact name uses the hardware run's run_number)
gh run download <hardware-run-id> -n audio-hardware-<run_number> -D out/hardware

# SDT consumed by the image build
gh run download <hardware-run-id> -n audio-sdt -D out/sdt

# Board image bundle (.wic.xz, BOOT.BIN, SHA256SUMS)
gh run download <image-run-id> -n audio-edf-<run_number> -D out/image

# Windows client built by hosted CI
gh run download <ci-run-id> -n audio-link-windows -D out/windows
```

Verify image hashes before flashing:

```bash
cd out/image
sha256sum -c SHA256SUMS
```

Then follow `docs/board-setup.md` for SD card flashing and first boot.

## 6. Release notes

- **build-hardware** with `release_tag`: creates/updates the release and
  uploads `audio_routed.xsa`, `audio.xsa`, `audio_timing.rpt`,
  `audio_utilization.rpt`, and `audio-sdt.zip` (zipped SDT directory) using
  `--clobber`.
- **build-image** with `release_tag`: creates/updates the release and uploads
  the `.wic.xz`, `BOOT.BIN`, and `SHA256SUMS` from `build/image/` using
  `--clobber`.
- Hosted CI uploads `audio-link.exe` as a workflow artifact only; attach it to
  a release explicitly if needed:
  `gh release upload <tag> out/windows/audio-link.exe --clobber`.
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
