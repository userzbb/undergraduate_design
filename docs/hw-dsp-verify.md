# Hardware DSP HLS Route — Independent Verification Report (`hw-dsp-hls-verify`)

Independent verification of the Vitis HLS route for `audio_dsp_top`
(`hw-dsp-hls` HLS C++ core + `hw-dsp-hls-ip` thin SystemVerilog wrapper / IP
export). Normative basis: `specs/001-audio-studio/contracts/hw-dsp.md` (v1.0),
`docs/hw-dsp.md`, `tools/hwdspmodel`, `hardware/sim/hwdsp/vectors/*.vec`.

No core, wrapper, BD or exported IP source was modified. All verification
scripts and test benches live under `scripts/hw-dsp-verify/`:

| File | Purpose |
|---|---|
| `vec_tool.py` | Independent `hwdsp-vector` v1 parser / geometry + signal analyzer |
| `vitis_hls_run.py` | Isolated Vitis HLS runner (stages project on C: temp to avoid host `E:\dev\null` make pollution) |
| `tb_hwdsp_vectors.cpp` | Independent core csim test bench (8 vectors + edge tests) |
| `run_vector_csim.py` | Stages core sources + independent bench + vectors; runs `vitis-run --mode hls --csim`; emits JSON |
| `run_core_csynth.py` | Stages core sources; runs `v++ --compile --mode hls`; parses `csynth.rpt` |
| `stub_audio_dsp_core.sv`, `tb_wrapper.sv`, `run_wrapper_xsim.py` | Wrapper protocol XSim bench with a behavioral core stub (fast, contract/driver-facing behavior) |
| `tb_integration.sv`, `run_integration_xsim.py` | Wrapper + exported HLS core RTL XSim integration (first bypass hop vs golden vector, old export + b831) |
| `tb_integration_full.sv`, `run_integration_full_xsim.py` | Wrapper + final core RTL full integration XSim (bypass+backpressure, soft reset/config, CTRL[5], 22-hop spectrum vector) |
| `check_contract.py` | Static port/attribute/register/interface/wrapper checks vs contract + `internal/hwdsp` |
| `results/` | Captured JSON / check logs for the recorded runs (csim, csynth, wrapper XSim, integration XSim, static contract) |

Skills read and applied in this round:
`skill://zynq-edf-board-flow` (stage/gate discipline, read-only sibling
worktrees, no source modification), `skill://ax7z020` (board facts: AX7Z020
non-B, xc7z020clg400-2, 100 MHz FCLK0), `skill://hls-run-flow`
(`vitis-run --mode hls --csim`, `v++ --compile --mode hls`, log handling),
`skill://hls-synth-report` (csynth.rpt/resources/II extraction),
`skill://hls-impl-report`, `skill://hls-ii-diagnose` (pipelined-loop/II
interpretation and memory-dependency warnings), `skill://hls-synthesizable`
(core synthesizability review), `skill://vivado-simulate-rtl` (XSim
xvlog/xelab/xsim flow). `skill://vivado-timing-methodology-checks` was not
needed (no post-synthesis timing methodology report/timing violation in scope;
only HLS csynth estimate).

## 1. Versions / commits verified

| Item | Revision | SHA-256 (key file) |
|---|---|---|
| Wrapper `hardware/rtl/hw_dsp/audio_dsp_top.sv` (current fixed) | `eafe547` (main `973ef9d`; final main merge `d8f297e`) | `5e9fa8830c0d6a5ad30511d6113179f22e58331c6e8286cce5b336425d6f934a` |
| Wrapper first verified (buggy input gating, historical) | `244de0c` | `b51f02e76e0897f0a0d3807556bafef3b5089fad8c8497b62e813ed9eec30794` |
| Core final (G1) `hardware/hls/audio_dsp_core.cpp` | `5c44617` (merged main `d8f297e`) | cpp `d0eb35f100c7879a2759e7e459889b326940c9456f4110beb05fcf528df6a576`; header `99423aba15fbb8de466d31b086509e49dd800616f4d03962e23bcf096eea9c5b`; tables `c44dbd6b9077f358bf7558d03d74e0f0efeae42875aa2079ff8b46c651719376` |
| Core historical baselines | `d10f157` / `388dc5c` (merge `b16637e`) | baseline cpp `9d55b522…`; attempt-1 cpp `ce1ed6ca…` |
| Independent final IP export (this round) | `build/hw-dsp-verify/csynth-final3/audio_dsp_core.zip` and `work/hls/impl/ip/hdl/verilog` (from final source `d0eb35f…`) | zip `b5ad57b0fe2282150678b2e567928b7961952b2a540ee7a81653ae577cca7e53` |
| Core worker IP export (reference only) | `../hw-dsp-hls/build/hls/audio_dsp_core/audio_dsp_core.zip` (from `5c44617`) | zip `13f0762d0a17a5281043a3e4c2d645a3350ace5644564e4d029debe1f05b99be` |
| Old exported IP RTL (historical integration evidence) | `../hw-dsp-hls-ip/build/hls/audio_dsp_core/hls/impl/verilog` (`d10f157` export; LUT 48,891; HLS_SYN_LAT 348,000,868) | — |

