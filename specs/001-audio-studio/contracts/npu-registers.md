# Contract: `audio_npu` AXI4-Lite Register Map & Model Spec

**Feature**: `001-audio-studio` | **Date**: 2027-01-02

## 1. 总线与基址

- 接口：AXI4-Lite slave，32-bit 数据，地址宽度 16 bit（占用 64 KB），基址 `0x4000_0000`；顶层另有 `output logic [3:0] led_n`（低有效）。
- 时钟/复位：`s_axi_aclk` = PS FCLK0 **100 MHz**；`s_axi_aresetn` 低有效。
- 无中断、无 DMA；除 `led_n[3:0]` 外无 PL 外部 IO。PS 端通过 `/dev/mem` mmap `0x4000_0000` 起 `0x2000` 字节，使用 32-bit atomic 读写。
- 支持完整 32-bit 写（忽略 WSTRB 或按全字写入；软件只发全字写）；`AWREADY/WREADY/ARREADY` 需符合 AXI 握手；未映射读返回 0，写忽略，BRESP/RRESP=OKAY。

## 2. 寄存器

| 偏移 | 名称 | 读写 | 位/说明 |
|---|---|---|---|
| `0x0000` | CTRL | W | bit0=start（写 1 启动，自动清 0，同时清 done）；bit1=soft_reset（清 FSM/输出/激活忙状态，ROM 不清）；bit2..31=保留写 0 |
| `0x0004` | STATUS | R | bit0=busy；bit1=done（推理完成置 1，直到下次 start/soft_reset）；其余 0 |
| `0x0008` | VERSION | R | `0x0001_0000`（v1.0） |
| `0x000C` | LEDS | R/W | bit0..3 = LED1..LED4 的逻辑亮灭（1=亮，0=灭）；reset 0；写入只保存低 4 位；读回返回 last-written 低 4 位。PL 输出 `led_n[3:0] = ~LEDS[3:0]`（低电平点亮）。 |
| `0x0100..0x08FF` | INPUT | W | 512 个 32-bit 字（2048 B）。第 0..489 字有效，承载 1960 B int8 输入特征，字节按小端：字 k 的 byte0..3 = feature[4k..4k+3]；其余忽略。写入可在 start 前任意时刻进行。 |
| `0x1000..0x102C` | OUTPUT | R | 11 个 int32 小端 logits（44 B，11 字）；在 done=1 时有效，直到下次 start/soft_reset。 |

软件流程：检查 VERSION == `0x0001_0000` 得到 `pl_ready`；写 INPUT 490 字；写 CTRL=1；轮询 STATUS.done（超时 50 ms）；读 OUTPUT 11 字；任意失败返回错误且不影响其它音频功能。LEDS 可在任意时刻写入（含 NPU 未推理时）。

## 2.1 板载 4 LED 状态指示

板载 LED1..LED4 接 PL Bank35、**低电平点亮**（高=灭），球位来自 AX7Z020 非 B 版板级表：

| 逻辑位 | 丝印 | FPGA 球位 | Bank | 点亮电平 |
|---|---|---|---|---|
| bit0 | LED1 | J14 | 35 | 0 |
| bit1 | LED2 | K14 | 35 | 0 |
| bit2 | LED3 | J18 | 35 | 0 |
| bit3 | LED4 | H18 | 35 | 0 |

XDC 约束（Bank35 默认 3.3 V；若改 Bank35 电压则同步改 IOSTANDARD）：

```tcl
set_property PACKAGE_PIN J14 [get_ports {led_n[0]}]
set_property PACKAGE_PIN K14 [get_ports {led_n[1]}]
set_property PACKAGE_PIN J18 [get_ports {led_n[2]}]
set_property PACKAGE_PIN H18 [get_ports {led_n[3]}]
set_property IOSTANDARD LVCMOS33 [get_ports {led_n[*]}]
```

4 位是独立状态位，组合共 16 种；板端 `audio-noded` 按以下映射写 LEDS（`bit3..bit0` = LED4..LED1）：

- bit0 流：`stream_active`（当前 session 正在收音频包）
- bit1 处理：`has_enabled_eq_stage || vocal_enable || denoise_active`（`denoise_active` 指 denoise 开关打开且噪声谱已学习）
- bit2 KWS：`kws_enable && kws_ready`（`kws_ready` = PL NPU 可用或 `--software-kws`）
- bit3 注意：`last_ack_error != 0`，或 `denoise_enable && !noise_ready`，或 `kws_enable && !kws_ready`；下一次成功的 CONFIG ACK 或成功的噪声学习/状态恢复时清除

完整 16 组合（`LED4 LED3 LED2 LED1`）：

| 位模式 | 状态 |
|---|---|
| 0000 | 空闲/无流，无处理、无 KWS、无告警 |
| 0001 | 流激活，bypass |
| 0010 | 无流，已配置处理（调试/过渡） |
| 0011 | 流 + 处理（EQ/人声/降噪） |
| 0100 | 无流，KWS 就绪 |
| 0101 | 流 + KWS |
| 0110 | 无流，处理 + KWS |
| 0111 | 流 + 处理 + KWS |
| 1000 | 空闲 + 告警 |
| 1001 | 流 bypass + 告警 |
| 1010 | 无流 + 处理 + 告警 |
| 1011 | 流 + 处理 + 告警 |
| 1100 | 无流 + KWS + 告警 |
| 1101 | 流 + KWS + 告警 |
| 1110 | 无流 + 处理 + KWS + 告警 |
| 1111 | 流 + 处理 + KWS + 告警 |

