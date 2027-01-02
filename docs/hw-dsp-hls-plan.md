# HLS PL 加速器实现计划（协调版）

目标：Vitis HLS 核心 + SV wrapper 在 AX7Z020（xc7z020，100 MHz FCLK0）上**实时、可综合、可上板**，
满足 `specs/001-audio-studio/contracts/hw-dsp.md`（寄存器/流/定点逐位一致）。

## 现状（main）

| 部分 | 状态 | 证据 |
|---|---|---|
| 契约 + 定点模型 + 8 黄金向量 | 完成 | `tools/hwdspmodel`、`hardware/sim/hwdsp/vectors/` |
| 板端软件（驱动/回退/协议） | 完成 | `internal/hwdsp`、`internal/board`（含幂等/原子性修复 `33ad6bf`） |
| HLS 核心 C++（`hardware/hls/`） | 功能 bit-exact，**非实时** | csim 9/9 PASS；csynth：99M cycles/hop、LUT 48.9k (91.9%) |
| SV wrapper / 导出流程 / 协议门禁 | 完成 | `hardware/rtl/hw_dsp/`、`scripts/sim-hw-dsp-wrap.ps1`，XSim `TEST_PASS`，`docs/hw-dsp-hls-ip.md` |
| BD 集成 + Vivado 流程 | 预演中 | `hw-dsp-hls-bd`（当前 IP 为基线，core 优化后重导出重建） |
| 独立验证（黄金向量/协议/性能门禁） | 进行中 | `hw-dsp-hls-verify` |
| XSA→SDT→镜像→上板 | 未开始 | 待最终 bitstream |

## 阶段与门禁

### G1 核心实时性（owner: hw-dsp-hls，当前阻塞项）

验收（csynth.rpt，xc7z020，10 ns）：

- 每 128 帧 hop 调用延迟 **≤ 60,000 cycles**（预算 266,667 cycles/hop；240 帧块 = 500,000 cycles）
- 1024 点频谱 FFT 每 18.75 hop 一次：单次 ≤ 200,000 cycles 且摊销 ≤ 15,000 cycles/hop（建议独立调用，不进 hop 循环）
- 资源：LUT ≤ 25,000、FF ≤ 25,000、DSP ≤ 96、BRAM ≤ 64 BRAM36、Fmax 估算 ≥ 110 MHz
- csim 9/9 bit-exact 保持；`audio_dsp_core.h` 端口不变（wrapper 已按此验证）

实施顺序（每步跑 csim 9/9 + csynth，记录数字）：

1. 大数组 `BIND_STORAGE` 绑 BRAM/U_RAM（输入/频谱/OLA/denoise 状态/频谱 ring），小表 `ARRAY_PARTITION`
2. FFT 重构：按 stage 的 ping-pong 双缓冲 + butterfly 内层 `PIPELINE II=1`；去掉 O(N) `bitrev_idx`；512 正/逆与 1024 前向共用引擎
3. vocal/denoise 的 48-bit 除法与 isqrt 改为共享迭代单元（去掉 INLINE 复制）
4. 顶层拆分 spectrum 调用，避免大循环里条件调用；热循环去除法/取模

### G2 重导出 IP + wrapper 协议回归（owner: hw-dsp-hls-ip 已退出，由 core/bd 按脚本执行）

`pwsh -File hardware/rtl/hw_dsp/build_hls.ps1 -Flow all` → IP 导出成功 + `scripts/sim-hw-dsp-wrap.ps1` 仍 `TEST_PASS`

### G3 独立验证 + 性能/面积门禁（owner: hw-dsp-hls-verify）

- 导出 RTL 行为金标：8 向量 bit-exact + 频谱/噪声学习/流 chunk
- 协议：软复位幂等、CTRL[5] 1→1 不重启、配置 hop 边界生效、频谱跨 swap 一致、AXI-Lite 读无副作用
- 性能/面积：逐条核对 G1 门槛，不达标列失败项

### G4 BD + 最终 bitstream/XSA（owner: hw-dsp-hls-bd）

`audio_dsp @0x40010000`（wrapper 模块引用）、AXI DMA `@0x40020000` simple 模式、PS7 `S_AXI_HP0`、`audio_ctrl @0x40000000` 不变；
Vivado 综合/实现 WNS ≥ 0、无未约束端点、资源不超器件、XSA 导出。

### G5 镜像与上板（coordinator）

XSA → SDT → `gen-machine-conf` → `meta-audio` → EDF BitBake → `.wic.xz` + `BOOT.BIN` → 上板：`/dev/audio_dma` 加载、DMA/缓存一致性、CPU 占用对比、S16 对比 SNR、长稳、回退验证。

## 约定

- 所有 worker 先读 `skill://zynq-edf-board-flow`、`skill://ax7z020` 及相关 HLS/Vivado skills。
- 只改自己 worktree 的文件；契约数值/寄存器/协议均不变。
- 每个阶段以实测报告数字为准，不口头声称通过。