## 2. Environment

- Vitis HLS 2026.2 (`F:\AMDDesignTools\2026.2\Vitis`, `v++`/`vitis-run`, clang-16 csim).
- Vivado 2026.2 XSim (`xvlog`/`xelab`/`xsim`), target part `xc7z020clg400-2`, 100 MHz.
- Host note: `E:\dev\null` exists as a regular file on this machine, which
  breaks Vitis HLS csim's generated makefile (`-include /dev/null`); all HLS
  flows therefore stage the project on a C:-drive temp directory
  (`vitis_hls_run.py`). No source or host file was changed.

### Reproduce

```powershell
# 1. Golden-vector core csim (final core 5c44617; 8 vectors + edge tests)
python scripts/hw-dsp-verify/run_vector_csim.py `
    --hls-src ../hardware/hls `
    --vectors hardware/sim/hwdsp/vectors `
    --out build/hw-dsp-verify/csim-final3

# 2. Core csynth + independent IP export (classic HLS flow)
python scripts/hw-dsp-verify/run_core_csynth.py `
    --hls-src ../hardware/hls `
    --out build/hw-dsp-verify/csynth-final3

# 3. Wrapper protocol XSim (behavioral core stub; 128 checks)
python scripts/hw-dsp-verify/run_wrapper_xsim.py `
    --wrapper ../hardware/rtl/hw_dsp/audio_dsp_top.sv `
    --tb scripts/hw-dsp-verify/tb_wrapper.sv --core stub `
    --out build/hw-dsp-verify/wrapper-xsim

# 4. Wrapper + old exported IP RTL integration XSim (historical, 7 checks)
python scripts/hw-dsp-verify/run_integration_xsim.py `
    --wrapper ../hardware/rtl/hw_dsp/audio_dsp_top.sv `
    --core-rtl-dir ../hw-dsp-hls-ip/build/hls/audio_dsp_core/hls/impl/verilog `
    --out build/hw-dsp-verify/integration-xsim-new

# 5. Wrapper + final core RTL full integration XSim (35 checks)
python scripts/hw-dsp-verify/run_integration_full_xsim.py `
    --wrapper ../hardware/rtl/hw_dsp/audio_dsp_top.sv `
    --core-rtl-dir build/hw-dsp-verify/csynth-final3/work/hls/impl/ip/hdl/verilog `
    --out build/hw-dsp-verify/integration-xsim-full3

# 6. Static contract/interface checks (final wrapper + final core header)
python scripts/hw-dsp-verify/check_contract.py `
    --sv ../hardware/rtl/hw_dsp/audio_dsp_top.sv `
    --core-header ../hardware/hls/audio_dsp_core.h `
    --json scripts/hw-dsp-verify/results/contract_static.json
