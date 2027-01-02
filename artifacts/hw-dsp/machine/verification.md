# G5 stage 3/4 — machine config + meta-audio layer verification (2027-01-03)

Runner host: Ubuntu EDF 2026.2 VM (`zcap-edf-vm`), EDF project
`/home/miku/Projects/ax7z020-edf-2026.2`. All commands ran in a clean
`edf-init-build-env build` shell.

## Backups (before changes)

`/home/miku/Projects/ax7z020-edf-2026.2/backups/g5-20270103/`:
`conf/machine/`, `conf/dts/` (copied to `machine/`, `dts/`), `sdt-audio.old/`,
`bblayers.conf`, `local.conf`.

## Stage 2 → stage 3 SDT handoff

- Fresh local `build/sdt` from `audio_routed.xsa` (bit sha256
  `1bfe033c6f2698cdf8aad02d00e003ff02b77cb6d7a410a9988d0e2a27e2932d`)
  was copied to the VM project `sdt-audio/`, replacing the older SDT
  (old `audio_routed.bit` sha256 was
  `dbacc32373c0e17efb19ec9d96922192d2c6077623d40ecf7a807906962c51b6`).
- `sdt-audio/system-top.dts` contains `#include "audio-board.dtsi"` (line 79)
  and `sdt-audio/audio-board.dtsi` has `phy-handle` + `ethernet-phy@3`.

## Stage 3: gen-machine-conf

Command (source env, then):

```bash
gen-machine-conf --hw-description /home/miku/Projects/ax7z020-edf-2026.2/sdt-audio \
  --machine-name zynq-ax7z020-zcap \
  --add-config CONFIG_SUBSYSTEM_BOOTMODE_5=y --force parse-sdt \
  --domain-file /home/miku/Projects/ax7z020-edf-2026.2/sources/sources/meta-xilinx/meta-xilinx-standalone-sdt/conf/domainyaml/zynq-linux-only-base.yaml
```

Result: exit 0 (`Force regeneration requested, ignoring cached hashes` ...
`Generating machine conf file`). Machine name kept `zynq-ax7z020-zcap` for sstate.

Generated files under `/home/miku/Projects/ax7z020-edf-2026.2/sources/build/conf/`:

| File | sha256 |
|---|---|
| `machine/zynq-ax7z020-zcap.conf` | `47bc56c73069ab2d2f69d4529f56cb8ecef0cce57a178636a7e999d866c51da6` |
| `dts/zynq-ax7z020-zcap/cortexa9-linux.dts` | `93ac3181272a22e70f79fdeceb839a1d638b12c71b6754ec3faadcdd32391358` |
| `dts/zynq-ax7z020-zcap/zynq-ax7z020-zcap-cortexa9-fsbl.dts` | `628a420d203d007582a68f730b5301c7b9d43a843ff3a3d5e3b460db3f4f7f3d` |
| `machine/include/zynq-ax7z020-zcap/zynq-ax7z020-zcap-cortexa9-fsbl-features.conf` | `b3bcba93978b87ec10f0b220dd2cdd61297a77567d25228a0f521a787bb70c30` |
| `machine/include/zynq-ax7z020-zcap/zynq-ax7z020-zcap-cortexa9-fsbl-libxil.conf` | `a64e2525b4b4124d81a31f4cc2eb4cf9e468034c7cfc37eaa002d3ee87500340` |

Checks:

- `SDT_URI = "file:///home/miku/Projects/ax7z020-edf-2026.2/sdt-audio"`
- `DEFAULT_HW_BOOT_MODE = "5"`
- Both generated DTS files: 2 occurrences of `ethernet-phy@3` (node + alias)
  and 1 occurrence of `phy-handle`.
- `MACHINE=zynq-ax7z020-zcap bitbake -p` → exit 0.

## Stage 4: meta-audio layer compile

- Layer synced from branch `userzbb/hw-dsp-image` (LF checkout, including the
  staged `audio-noded` ARM binary from `scripts/build-board.sh`) to
  `/home/miku/Projects/audio-link-src/linux/image/meta-audio`.
- Command: `MACHINE=zynq-ax7z020-zcap bitbake audio-noded audio-dma -c compile`
- Result: exit 0 — `Attempted 891 tasks ... all succeeded`; `audio-dma`
  produced `audio_dma.ko` (10356 bytes).

### Recipe fix found by the build

`recipes-kernel/audio-dma/files/Makefile` previously contained only
`obj-m := audio_dma.o`. With `inherit module`, `module.bbclass` invokes
`oe_runmake` in the recipe source directory and expects the external-module
Makefile to provide `all`/`modules_install`/`clean` wrappers that call the
kernel build with `-C $(KERNEL_SRC) M=$(SRC)`. Without them the build failed
with `make: *** No targets. Stop.` (and `do_configure` failed on `clean` when
source metadata changed). Fixed by adding the standard OE module wrapper
targets; no other recipe logic changed.
