# PL (`audio_ctrl` + HLS `audio_dsp` + AXI DMA) — Register Maps, LEDs, Build and Sim

The PL implements the board audio DSP accelerator alongside the original
minimal AXI4-Lite controller. Three AXI4-Lite slave windows hang off PS7
`M_AXI_GP0`:

| Base | Size | Block | Function |
|---|---|---|---|
| `0x4000_0000` | 64 KB | `audio_ctrl` (`audio_ctrl_top`, RTL) | board ID/version + 4 LEDs |
| `0x4001_0000` | 64 KB | `audio_dsp` (`audio_dsp_top` wrapper + Vitis HLS `audio_dsp_core`) | register/status/spectrum control of the DSP |
| `0x4002_0000` | 64 KB | `axi_dma` (Xilinx AXI DMA) | DMA control/status, MM2S/S2MM engines |

The DSP data plane is AXI4-Stream + AXI DMA (no AXI-Lite PCM window):

```
PS7 M_AXI_GP0 -- AXI Interconnect (1 SI / 3 MI) --+-- audio_ctrl/s_axi
                                                  +-- audio_dsp/s_axi
                                                  +-- axi_dma/S_AXI_LITE
AXI DMA M_AXIS_MM2S -> audio_dsp/s_axis
audio_dsp/m_axis    -> AXI DMA S_AXIS_S2MM
AXI DMA M_AXI_MM2S/S2MM -- SmartConnect (2 SI / 1 MI, 32->64-bit) -- PS7 S_AXI_HP0 -- DDR
```

All AXI/AXIS/DMA ports run on PS7 `FCLK_CLK0` = 100 MHz and use the shared
`proc_sys_reset` active-low peripheral reset. `audio_ctrl` @ `0x4000_0000`
keeps its original behavior and `led_n[3:0]` pinout; no new PL external pins
or XDC changes are introduced.

The normative DSP register map, stream/frame semantics (32-bit packed stereo
frames `{R[15:0], L[15:0]}`, `tlast` per 128-frame output hop, 512-frame
latency), fixed-point formats and AXI DMA programming sequence are specified
in `specs/001-audio-studio/contracts/hw-dsp.md` and summarized in
`docs/hw-dsp.md`.

## `audio_ctrl` AXI4-Lite interface

`audio_ctrl_top` (`hardware/rtl/audio_ctrl/audio_ctrl_top.sv`) identifies the
PL and drives the four on-board LEDs.

- Base address `0x4000_0000`, 64 KB window (16-bit byte address), 32-bit data.
- Clock `s_axi_aclk` = PS FCLK0 100 MHz; reset `s_axi_aresetn` active low
  (from `proc_sys_reset`, sourced from PS `FCLK_RESET0_N`).
- `AW`/`W` accepted independently (either order), writes commit when both are
  present; `B`/`R` responses are always OKAY (`2'b00`). Unmapped reads return 0,
  unmapped writes are ignored.

| Offset | Name | Access | Reset | Description |
|---|---|---|---|---|
| `0x0000` | ID | R | `0x41554449` | ASCII "AUDI"; writes ignored |
| `0x0004` | STATUS | R | `0x00000000` | Reserved, reads 0 |
| `0x0008` | VERSION | R | `0x00010000` | v1.0 (`pl_ready` requires this value) |
| `0x000C` | LEDS | R/W | `0x00000000` | bits [3:0] logical LED state (1 = lit); upper bits ignored/read 0; writes take effect immediately |

`led_n = ~LEDS[3:0]`: `bit0..bit3` map to LED1..LED4 and drive the pins
active low (logical 1 lights the LED = pin low). Reset `LEDS = 0` gives
`led_n = 4'b1111` (all LEDs off).

## `audio_dsp_top` (HLS core + contract wrapper)

- `audio_dsp_top` (thin SystemVerilog wrapper in `hardware/rtl/hw_dsp/` around
  the Vitis HLS C++ core `audio_dsp_core`) is instantiated in the block design
  as a module reference, clocked by `FCLK_CLK0` 100 MHz with active-low
  `s_axi_aresetn` from the shared `proc_sys_reset`.