```

## 3. Golden vectors — independent core csim

Independent bench `tb_hwdsp_vectors.cpp` parses `.vec` files itself, drives
`audio_dsp_core` one 128-frame hop per `ap_ctrl_hs` call, checks
`O(N) = 128*max(0, floor(N/128)-3)` emission per hop (512-frame latency),
compares every output frame of the stored window bit-exactly, checks core
`m_axis` tlast on the 128th frame of every hop, checks `m_spec` 512-beat
snapshot / `SPECTRUM_SEQ` / bins, and observes `stat_*` status outputs.

Run executed against final core **`5c44617`** (`audio_dsp_core.cpp` SHA-256
`d0eb35f1…`, header `99423aba…`, tables `c44dbd6b…`;
`syn.compile.pipeline_loops=0`); previous runs covered `b831d9…`,
`388dc5c`, and `d10f157`. Final run: `build/hw-dsp-verify/csim-final3`
(committed evidence `scripts/hw-dsp-verify/results/csim_results.json`).

| Vector | ctrl | Input frames | Hops | Total out | Compared window | Mismatches | Max abs diff | Bit-exact | Spectrum | STATUS (ready/learn/prog/err) |
|---|---|---|---|---|---|---|---|---|---|---|
| `silence` | `0x1F` | 1152 | 9 | 768 | 768 (0..767) | 0 | 0 | yes | seq 0, 0 beats | 0/0/0/0 |
| `bypass` | `0x01` | 1408 | 11 | 1024 | 1024 (0..1023) | 0 | 0 | yes | seq 0 | 0/0/0/0 |
| `vocal_mix` | `0x03` | 1408 | 11 | 1024 | 1024 (0..1023) | 0 | 0 | yes | seq 0 | 0/0/0/0 |
| `vocal_colocated` | `0x03` | 1408 | 11 | 1024 | 1024 (0..1023) | 0 | 0 | yes | seq 0 | 0/0/0/0 |
| `biquad_chain` | `0x11` | 1408 | 11 | 1024 | 1024 (0..1023) | 0 | 0 | yes | seq 0 | 0/0/0/0 |
| `spectrum` | `0x09` | 2816 | 22 | 2432 | 512 (1920..2431) | 0 | 0 | yes | seq 1, 512 beats, bins bit-exact | 0/0/0/0 |
| `noise_learn_denoise` | `0x25` | 49152 | 384 | 48768 | 1024 (47616..48639) | 0 | 0 | yes | seq 0 | 1/0/375/0 |
| `stream_chunks` | `0x13` | 1408 | 11 | 1024 | 1024 (0..1023) | 0 | 0 | yes | seq 0 | 0/0/0/0 |

Per-run schedule / tlast / input-consumption / spectrum checks all passed for
all 8 vectors (`schedule_ok=1 tlast_ok=1 consumed_ok=1 spectrum_ok=1`), and
`stat_error_sticky=0` for all vectors (no internal sat24/sat26/sat32 clamps on
golden inputs). SNR is not applicable where mismatch count is 0 (bit-exact,
`snr_db = ∞`).

Coverage mapping to the requested scenarios: silence (all blocks on zeros),
bypass (STFT/OLA unity), vocal_mix (center vocal + side + low bass),
vocal_colocated (same-frequency center+side floor), biquad_chain (6-stage EQ
incl. S16 clipping), spectrum (1024-pt FFT, SEQ 1, 512 bins), noise_learn_denoise
(375-frame learning, status/progress, first denoised hops), stream_chunks
(irregular chunks; core API is hop-granular so chunk pattern is verified at the
stream/wrapper layer in §5/§6).

Additional core-level edge checks (independent bench, all PASS):

| Edge test | Result |
|---|---|
| `enable_zero` (CTRL[0]=0 with `cfg_hop_valid=1`) | no input consumed, no output emitted, status unchanged |
| `soft_reset_rerun` (6 hops of biquad_chain with non-identity Q5.23 coefs, two consecutive soft resets, rerun) | outputs bit-identical (`out1==out2==384` frames), `seq/ready/learning/progress/error` all cleared |
| `learning_abort` (0→1 start, 1→1 rewrite mid-learning, 1→0 abort, restart, soft reset) | progress 1..5, 1→1 rewrite leaves progress=5 and learning=1, abort freezes progress=10 / ready=0, 0→1 restart clears progress=0 and learning=1, soft reset clears all |

## 4. Wrapper-level protocol XSim (behavioral core stub)

`tb_wrapper.sv` + `stub_audio_dsp_core.sv` simulates `audio_dsp_top` with a
fast behavioral core that exactly matches the HLS core invocation/status
contract (including CTRL[5] edge/375-frame completion and core `g_prevLearn=0`
auto-clear handoff) and exposes hooks to force spectrum snapshots and error
sticky. Result against wrapper **`eafe547` (fix commit)**: **128/128 checks PASS**
(`SUMMARY checks=128 pass=128 fail=0`). Wrapper `244de0c` also passed the
same 128 checks with this behavioral stub; the stub does not model the HLS
AXIS input skid buffer, which is why the real-core integration test below is
required (D1).

| Requirement | Checks (all PASS) | Evidence detail |
|---|---|---|
| AXI4-Lite register map | `regs.*` (ID 0x48574453, VERSION 0x00010000, reset CTRL/STATUS/STRENGTH=0, BLOCK=240, PROGRESS/SEQ=0, CAPABILITIES=0, reserved 0x009C=0, COEF identity 0x00800000, unmapped 0x2000/0xFFFC/0xA0 etc.) | 16-bit byte addresses, 32-bit data, `s_axi_bresp/rresp=OKAY` |
| WSTRB merge | `regs.strength_wstrb_merge`, `regs.coef_wstrb_merge`, `regs.ctrl_wstrb_zero_no_change`, `regs.ctrl_reserved_byte_ignored` | byte-granular merge on STRENGTH/BIQUAD_COEF/CTRL; byte1 writes to CTRL reserved bits ignored |
| Clamps | `regs.strength_clamp_ffffffff/8001`, `regs.strength_32768_ok`, `regs.block_clamp_0_to_1/241_to_240/max` | DENOISE_STRENGTH ≤32768; BLOCK_FRAMES 1..240 |
| RO / W1P / ignored bits | `regs.id_ro`, `regs.unmapped_write_ignored`, `regs.reserved_9c_write_ignored`, `regs.ctrl_bit6_reads_0`, `regs.ctrl_bit7_w1p_reads_0` | ID/version RO; CTRL[7] self-clears reads 0; CTRL[6] reads 0 |
| Read no side effects | `regs.read_no_side_effect`, `spec.seq_stable_after_full_read` | repeated reads/512-word scan do not alter state |
| AW/W ordering + B/R backpressure | `regs.aw_w_order_w_first`, `regs.bready_backpressure`, `regs.rready_backpressure` | W-before-AW commit; BVALID/rdata held while ready=0, AW/W blocked during pending B |
| AXI-Stream gating/tlast | `stream.disabled_tready0`, `stream.disabled_mvalid0`, `stream.disabled_after_disable_tready0`, `stream.tlast_first_hop`, `stream.tlast_all_640`, `stream.reset_tready0_mvalid0` | tready/tvalid gated by enable/reset; tlast exactly on every 128th emitted frame |
| Backpressure stability | `stream.bp_valid_held_1500`, `stream.bp_no_loss_tlast_stable`, `stream.bp_data_preserved`, `stream.tvalid_stable_hop0` | `m_axis_tready=0` for 1500 cycles: TVALID/TDATA/TLAST stable, no loss, order preserved when released with toggling ready |
| Enable state retention | `stream.resume_total_640`, `stream.data_order_640` | disable/re-enable retains FIFO/stream state: 8 hops -> 640 outputs |
| Soft reset idempotence + config preservation | `srst.reset1_done`, `srst.reset2_done`, `srst.ctrl_preserved`, `srst.strength_preserved`, `srst.block_preserved`, `srst.coef0/1/29_preserved`, `srst.seq_cleared`, `srst.progress_cleared`, `srst.status_noise_cleared`, `srst.rerun_bit_identical` | two consecutive soft resets; outputs for same input bit-identical to run before resets; CTRL[0..4], STRENGTH, BLOCK, 30 COEF preserved; SEQ/progress/noise/error cleared |
| CTRL[5] learning | `learn.start_learning_status`, `learn.start_progress_0`, `learn.progress_1/2/3`, `learn.status_learning_1`, `learn.1to1_progress_stays_2`, `learn.1to1_still_learning`, `learn.abort_progress_frozen_3`, `learn.abort_status_ready0_learn0`, `learn.abort_ctrl5_reads_0`, `learn.abort_no_further_accum`, `learn.restart_progress_0`, `learn.complete_ready_progress375`, `learn.complete_progress_375`, `learn.complete_learning_0`, `learn.complete_ctrl5_autoclear`, `learn.no_restart_progress_375`, `learn.no_restart_ready1`, `learn.error_sticky_set`, `learn.softreset_clears_progress`, `learn.softreset_clears_error_ready` | 1→1 rewrite does not reset/restart; 1→0 abort freezes progress and ready=0; 375 hops completes (ready=1/progress=375/learning=0), CTRL[5] auto-clears, next hop does not restart learning; soft reset clears progress/ready/error sticky |
| SPECTRUM double buffer | `spec.seq_1_after_first_snapshot`, `spec.read_512_bins_pattern_A`, `spec.seq_still_1_mid_snapshot`, `spec.old_bank_retained_mid_snapshot`, `spec.old_bank_last_word_retained`, `spec.seq_2_after_second_snapshot`, `spec.read_512_bins_pattern_B`, `spec.mid_scan_seq_changed`, `spec.mid_scan_each_word_from_a_bank`, `spec.mid_scan_no_tearing`, `spec.reread_after_swap_consistent`, `spec.final_seq_3` | 512-word scan open across a mid-scan snapshot sees one coherent bank (no tearing), publication (bank swap + `SPECTRUM_SEQ++`) deferred to scan end; SEQ read before/after scan changes (2→3), reread yields new snapshot bit-exactly; old bank retained while new snapshot beats are arriving |
| Per-hop config atomicity | `cfg.hop4_stamped_old_ctrl/strength`, `cfg.hop5_stamped_new_ctrl/strength`, `cfg.strength_readback_new` | STRENGTH/DENOISE + CTRL mode written mid-hop take effect only on next hop call; current hop uses config latched at invocation start (core snapshots config at entry; stub stamps per-hop captured CTRL/strength) |
| Soft reset with in-flight snapshot | `srst_spec.stub_emitting_spec`, `srst_spec.soft_reset_completes_during_spec` | wrapper drains/discards 512-beat `m_spec` during discard; soft reset completes (no deadlock) |

The stub bench does not model the HLS core's AXI-Stream input register-slice;
the real-core interaction is covered by §5.

### Idempotence / atomicity checklist (coordinator items, evidence)

1. **CTRL[5] noise_learn edge semantics**: core csim `EDGE learning_abort`
   (`progress_ok`/`same1_ok`/`abort_ok`/`held_ok`/`restart_ok`/`reset_ok` all 1);
   wrapper XSim `learn.start_learning_status`, `learn.progress_1/2/3`,
   `learn.1to1_progress_stays_2`, `learn.1to1_still_learning`,
   `learn.abort_progress_frozen_3`, `learn.abort_status_ready0_learn0`,
   `learn.abort_no_further_accum`, `learn.complete_progress_375`,
   `learn.complete_learning_0`, `learn.complete_ctrl5_autoclear`,
   `learn.no_restart_progress_375`, `learn.no_restart_ready1` — all PASS.
2. **Soft-reset idempotence + config preservation**: core csim
   `EDGE soft_reset_rerun` (6 hops biquad_chain, two consecutive soft resets,
   rerun bit-identical 384 frames, seq/ready/learning/progress/error cleared);
   wrapper XSim `srst.reset1_done`, `srst.reset2_done`, `srst.ctrl_preserved`,
   `srst.strength_preserved`, `srst.block_preserved`, `srst.coef0/1/29_preserved`,
   `srst.seq_cleared`, `srst.progress_cleared`, `srst.status_noise_cleared`,
   `srst.rerun_bit_identical`, `learn.softreset_clears_progress`,
   `learn.softreset_clears_error_ready` — all PASS.
3. **SPECTRUM read consistency**: wrapper XSim shows a 512-word scan is a
   single coherent bank (`spec.mid_scan_no_tearing`,
   `spec.mid_scan_each_word_from_a_bank`), `SPECTRUM_SEQ` + bank swap is atomic
   and deferred to scan end (`spec.seq_still_1_mid_snapshot`,
   `spec.old_bank_retained_mid_snapshot`, `spec.old_bank_last_word_retained`),
   mid-scan change is observable by SEQ (`spec.mid_scan_seq_changed` s1=2→s2=3),
   and reread gives one consistent snapshot (`spec.reread_after_swap_consistent`,
   `spec.final_seq_3`) — all PASS.
4. **Config write atomicity**: wrapper XSim `cfg.hop4_stamped_old_ctrl/strength`
   (mid-hop write does not affect current hop) and
   `cfg.hop5_stamped_new_ctrl/strength` (next hop uses new config) PASS; core
   snapshots all `cfg_*` at invocation entry (`audio_dsp_core.h`,
   `docs/hw-dsp-hls-core.md`); wrapper defers core launch on `wr_commit`.
5. **AXI-Lite / AXIS protocol**: wrapper XSim `regs.*` (all register map,
   clamp, WSTRB, unmapped=0, RO/W1P, AW/W order, B/R backpressure), `stream.*`
   (enable gating, tlast every 128, TVALID/data stability under 1500-cycle
   backpressure, reset tready/tvalid=0, state retained) — all PASS.

## 5. Wrapper + real HLS core RTL integration (XSim)

### 5.1 Historical integration (bypass hop 0, 7 checks)

Bench `tb_integration.sv` streams the first 4 hops (512 frames) of
`bypass.vec` through `audio_dsp_top` + exported HLS `audio_dsp_core` RTL and
compares the first 128 emitted output frames bit-exactly against the golden
vector.

| Check | Result |
|---|---|
| `integ.id` / `integ.version` / `integ.caps0` | PASS (0x48574453 / 0x00010000 / 0) |
| `integ.reset_stream_gated` | PASS (tready=0, mvalid=0 under reset) |
| `integ.first_hop_emitted_128` | PASS (`out_count=128`, 158,897 cycles simulated on old export) |
| `integ.tlast_hop128` | PASS |
| `integ.bypass_hop0_bit_exact` (old `d10f157` export, wrapper `eafe547`) | **PASS** — 7/7 checks PASS, `mismatches=0`, `waited 158897 cycles` for first 128 frames (4 hops, bypass; ≈39.7k cycles/hop). On buggy wrapper `244de0c` this check FAILED (127/128 mismatches) — see D1. |
| `integ.bypass_hop0_bit_exact` (optimized `b831d9` RTL, wrapper `eafe547`) | **PASS** — 7/7 checks PASS, `mismatches=0`, `waited 43729 cycles` first 128 frames (4 hops, bypass; ≈10.9k cycles/hop). |

Committed logs: `results/integration_xsim_checks.txt` (old export),
`results/integration_xsim_opt_checks.txt` (b831).

### 5.2 Final core (`5c44617`) full integration with wrapper `eafe547` (35 checks, PASS)

Command per §Reproduce #5: wrapper `../hardware/rtl/hw_dsp/audio_dsp_top.sv`
(SHA `5e9fa883…`) + independently synthesized/exported core RTL
`build/hw-dsp-verify/csynth-final3/work/hls/impl/ip/hdl/verilog` (from final
core `5c44617`). Log:
`build/hw-dsp-verify/integration-xsim-full3/xsim_out.log` (committed summary
`results/integration_xsim_full_checks.txt`).

| Part / checks | Result | Measured |
|---|---|---|
| IDs / reset gating: `full.id`, `full.version`, `full.caps0` | PASS | 0x48574453 / 0x00010000 / 0 |
| **A. bypass 4-hop + backpressure**: `full.bypass_m_valid_asserted`, `full.bypass_backpressure_no_loss`, `full.bypass_hop0_emitted_128`, `full.bypass_tlast`, `full.bypass_tvalid_stable`, `full.bypass_hop0_bit_exact` | **PASS** | 512 input frames (4 hops), m_axis stalled 500 cycles then toggled ready; 128 frames bit-exact (`mismatches=0`), `tlast_err=0`, `stab_err=0`; `partA_cycles=88615` |
| **B. soft reset idempotence + config preserve**: `full.srst1_done`, `full.srst2_done`, `full.srst_ctrl_preserved`, `full.srst_strength_preserved`, `full.srst_block_preserved`, `full.srst_coef_preserved`, `full.srst_seq_cleared`, `full.srst_progress_cleared`, `full.srst_noise_status_cleared`, `full.srst_rerun_bit_identical` | **PASS** | two consecutive CTRL[7] W1P resets with enable=1; CTRL=0x1, STRENGTH=12345, BLOCK=123, COEF0=0x00400000 preserved; SEQ/progress/noise/error cleared; rerun 4 hops bit-identical (`mismatches=0`) |
| **C. CTRL[5] learn semantics**: `full.learn_started`, `full.learn_progress_1`, `full.learn_progress_2`, `full.learn_status_learning`, `full.learn_1to1_progress_2`, `full.learn_1to1_still_learning`, `full.learn_abort_progress_2`, `full.learn_abort_ready0`, `full.learn_srst_clears_progress` | **PASS** | 0→1 starts learning, two hops give progress 1→2; 1→1 rewrite leaves progress=2 and learning=1; 1→0 abort freezes progress=2 ready=0; soft reset clears progress=0 |
| **D. golden spectrum vector**: `full.spec_2432_outputs`, `full.spec_seq_1`, `full.spec_seq_read_1`, `full.spec_tlast`, `full.spec_tvalid_stable`, `full.spec_output_window_bit_exact`, `full.spec_bins_bit_exact` | **PASS** | 2816 input frames (22 hops), 2432 outputs; SPECTRUM_SEQ=1; 512 output frames [1920,2432) bit-exact (`mismatches=0`); 512 SPECTRUM bins bit-exact (`mismatches=0`); `tlast_err=0`, `stab_err=0`; `partD_cycles=500248` (includes 32,889-cycle snapshot after last output) |
| **Total** | **35/35 PASS** | `SUMMARY checks=35 pass=35 fail=0` |

### Defect D1 (found on wrapper `244de0c`; fixed in `eafe547`, independently re-verified PASS): input FIFO head duplicated into HLS core

Root cause: the exported HLS core's AXI-Stream input register-slice
(`regslice_both_s_axis_*`) drives `s_axis_TREADY = ack_in` high even when the
`ap_ctrl_hs` core is idle. In `audio_dsp_top.sv`:

```systemverilog
wire core_s_axis_tvalid = discard ? 1'b1 : !fifo_empty; // driven while core idle
wire in_pop = !discard && (core_state == CS_RUN) && launch_hop && !fifo_empty && core_s_axis_tready;
```

While the wrapper fills its 128-frame hop FIFO (before `CS_LAUNCH`/`CS_RUN`),
the core's idle AXIS regslice accepts the same `in_mem[in_rptr]` head word
(two-deep skid buffer) while `in_pop` is gated off; those extra copies are
consumed as the first input frames of the hop, shifting/duplicating data.
XSim probe confirmed `core_state=0`, `in_count=76`, `core_s_axis_TREADY=1`
while idle. Static check `wrapper.core_axis_valid_gated` flags the same issue.

Fix landed in `eafe547` (main `973ef9d`): `core_s_axis_TVALID` is gated by
`(core_state == CS_RUN) && launch_hop && hop_beat_cnt < 128 && (discard || !fifo_empty)`
and hop launch additionally requires `ctrl_enable && fifo_full`. Independently
re-verified PASS with old export (`7/7`), `b831d9` (`7/7`), and final
`5c44617` full integration (`35/35`, bypass bit-exact + backpressure/control/
spectrum).

## 6. Static contract / driver alignment checks

`check_contract.py` against final wrapper `eafe547` (fixed) + final core header
`99423aba…` (`5c44617`): **132 checks, 0 errors, 1 warning (contract doc
erratum)**. Committed result: `results/contract_static.json`. On wrapper
`244de0c` the same checker reported 1 error (`wrapper.core_axis_valid_gated`).

- `audio_dsp_top` port list: all 29 contract ports present with correct
  directions (`s_axi_*` AXI4-Lite 32-bit / 16-bit addr, `s_axis_*`, `m_axis_*`
  32-bit, `s_axi_aclk`, active-low `s_axi_aresetn`; no `m_axis_asr`).
- Vivado interface attributes present: `ASSOCIATED_BUSIF s_axi:s_axis:m_axis`,
  `ASSOCIATED_RESET s_axi_aresetn`, `POLARITY ACTIVE_LOW`, AXI4LITE 32-bit,
  AXIS `TDATA_NUM_BYTES 4`, `HAS_TLAST 1`, `HAS_TREADY 1`, `FREQ_HZ 100000000`.
- Register word indices `W_ID..W_SPEC_LAST` match contract offsets; ID/VERSION
  literals `0x48574453` / `0x00010000`; identity `COEF_ONE=28'h0800000`
  (Q5.23 1.0); `CAPABILITIES` reads 0.
