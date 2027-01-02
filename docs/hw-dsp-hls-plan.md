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

- 最坏单次 hop 调用（含频谱快照那一次）延迟 **≤ 100,000 cycles**（实时预算 266,667 cycles/hop；240 帧块 = 500,000 cycles）
- 平均每 hop 延迟 **≤ 60,000 cycles**：`非快照 hop + 频谱快照摊销(1/18.75)`，例如 51.8k + 32.9k/18.75 ≈ 53.6k
- 1024 点频谱 FFT 每 18.75 hop 一次：单次 ≤ 200,000 cycles 且摊销 ≤ 15,000 cycles/hop（独立调用，不进 hop 循环）
- 资源：LUT ≤ 25,000、FF ≤ 25,000、DSP ≤ 96、BRAM ≤ 128 BRAM18（= 64 BRAM36）、Fmax 估算 ≥ 110 MHz（slack ≥ 0）
- 说明：G1 判定以「实时预算满足 + 上述门槛」为准；最坏调用 84.7k cycles（0.85 ms）仍低于 2.67 ms hop 预算约 3 倍，属实时；只有 LUT 门限需严格达标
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

## 与 `zynq-edf-board-flow` 阶段对照

| 流程阶段 | 对应本计划 | 出口门禁 / 证据 |
|---|---|---|
| 1 硬件工程（RTL/BD/XDC/PS7） | G1–G4 | HLS csim + wrapper XSim `TEST_PASS` + 核心/包装集成 XSim 黄金向量 + WNS≥0、0 未约束端点 + `audio_routed.xsa`（含 bitstream）哈希 |
| 2 XSA → SDT | G5a | 用 `esw-xsa-to-sdt`（`gen_sdt.sh --custom-dts linux/image/meta-audio/recipes-bsp/audio-dts/files/audio-board.dtsi`，板上 GEM0 PHY 地址 3）输出 SDT 目录含 bitstream + DTS；节点/地址核对 |
| 3 SDT → 机器配置 | G5b | `esw-gen-machine-conf parse-sdt`（有 Yocto 环境）；公共 rootfs machine + 板级 boot machine 两名；`bitbake -p` 与 `-n` 干跑通过 |
| 4 layer 与配方 | G5c | `linux/image/meta-audio`（audio-noded/audio-dts/audio-dma）在 EDF 检出里 `bitbake -c compile audio-noded audio-dma` 通过；bblayers 指向仓库 layer |
| 5 镜像与 boot 产物 | G5d | `*.wic.xz` + `BOOT.BIN` + `SHA256SUMS`，哈希记录；重建前后哈希对比 |
| 6 烧录与首次启动 | G5e | 串口 FSBL/U-Boot/内核日志、`uname -a`、`audio_dma.ko` 哈希与 `/dev/audio_dma`、`ip addr`=192.168.7.2/24、ping/SSH |
| 7 验收 | G5f | 连续采集完整性、触发/DMA 块边界、故障注入与恢复（PL fault→CPU 回退→恢复）、长稳；原始输出存 `artifacts/` |
| 8 CI 与发布 | G5g | 托管 `ci.yml` 绿；`build-hardware.yml`/`build-image.yml` 自托管 run 绿且产物哈希校验；Release 资产齐全、`CHANGELOG.md` 更新 |

### 阶段 1 已接入的入口（本次）

- `make hw-hls`：`hardware/rtl/hw_dsp/build_hls.ps1 -Flow all`（HLS csim + csynth + IP 导出）
- `make pl`：先 `hw-hls` 再 `hardware/bd/rebuild.tcl --bitstream`
- `make sim` / `scripts/verify.ps1 -RunSim`：`scripts/sim-pl.ps1`（audio_ctrl）+ `scripts/sim-hw-dsp-wrap.ps1`（audio_dsp wrapper 协议）
- `.github/workflows/build-hardware.yml`：新增 HLS csim/csynth/导出步骤（`AUDIO_VITIS` 仓库变量）与 wrapper XSim 门禁，再跑 Vivado/SDTGen
- 证据归档目录：`artifacts/hw-dsp/`（G1 `csynth/`、G2 `ip-export/`、G3 `verify/`、G4 `vivado/`、G5 `image/`、`board/`、`acceptance/`）；构建产物仍在被 ignore 的 `build/` 下

### 待办（G5，按阶段）

1. G5a：硬件 run 出 XSA 后，用 `esw-xsa-to-sdt` 的 `gen_sdt.sh <xsa> --custom-dts <audio-board.dtsi> --outdir build/sdt`（或 `sdtgen gen_sdt.tcl ... -user_dts <dtsi>`）生成带板级 PHY 节点的 SDT，并同步 `.github/workflows/build-hardware.yml` 的 SDT 步骤
2. G5b：在 EDF 环境（`esw-yocto-source-setup` 同一 shell）跑 `gen-machine-conf --hw-description <sdt> parse-sdt` 生成/更新 machine，记下公共 rootfs 与板级 boot 两个 machine 名（对应仓库变量 `AUDIO_BOARD_MACHINE`、`AUDIO_SDT_DIR` 等）
3. G5c：`bitbake -c compile audio-noded audio-dma` 验证 layer（`meta-audio`）在 EDF 2026.2 检出可用
4. G5d：`build-image.yml` 自托管 run 出 `.wic.xz` + `BOOT.BIN` + `SHA256SUMS`，`make download-image` 校验哈希
5. G5e–g：烧卡上板、串口/节点/网络核对、四类验收（证据存 `artifacts/hw-dsp/board/`、`artifacts/hw-dsp/acceptance/`）、CI 绿与 Release

## 约定

- 所有 worker 先读 `skill://zynq-edf-board-flow`、`skill://ax7z020` 及相关 HLS/Vivado skills。
- 只改自己 worktree 的文件；契约数值/寄存器/协议均不变。
- 每个阶段以实测报告数字为准，不口头声称通过。
- 参数（板 IP `192.168.7.2`、SSH 用户 `amd-edf`、runner 标签/变量）取仓库文档与 GitHub 变量，不写死机器路径；本机 Vitis/Vivado 路径用环境变量覆盖。