- AXI4-Lite slave `s_axi` at `0x4001_0000`, 64 KB decode, 32-bit data.
  Registers: `ID` (`0x0000` = `0x48574453` "HWDS"), `VERSION` (`0x0004` =
  `0x00010000`), `CTRL` (`0x0008`), `STATUS` (`0x000C`), `DENOISE_STRENGTH`
  (`0x0010`), `BLOCK_FRAMES` (`0x0014`, reset 240), `NOISE_LEARN_PROGRESS`
  (`0x0018`), `SPECTRUM_SEQ` (`0x001C`), `BIQUAD_COEF` 30 words
  (`0x0020..0x0094`, Q5.23), `CAPABILITIES` (`0x0098`, bit0 = 0), and the
  read-only 512-word `SPECTRUM` window (`0x3000..0x37FC`). Exact semantics:
  `specs/001-audio-studio/contracts/hw-dsp.md` §4.
- AXI4-Stream slave `s_axis` (from DMA `M_AXIS_MM2S`) and master `m_axis`
  (to DMA `S_AXIS_S2MM`): 32-bit beats, `tdata[15:0] = L`, `tdata[31:16] = R`
  (S16), standard `tvalid/tready` backpressure; the core ignores
  `s_axis_tlast` and asserts `m_axis_tlast` on the last frame of each
  128-frame output hop. Output hop `c` is released after input hop `c+3`
  (512-frame latency); `OutputFramesAvailable(N) = 128*max(0, floor(N/128)-3)`.
- `CAPABILITIES[0] = 0`: no optional ASR tap stream in this delivery; the
  wrapper exposes only `s_axis`/`m_axis`.
- The HLS IP is generated/exported with Vitis HLS (see `docs/hw-dsp-bd.md`);
  generated HLS output lives under `build/hls/` and is not checked in.

## AXI DMA and PS7 `S_AXI_HP0`

- Xilinx AXI DMA IP at `0x4002_0000` (64 KB AXI4-Lite control window):
  **simple (direct register) mode, no scatter-gather** (`c_include_sg = 0`),
  both MM2S and S2MM enabled, 32-bit memory-map data width, 32-bit AXI4-Stream
  data width, 32-bit address width. Register layout is PG021 direct-mode:
  `MM2S_DMACR/DMASR/SA/LENGTH` and `S2MM_DMACR/DMASR/DA/LENGTH`.
- Stream wiring: `axi_dma/M_AXIS_MM2S -> audio_dsp/s_axis`,
  `audio_dsp/m_axis -> axi_dma/S_AXIS_S2MM`. The DSP streams have no `TKEEP`
  (all four bytes always valid); an `xlconstant` ties
  `axi_dma/s_axis_s2mm_tkeep[3:0]` to `4'hF`.
- DMA masters `M_AXI_MM2S` and `M_AXI_S2MM` connect to a SmartConnect
  (2 SI / 1 MI, 32-bit -> 64-bit conversion) whose master drives PS7
  `S_AXI_HP0`. `S_AXI_HP0` is 64-bit data / 32-bit address and sees PS DDR
  (1 GiB, `0x0000_0000..0x3FFF_FFFF`), so the 32-bit DMA masters reach DDR
  with cache coherency handled by the PS HP port.
- Interrupt outputs (`mm2s_introut`, `s2mm_introut`) are left unconnected:
  the Linux/Go driver polls `DMASR`.

## Board LEDs (AX7Z020 non-B, PL Bank 35, active low)

| Logical bit | Silkscreen | FPGA ball | Bank | Lit level | Meaning (architecture B) |
|---|---|---|---|---|---|
| bit0 | LED1 | J14 | 35 | 0 | stream active |
| bit1 | LED2 | K14 | 35 | 0 | processing active (`has_enabled_eq_stage \|\| vocal_enable \|\| denoise_active`) |
| bit2 | LED3 | J18 | 35 | 0 | ASR ready (`asr_enable && asr_ready`) |
| bit3 | LED4 | H18 | 35 | 0 | attention/error (config error, noise not ready, ASR not ready/failed) |