- Wrapper `u_core` connections match every `audio_dsp_core` header parameter
  (streams `s_axis`/`m_axis`/`m_spec` TDATA/TVALID/TREADY, `cfg_ctrl`,
  `cfg_noise_learn`, `cfg_strength`, `cfg_coef_s0..s5`, `cfg_soft_reset`,
  `cfg_hop_valid`, all `stat_*`) plus `ap_clk/ap_rst_n/ap_start/ap_done/ap_idle/ap_ready`;
  wrapper implements the `ap_ctrl_hs` call FSM (`CS_IDLE/CS_LAUNCH/CS_RUN`).
- Wrapper includes a 128-frame input hop FIFO (`fifo_full` launch gate; note
  contract §3.5 design note suggests a 1024-frame ring / ≥256 output FIFO;
  the HLS wrapper uses a 128-frame input hop buffer and no output FIFO,
  relying on AXI backpressure — functionally verified no-loss, but smaller
  than the design-note sizing; see risks).
- Driver alignment (`internal/hwdsp/regs.go`): all register offsets/ID/VERSION
  match; `RegDMAStatus=0x009C` is declared but unused (contract marks 0x009C
  reserved reads 0); `OutputFramesAvailable(N)` matches `128*max(0,floor(N/128)-3)`;
  Q5.23 sign-extended 28-bit coefficient mapping matches.
