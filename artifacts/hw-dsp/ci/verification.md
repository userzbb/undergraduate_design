# G5 CI verification (2027-01-03)

Branch: `userzbb/hw-dsp-image`, commit `2196768` (pushed to origin).
Windows runner `zcap-vivado-win11` was started manually (no Windows service
installed): `GIT_CONFIG_GLOBAL=C:\actions-runner-zcap\.gitconfig-empty`,
`C:\actions-runner-zcap\bin\Runner.Listener.exe run`. Ubuntu runner
`zcap-edf-vm` was already running.

## build-hardware.yml — run 53340377478 (#9), success (48m21s)

- URL: https://github.com/userzbb/undergraduate_design/actions/runs/53340377478
- All steps green, including `Generate SDT from XSA with board DTSI` and
  `Verify hardware outputs` (workflow now calls `sdtgen scripts/gen_sdt.tcl
  -xsa_path ... -outdir build/sdt -user_dts linux/image/meta-audio/recipes-bsp/audio-dts/files/audio-board.dtsi`).
- Downloaded artifact `audio-sdt`:
  - `system-top.dts` line 79: `#include "audio-board.dtsi"`
  - `audio-board.dtsi`: `phy-handle = <&gem0_phy3>;` / `gem0_phy3: ethernet-phy@3 { reg = <3>; }`
  - `system-top.dts` sha256 `d6b54fa4b58b3152de92ffb5d86d9e1a75520c0b07616741b1c3f8ab357a7ea5`
    (identical to the manual SDT)
  - `audio_routed.bit` sha256 `53e321e9687b751305c830bbcd35505908e97b89172c1aa2036819c9e15059af`
    (CI Vivado rebuild of the same design; manual XSA bit was `1bfe033c...`)

## build-image.yml — run 53340559957 (#9), success (6m29s)

- URL: https://github.com/userzbb/undergraduate_design/actions/runs/53340559957
- Dispatched without `hardware_run_id` while `AUDIO_SDT_DIR` temporarily pointed
  at the VM's fresh `sdt-audio` (variable deleted after the test).
- Log confirms `gen-machine-conf` ran (`[INFO] Generating machine conf file`),
  then `edf-linux-disk-image` and `packagegroup-boot-artifacts` succeeded.
- Artifact `audio-edf-9`: wic `f97672f6...` (79167580 bytes), `BOOT.BIN`
  `363266f8...` (5258584 bytes); `sha256sum -c SHA256SUMS` OK and equal to the
  manual stage 5 artifact.

## build-image.yml — run 53346248400 (#10), success (9m27s)

- URL: https://github.com/userzbb/undergraduate_design/actions/runs/53346248400
- Dispatched with `hardware_run_id=53340377478` (full production path: downloads
  `audio-sdt`, rsyncs to `SDT_URI`, regenerates machine config, checks PHY@3,
  rebuilds boot artifacts/image).
- Artifact `audio-edf-10`:
  - `edf-linux-disk-image-zynq-ax7z020-zcap.rootfs-20270102192756.wic.xz`
    — 79157732 bytes, sha256 `9ae8460de575079ba0ef45516d01baa16962471eed3699a187ae0119f8e4dad4`
  - `BOOT.BIN` — 5258584 bytes, sha256 `363266f88e81755038520ce6e263faf144cab00f32979e216fb76b05b5371d76`
  - `sha256sum -c SHA256SUMS` OK; downloaded copy is in `build/image/`.

Repository variables were restored to the documented state
(`AUDIO_SDT_DIR` unset) after verification.
