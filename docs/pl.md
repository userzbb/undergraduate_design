# PL (`audio_ctrl`) — Register Map, LEDs, Build and Sim

Architecture B: the PL contains only a minimal AXI4-Lite controller
`audio_ctrl_top` (`hardware/rtl/audio_ctrl/audio_ctrl_top.sv`) that identifies
the PL and drives the four on-board LEDs. No NPU/KWS/DMA/interrupt logic.

## AXI4-Lite interface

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

## Block design and PS7 (`hardware/bd/rebuild.tcl`)

- `processing_system7`: DDR3 1 GiB (`MT41J256M16 RE-125` preset, 32-bit,
  533.333 MHz), `FCLK_CLK0` = 100 MHz, `M_AXI_GP0` enabled, `FCLK_RESET0_N`
  enabled; UART1 on MIO48/49 (115200 console), GEM0 on MIO16-27 with MDIO
  MIO52/53, SD0 on MIO40-45 (card detect MIO47). Board preset data lives in
  `hardware/bd/boards/ax7z020_non_b/1.0/`.
- GEM0 PHY address 3 is a board strap / Linux device-tree setting
  (`audio-board.dtsi`: `ethernet-phy@3`); the Zynq-7000 PS7 has no PHY-address
  configuration parameter, only the RGMII/MDIO MIO mapping above.
- `axi_interconnect` (1 SI / 1 MI): `ps7/M_AXI_GP0` -> `audio_ctrl/s_axi`;
  `audio_ctrl` is a module reference to `audio_ctrl_top`; `led_n[3:0]` is an
  external output port; `proc_sys_reset` produces the 100 MHz peripheral reset.
- Address: `audio_ctrl/s_axi` mapped at `0x4000_0000`, range 64 KB (`0x10000`).

## Build

```powershell
# From the repository root (Vivado 2026.2 on PATH):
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
- `audio_timing.rpt`, `audio_utilization.rpt` — post-implementation reports

Gates enforced by the script: WNS ≥ 0 and 0 unconstrained internal endpoints
(`unconstrained_internal_endpoints` from the check_timing section embedded in
`audio_timing.rpt`). The four static LED outputs are reported under
`no_output_delay` (no output timing requirement is placed on the LED pins),
which is expected and excluded from the internal-endpoint gate. The script
fails on Vivado version ≠ 2026.2, synthesis or implementation failure,
timing-gate failure, or missing outputs.

## Simulation (XSim)

```powershell
pwsh -NoProfile -File scripts/sim-pl.ps1
```

`scripts/sim-pl.ps1` resolves `xvlog`/`xelab`/`xsim` from `AUDIO_VIVADO_BIN`
(executable or bin directory) or `PATH`, compiles `audio_ctrl_top.sv` and
`hardware/sim/tb_audio_ctrl.sv` into `build/sim/audio_ctrl`, runs
`tb_audio_ctrl`, and requires `TEST_PASS` (exit non-zero otherwise).

Testbench coverage (`hardware/sim/tb_audio_ctrl.sv`): reset `led_n = 4'b1111`;
ID `0x41554449`, STATUS `0`, VERSION `0x00010000`, LEDS `0`; write `0x5` →
read `0x5`, `led_n = 4'b1010`; write `0xF` → read `0xF`, `led_n = 4'b0000`;
write `0xFFFFFFFF` → read `0xF`, `led_n = 4'b0000`; write `0` → `led_n =
4'b1111`; read-only register writes ignored; unmapped reads return 0 and
unmapped writes are ignored with OKAY; AW-before-W and W-before-AW ordering;
asynchronous reset clears LEDS.