XDC: `hardware/constraints/audio_ctrl.xdc` binds `led_n[0..3]` to
J14/K14/J18/H18 with `IOSTANDARD LVCMOS33` (Bank 35 defaults to 3.3 V via
VCCIO35; update the IOSTANDARD if J28/J29 change Bank 35 voltage). These are
the only PL external pins. No `create_clock` is needed in the XDC: the single
PL clock is PS7 `FCLK_CLK0`, generated and constrained inside the block design.

## Block design and PS7 (`hardware/bd/audio_bd.tcl`, `hardware/bd/rebuild.tcl`)

- `processing_system7`: DDR3 1 GiB (`MT41J256M16 RE-125` preset, 32-bit,
  533.333 MHz), `FCLK_CLK0` = 100 MHz, `M_AXI_GP0` enabled, `FCLK_RESET0_N`
  enabled; UART1 on MIO48/49 (115200 console), GEM0 on MIO16-27 with MDIO
  MIO52/53, SD0 on MIO40-45 (card detect MIO47). Board preset data lives in
  `hardware/bd/boards/ax7z020_non_b/1.0/`. `CONFIG.PCW_USE_S_AXI_HP0 = 1`
  enables the HP0 slave port (64-bit data / 32-bit address, 1 GiB DDR).
- GEM0 PHY address 3 is a board strap / Linux device-tree setting
  (`audio-board.dtsi`: `ethernet-phy@3`); the Zynq-7000 PS7 has no PHY-address
  configuration parameter, only the RGMII/MDIO MIO mapping above.
- `axi_ic` (`axi_interconnect`, 1 SI / 3 MI): `ps7/M_AXI_GP0` ->
  `audio_ctrl/s_axi` (`0x4000_0000`), `audio_dsp/s_axi` (`0x4001_0000`),
  `axi_dma/S_AXI_LITE` (`0x4002_0000`).
- `data_ic` (`smartconnect`, 2 SI / 1 MI): `axi_dma/M_AXI_MM2S`,
  `axi_dma/M_AXI_S2MM` -> `ps7/S_AXI_HP0`; address spaces
  `axi_dma/Data_MM2S` and `axi_dma/Data_S2MM` map PS DDR (`0x0000_0000`,
  1 GiB).
- `proc_sys_reset` produces the shared 100 MHz active-low peripheral reset for
  both interconnects, `audio_ctrl`, `audio_dsp` and `axi_dma`.
- Address windows are 64 KB each at `0x4000_0000`, `0x4001_0000`,
  `0x4002_0000` and do not overlap; `validate_bd_design` must report no
  CRITICAL WARNING before synthesis.
- `audio_dsp_top` and its HLS core (`audio_dsp_core`) are added by
  `rebuild.tcl` from `hardware/rtl/hw_dsp/` before the BD is loaded; see
  `docs/hw-dsp-bd.md` for the HLS IP generation/import flow.

## Build

```powershell
# From the repository root:
# 1. Generate/export the Vitis HLS DSP core IP (build/hls/audio_dsp_core):
pwsh -NoProfile -File hardware/rtl/hw_dsp/build_hls.ps1 -Flow csynth
# 2. Build the PL with Vivado 2026.2 (sourced HLS IP import + BD + synth/
#    impl/bitstream + XSA/report gates):
make pl          # = make vivado; creates build/vivado/ project and runs the full flow
```

Equivalent direct command (override the executable with `make pl VIVADO=<path>`):

```powershell
vivado -mode batch -source hardware/bd/rebuild.tcl -tclargs --bitstream
```

Equivalent on Windows when Vivado is not on PATH:

```powershell
$vivado = if ($env:AUDIO_VIVADO_BIN) { $env:AUDIO_VIVADO_BIN } else { (Get-Command vivado).Source }
& $vivado -mode batch -source hardware/bd/rebuild.tcl -tclargs --bitstream
```

Outputs under `build/vivado/` (gitignored):

- `audio_routed.xsa` — fixed XSA with bitstream
- `audio.xsa` — fixed XSA without bitstream (SDT handoff)
- `audio_timing.rpt`, `audio_utilization.rpt`, `audio_methodology.rpt` —
  post-implementation timing/check_timing, utilization and methodology reports