实现要求：`audio_npu_top` 顶层暴露 `output logic [3:0] led_n`；`led_n = ~LEDS[3:0]`；reset 后 `LEDS=0` 即所有 LED 灭；`LEDS` 写入立即生效，不需要等 NPU 推理。`/dev/mem` 不可用时 LED 无法控制（状态仅能在 daemon/log 中查看），需在 `pl_ready=0` 时如实报告。

## 3. 模型形状（固定，与 `models/kws/model.json` 一致）

- 输入：`H=40, W=49, C=1`，int8，值 `q = clamp(round((logmel-mean)/std/scale), -128,127)`（归一化与 scale 来自 `model.json`）。
- L1：Conv2D 3×3 stride1 valid，16 输出，ReLU，MaxPool2×2（→ 19×23×16）
- L2：Conv2D 3×3 stride1 valid，32 输出，ReLU，MaxPool2×2（→ 17×21×32 → 8×10×32）
- L3：Conv2D 3×3 stride1 valid，32 输出，ReLU（→ 6×8×32）
- GAP：对 6×8 每通道求平均，四舍五入到 int8：`avg = (sum*2731 + 65536) >> 17`，clamp 0..127（`ml/export_npu.py` 验证该近似与 `round(sum/48)` 对所有 0..127×48 组合一致）。
- FC：32→11，权重 int8（C_out 补到 16，padding 权重为 0），bias int32，不 requant，输出 int32 logits。11 个有效 logit 依次输出，padding 5 个不输出。

## 4. 权重/激活布局与内存文件

- 激活：HWC，C 连续；每像素每通道 1 字节 int8；Conv 输出经 requant+ReLU 后为 0..127；池化取 2×2 最大。
- Conv 权重顺序：`[kh][kw][C_in][C_out]`，`C_out` 最快；即 `index = (((kh*KW + kw)*C_in + ic)*C_out + oc)`；地址按 `kh,kw,ic,oc` 递增。L1：3×3×1×16=144；L2：3×3×16×32=4608；L3：3×3×32×32=9216。
- FC 权重顺序：`[C_in][C_out]`，`C_out` 最快（16，含 5 个 0 padding）：32×16=512；有效权重前 11 列，padding 0。
- `weights.mem`：32-bit 小端字，每字 4 个 int8（byte0=先出现的权重）；顺序 L1→L2→L3→FC。
- `bias.mem`：int32 字，顺序 L1(16)→L2(32)→L3(32)→FC(11)，共 91 字。
- `npu_params_pkg.sv`：由 `ml/export_npu.py` 生成并提交，含各层 qmul/shift/形状/地址基址与 `MODEL_VERSION`；RTL 不得手填这些常量。

## 5. 量化与 requant

- 权重对称 per-tensor：`s_w = max(|w|)/127`，`w_q = clamp(round(w/s_w), -127,127)`。
- 激活对称 per-tensor：`s_a = max(|a|)/127`（校准集统计），ReLU 层输出限制 0..127。
- bias int32：`b_q = round(b/(s_a_in * s_w))`。
- 累加：`acc = b_q + Σ(a_q * w_q)`（int32；8 lane 归约后仍 int32）。
- 层间 requant：`factor = s_a_in * s_w / s_a_out`；选 `shift` 使 `qmul = round(factor * 2^shift)` 在 `[16384,32767]`；`qmul` uint16，`shift` 0..31；`y = clamp((acc*qmul + (1<<(shift-1))) >> shift, 0, 127)`（算术右移，ReLU 后 clamp）。
- 3 层 conv 后均执行 requant+ReLU；MaxPool 在 requant+ReLU 之后；GAP 后 FC 不做 requant，输出 int32 logits。

## 6. 性能/资源/仿真门禁

- 8 MAC lane，100 MHz；总 MAC ≈ 2,345k；目标单次推理 ≤20 ms（理论 ~2.93 ms + 访存/FSM 开销）。
- 资源上限（Vivado 2026.2 实现后）：LUT ≤45k、FF ≤90k、BRAM ≤100/140、DSP ≤40/220；时序 WNS ≥0，无未约束内部端点。
- `hardware/sim/tb_audio_npu.sv`：通过 AXI-Lite 任务向 INPUT 写 `models/kws/test_vectors/vec_*.mem`，start、轮询 done、读 OUTPUT，与 `expected_*.mem` 的 11 个 int32 逐字比较；至少 3 组向量（随机、静音/低能量、真实语音）全部相等。
- 同一 3 组向量由 `internal/kws` Go 参考推理输出必须与 `expected_*.mem` 逐字相等；Python 导出器生成 expected。
- `models/kws/accuracy.json` 记录 float/int8 测试集 top-1；int8 门槛 ≥85%。