- Doc erratum (warning): contract BIQUAD_COEF table says reset `b0=0x00080000`
  but Q5.23 1.0 is `0x00800000` (`1<<23`); golden vectors, `tools/hwdspmodel`,
  and wrapper all use `0x00800000`. Fix the contract table text.

## 7. Synthesizability / static review of HLS core

Per `skill://hls-synthesizable`: top `audio_dsp_core` and callees use only
integer/ap_int/ap_uint arithmetic, fixed arrays, no system calls, no dynamic
memory, no virtual functions/recursion/function pointers, no STL beyond
none, no `long double`, no pointer-to-pointer/arbitrary-precision pointer
casts. All loops have compile-time constant bounds after the `388dc5c`
optimization (FFT butterfly flattened to `NB = N/2` iterations per stage).
All state is file-scope static arrays/registers cleared by `reset_state`.

## 8. Performance / area gates (G1, clarified thresholds in `docs/hw-dsp-hls-plan.md`)

Independent data source:
`build/hw-dsp-verify/csynth-final3/work/hls/syn/report/csynth.rpt`
(classic HLS flow, `part=xc7z020clg400-2`, `clock=10`,
`syn.compile.pipeline_loops=0`, `package.output.format=ip`; source
`audio_dsp_core.cpp` SHA-256
`d0eb35f100c7879a2759e7e459889b326940c9456f4110beb05fcf528df6a576`,
commit `5c44617`; committed summary `results/csynth_summary.json`, exported IP
`build/hw-dsp-verify/csynth-final3/audio_dsp_core.zip`).