Gates enforced by the script: Vivado 2026.2, `validate_bd_design` clean,
synthesis/implementation/bitstream complete, WNS ≥ 0 and 0 unconstrained
internal endpoints (`unconstrained_internal_endpoints` from the check_timing
section embedded in `audio_timing.rpt`). The static LED outputs are reported
under `no_output_delay` (no output timing requirement is placed on the LED
pins), which is expected and excluded from the internal-endpoint gate. The
script fails on Vivado version ≠ 2026.2, missing HLS core inputs, synthesis or
implementation failure, timing-gate failure, or missing outputs.

## Simulation

```powershell
pwsh -NoProfile -File scripts/sim-pl.ps1           # audio_ctrl XSim gate (TEST_PASS)
pwsh -NoProfile -File scripts/sim-hw-dsp-wrap.ps1  # wrapper protocol XSim gate (TEST_PASS)
pwsh -NoProfile -File hardware/rtl/hw_dsp/build_hls.ps1 -Flow csim  # HLS core CSim
```

`scripts/sim-pl.ps1` resolves `xvlog`/`xelab`/`xsim` from `AUDIO_VIVADO_BIN`
(executable or bin directory) or `PATH`, compiles `audio_ctrl_top.sv` and
`hardware/sim/tb_audio_ctrl.sv` into `build/sim/audio_ctrl`, runs
`tb_audio_ctrl`, and requires `TEST_PASS` (exit non-zero otherwise). HLS core
verification against the golden vectors (`hardware/sim/hwdsp/vectors/*.vec`)
runs through the HLS CSim testbench; any XSim wrapper/IP testbench provided
by `hardware/rtl/hw_dsp/` is run alongside it.

Testbench coverage (`hardware/sim/tb_audio_ctrl.sv`): reset `led_n = 4'b1111`;
ID `0x41554449`, STATUS `0`, VERSION `0x00010000`, LEDS `0`; write `0x5` →
read `0x5`, `led_n = 4'b1010`; write `0xF` → read `0xF`, `led_n = 4'b0000`;
write `0xFFFFFFFF` → read `0xF`, `led_n = 4'b0000`; write `0` → `led_n =
4'b1111`; read-only register writes ignored; unmapped reads return 0 and
unmapped writes are ignored with OKAY; AW-before-W and W-before-AW ordering;
asynchronous reset clears LEDS.

## Final gate evidence (Vivado 2026.2, core G1 `5c44617` + wrapper `eafe547`)

- `validate_bd_design`: no CRITICAL WARNING / error; address map overlaps: none.
- XSim: `scripts/sim-hw-dsp-wrap.ps1` and `scripts/sim-pl.ps1` both `TEST_PASS`.
- `synth_design Complete!`, `write_bitstream Complete!`.
- Timing (`build/vivado/audio_timing.rpt`): WNS **+0.050 ns** (TNS 0, 0
  failing setup endpoints), WHS **+0.036 ns** (THS 0), WPWS +3.870 ns; all
  user timing constraints met; `unconstrained_internal_endpoints = 0`
  (`no_output_delay = 4` on static `led_n[3:0]`, expected).
- Methodology (`build/vivado/audio_methodology.rpt`): no TIMING Critical
  Warning/Error; only `TIMING-18` Warning ×4 for the static LED outputs
  missing output delay.
- Utilization (`build/vivado/audio_utilization.rpt`): Slice LUTs 14,457 /
  53,200 = 27.17%; Slice Registers 16,097 / 106,400 = 15.13%; Block RAM
  Tiles 35.5 / 140 = 25.36% (22 RAMB36 + 27 RAMB18); DSPs 95 / 220 = 43.18%.
- `build/vivado/audio_routed.xsa` (including `audio_routed.bit`) sha256
  `570db51e589d1665de4d7bd9a73cc3c104c7bf1e4fa742cc9ffb56533d9648f9`;
  `build/vivado/audio.xsa` (no bitstream) sha256
  `85ca70e3354a63143c88e19877bab9c70705ee7b95f6cd1815667a929452ff24`.
- Full details and the stage 2 → 3 XSA/SDT/machine handoff:
  `docs/hw-dsp-bd.md`.
