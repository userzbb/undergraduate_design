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
- `recipes-kernel/audio-dma/audio-dma_0.1.bb` — out-of-tree module
  (`inherit module`, `KERNEL_MODULE_AUTOLOAD += "audio_dma"`) providing the
  64 KB coherent AXI DMA buffer char device `/dev/audio_dma` (16 × 4 KB slots,
  `mmap` + `ioctl` physical address/size) for the hardware DSP accelerator
  (`audio_dsp_top` @ `0x40010000`, AXI DMA @ `0x40020000`). The `audio-noded`
  recipe `RRECOMMENDS` it; absent hardware or a missing device node simply
  keeps the CPU DSP path.

Architecture B: speech recognition runs as a PC local ASR service (Chinese /
English); the board daemon only calls `${asr_url}/v1/transcribe` over HTTP
(service is not installed in this image). The PL contains the `audio_ctrl`
AXI4-Lite block (ID/VERSION/LEDS for the 4 board LEDs at `0x40000000`) and,
when the hardware merge is present, `audio_dsp_top` (`0x40010000`) + Xilinx
AXI DMA (`0x40020000`). The daemon uses the latter only when the client sets
CONFIG `FlagHWAccel` and the probe succeeds; otherwise (and on any runtime
fault) it falls back to the built-in CPU DSP. No model or firmware blobs are
staged into this layer.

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
- `audio-dma` is built inside BitBake by `module.bbclass` against the EDF
  kernel (`STAGING_KERNEL_DIR`). Its `.ko` was verified by a manual out-of-tree
  kbuild against the EDF 2026.2 kernel build tree (Linux 6.18.40-xilinx,
  ARMv7); a full BitBake build of the recipe is still unverified here.
- `/dev/audio_dma` node creation relies on devtmpfs/udev in the systemd image;
  `KERNEL_MODULE_AUTOLOAD` loads `audio_dma` at boot. If the node is missing,
  `audio-noded` logs `HW DSP unavailable` and runs CPU-only.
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