| Gate (G1) | Requirement | Measured (`csynth.rpt`) | Verdict (`5c44617`) |
|---|---|---|---|
| Worst single hop call (incl. snapshot hop) | ≤ 100,000 cycles | top latency **84,442**, interval 84,443 cycles (budget 266,667/hop) | **PASS** |
| Average per hop (non-snapshot + spectrum amortized 1/18.75) | ≤ 60,000 cycles | non-snapshot ≈ 84,442 − 32,889 spectrum − 514 m_spec = **51,039**; + (32,889+514)/18.75 ≈ 1,782 → **≈ 52,821 cycles/hop** (conservative without m_spec split: 84,442−32,889+1,754 = 53,307) | **PASS** |
| Spectrum 1024-pt FFT | single ≤ 200,000; amortized ≤ 15,000/hop | `spectrum_compute = 32,889` cycles; amortized 1,782 (or 1,754 excluding m_spec emission) | **PASS** |
| LUT | ≤ 25,000 | **24,949** (47%) | **PASS** |
| FF | ≤ 25,000 | **16,265** (15%) | **PASS** |
| DSP48 | ≤ 96 | **90** (40%) | **PASS** |
| BRAM | ≤ 128 BRAM18 (= 64 BRAM36) | **61 BRAM18** (30.5 BRAM36, 21% of BRAM18) | **PASS** |
| Fmax / slack | ≥ 110 MHz, slack ≥ 0 | **139.57 MHz**, slack **+0.13 ns** at 10 ns | **PASS** |
| csim golden vectors | 8/8 vectors + edge tests bit-exact | 8/8 + 3 edge tests PASS (`§3`, `csim-final3`) | **PASS** |
| Integration XSim | wrapper + final core RTL | 35/35 checks PASS (`§5.2`) | **PASS** |

