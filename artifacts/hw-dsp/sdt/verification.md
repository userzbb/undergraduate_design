# G5 stage 2 — XSA → SDT verification (2027-01-03)

## Input XSA

- Path (host, gitignored): `E:/Users/zizim/orca/workspaces/audio-link/hw-dsp-hls-bd/build/vivado/audio_routed.xsa`
- Size: 915413 bytes (894.0K)
- sha256: `570db51e589d1665de4d7bd9a73cc3c104c7bf1e4fa742cc9ffb56533d9648f9`
- Contains `audio_routed.bit` (4045692 bytes); sha256 of extracted bit:
  `1bfe033c6f2698cdf8aad02d00e003ff02b77cb6d7a410a9988d0e2a27e2932d`
- Reports present in same directory: `audio_timing.rpt`, `audio_utilization.rpt`,
  `audio_methodology.rpt`.

## Generation

- Skill: `esw-xsa-to-sdt` (as required by `zynq-edf-board-flow` stage 2).
- `gen_sdt.sh --custom-dts ...` was tried first on Windows Git Bash; the wrapper
  mangles the `F:\...\bin\sdtgen.bat` path and fails before generation. Fell back
  to the skill's supported native path: `sdtgen <gen_sdt.tcl> -xsa_path ... -outdir build/sdt
  -user_dts linux/image/meta-audio/recipes-bsp/audio-dts/files/audio-board.dtsi`.
- The repo-owned driver `scripts/gen_sdt.tcl` (used by `.github/workflows/build-hardware.yml`)
  was tested with the same XSA and DTSI on `sdtgen` 2026.2 and produced an identical SDT layout.

## Output (local `build/sdt/`, gitignored)

| File | Bytes | sha256 |
|---|---:|---|
| `system-top.dts` | 2782 | `d6b54fa4b58b3152de92ffb5d86d9e1a75520c0b07616741b1c3f8ab357a7ea5` |
| `pcw.dtsi` | 43933 | `cb0164f0402e3d708e074e1db6bffac861e4501a4b02b1f5a8af8b374432d461` |
| `pl.dtsi` | 2875 | `dbdfb8ee2cc985ceb462eda245be810e6743c50796775d404562a43d4bd45abd` |
| `audio-board.dtsi` | 557 | `df314609485d7005380595389c8b21ac21473fff78ba59bbb837f0ac5163f28d` |
| `audio_routed.bit` | 4045692 | `1bfe033c6f2698cdf8aad02d00e003ff02b77cb6d7a410a9988d0e2a27e2932d` |

The generated `audio_routed.bit` matches the bitstream entry inside the XSA.

## Board DTSI integration checks

- `grep -n audio-board.dtsi build/sdt/system-top.dts` → line 79:
  `#include "audio-board.dtsi"`
- `grep -n -E 'ethernet-phy@3|phy-handle' build/sdt/audio-board.dtsi`:
  - line 11: `phy-handle = <&gem0_phy3>;`
  - line 17: `gem0_phy3: ethernet-phy@3 {`
- Preprocessed + compiled with `cpp`/`dtc` (Vivado 2026.2 dtc):
  `dtc -I dtb -O dts` shows `/axi/ethernet@e000b000/mdio/ethernet-phy@3 { reg = <0x03>; }`
  and `phy-handle = <&gem0_phy3>` in the merged tree (only standard
  unit-address/duplicate-unit warnings from the Xilinx base DTS).
