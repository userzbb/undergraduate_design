# meta-audio — Yocto layer for Zynq Audio Studio

Fresh EDF 2026.2 layer for the `audio-link` project. No old `zcap` recipes,
drivers, or image files are included.

## Contents

- `conf/layer.conf` — collection `audio`, priority 10,
  `LAYERSERIES_COMPAT_audio = "wrynose"` (EDF 2026.2 core series).
- `recipes-apps/audio-noded/audio-noded_1.0.bb` — installs the prebuilt static
  `audio-noded` binary, systemd unit (enabled), `/etc/audio-noded/config.json`,
  `/etc/systemd/network/10-eth0-static.network` (192.168.7.2/24), and
  `/home/amd-edf/.ssh/authorized_keys` (public key only).
- `recipes-bsp/audio-dts/files/audio-board.dtsi` — GEM0 PHY address 3
  fragment and integration notes in `recipes-bsp/audio-dts/README.md`.

Architecture B: speech recognition runs as a PC local ASR service (Chinese /
English); the board daemon only calls `${asr_url}/v1/transcribe` over HTTP
(service is not installed in this image). The PL is the minimal `audio_ctrl`
AXI4-Lite block (ID/VERSION/LEDS for the 4 board LEDs at `0x40000000`).
No model or firmware blobs are staged into this layer.

## Assumptions (verify on the EDF runner)

- EDF 2026.2 reports `LAYERSERIES_CORENAMES = "wrynose"`; if the release
  changes it, set the exact value in `conf/layer.conf`.
- Text assets (`file://` entries in `SRC_URI`) are installed from
  `${UNPACKDIR}`; EDF 2026.2 rejects `S = "${WORKDIR}"`.
- The image provides the `amd-edf` user with uid/gid 1000 and runs
  `systemd-networkd` (needed for `10-eth0-static.network`). Override
  `AUDIO_SSH_USER`, `AUDIO_SSH_UID`, `AUDIO_SSH_GID` in `local.conf` if the
  EDF image differs.
- The layer is added to the EDF project's `bblayers.conf`, and the machine
  config was generated from the hardware workflow's SDT via `gen-machine-conf`.
- `audio-noded` is built outside BitBake by `scripts/build-board.sh`; the
  recipe never compiles Go and fails clearly if the binary is missing.
- The image runner (`zior`) needs `gh` on `PATH` for `hardware_run_id`
  artifact downloads (`apt-get install gh`). `build-image.yml` sources
  `AUDIO_EDF_SOURCES` (`audio-init.sh`) which rsyncs `linux/` into the stable
  layer path before BitBake; see `docs/build-env.md`.
- The PC local ASR service (`asr/`) is started separately on the PC at
  `http://192.168.7.1:8765` (TCP 8765); see `docs/board-setup.md`.

## Build sequence

```bash
# from repository root
scripts/build-board.sh
# on the EDF runner, from the prepared project:
bitbake edf-linux-disk-image
MACHINE=<machine> bitbake packagegroup-boot-artifacts
```

`bitbake-layers show-layers` should list `audio` before building. Only static
syntax/recipe review was possible outside the EDF environment; no bitbake run
is claimed by this repository's hosted CI.