Module latencies parsed independently from the same `csynth.rpt`:
`vocal_process = 6,192`, `denoise_apply_frame = 17,244`,
`denoise_accumulate_frame = 263`, `denoise_finish_learning = 9,254`
(once/375 hops), `biquad_process = 25`/sample ×128, `spectrum_compute = 32,889`,
`reset_state = 1,154`; top latency 84,442 / interval 84,443.
`syn.compile.pipeline_loops=0`; pipelined loops are driven by explicit
`#pragma HLS PIPELINE` directives. Independent XSim of the final core RTL
(`§5.2`) confirms the datapath/control behavior; static worst-case 84,442
cycles is comfortably below the 266,667-cycle hop budget.

**G1 verdict on final commit `5c44617`: ALL G1 thresholds PASS** (worst hop
84,442 ≤ 100,000; average ≈52,821 ≤ 60,000; spectrum 32,889 ≤ 200,000 /
1,782 ≤ 15,000; LUT 24,949 ≤ 25,000; FF 16,265 ≤ 25,000; DSP 90 ≤ 96;
BRAM 61 ≤ 128 BRAM18; Fmax 139.57 MHz ≥ 110, slack +0.13 ≥ 0). The earlier
`b831d9` WIP LUT violation (25,023 > 25,000) is fixed by `5c44617` (removed
unreachable denoise saturation clamps; independent rerun confirms 24,949).

## 9. Defect / risk list

1. **D1 (fixed, verified) — input stream duplication with real HLS core**:
   wrapper `244de0c` drove `core_s_axis_tvalid` while core idle; HLS AXIS
   regslice accepted FIFO head (and discard zeros) while `in_pop` was gated.
   Fixed in `eafe547` (`core_state==CS_RUN && launch_hop && hop_beat_cnt<128`);
   final integration XSim (wrapper `eafe547` + core `5c44617` RTL) PASS 35/35,
   bypass bit-exact, backpressure stable.
2. **D2 (fixed in wrapper `244de0c`) — soft-reset deadlock during in-flight
   spectrum snapshot**: `core_spec_tready = discard ? 1 : !spec_pending_stall`
   drains/discards `m_spec`; stub XSim
   `srst_spec.soft_reset_completes_during_spec` PASS.
3. **D3 (fixed during verification, core; historical)** — original
   variable-bound FFT loops / `ap_int<20>(699051)` OLA gain overflow produced
   `-0.5×` outputs. Fixed (`d10f157`, then constant-trip loops `388dc5c`,
   final `5c44617`); final csim bit-exact on all 8 vectors.
4. **D4 (doc erratum, fixed) — contract BIQUAD_COEF reset `b0=0x00080000` vs
   actual Q5.23 identity `0x00800000`**; static checker warning only (code,
   vectors, model use `0x00800000`). Contract text corrected in
   `specs/001-audio-studio/contracts/hw-dsp.md`.
5. **R1 — wrapper buffer sizing vs contract design note**: 128-frame input hop
   FIFO (not 1024-frame ring) and no output FIFO; backpressure directly stalls
   the core. Independent full integration exercised a 500-cycle output stall
   and toggled ready with no loss/tlast error; worst static hop 84,442 cycles
   < 266,667 budget, so real-time margin remains. Not a G1 failure.
6. **R2 — config writes during an active hop**: wrapper drives live `cfg_*`
   pins; core snapshots at invocation start and wrapper defers launch on
   `wr_commit`; a write after `ap_start` in the first core cycles could race
   with entry snapshot. Recommended wrapper hardening: latch config at
   `CS_LAUNCH`; stub test only confirms intended per-hop boundary.
7. **R3 — driver `ReadSpectrum` sequence robustness**: wrapper defers bank
   swap/SEQ across an open 512-word scan and returns coherent old-bank reads;
   software should keep re-read-on-SEQ-change logic for robustness; driver
   still declares unused legacy `RegDMAStatus=0x009C`.
8. **D5 (resolved in final docs)** — earlier docs called 42 BRAM as 36K blocks;
   final core docs and this report use 61 BRAM18 (30.5 BRAM36) matching
   `csynth.rpt`.

## 10. Not covered / limitations

- Full 8-vector RTL cosim/XSim was not run for the final core: csim is
  bit-exact on all 8 vectors + 3 edge tests; RTL integration XSim covers
  bypass 4-hop (bit-exact + backpressure/tlast), soft reset/config
  preservation, CTRL[5] start/1→1/abort, and the 22-hop spectrum vector
  (512 output window + 512 bins bit-exact, SEQ=1). Vocal/denoise/biquad
  vectors and 375-hop learning completion are covered at csim and by the
  behavioral-core wrapper stub, not full 375-hop RTL XSim.
- Independent IP archive produced (`csynth-final3/audio_dsp_core.zip`,
  SHA `b5ad57b0…`); BD rebuild/integration with the optimized core and
  post-synthesis timing closure are G2/G4, not executed here.
- No board bring-up, XSA/SDT/machine/Yocto/DMA end-to-end; those are G4/G5.
  Fmax 139.57 MHz / slack +0.13 ns are HLS csynth estimates, not routed
  timing.
- No SVA/coverage-driven verification or formal check of AXI4-Lite.
