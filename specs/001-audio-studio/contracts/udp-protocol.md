# Contract: UDP `ZAS1` Protocol v1

**Feature**: `001-audio-studio` | **Date**: 2027-01-02

所有整数/浮点为 little-endian；代码实现 `internal/protocol`，测试 `internal/protocol/protocol_test.go`。本文件与 `data-model.md` 冲突时以本文件为准。

## 1. 传输与端口

- 板端 `audio-noded` 监听 UDP **9100**。
- PC 客户端绑定 UDP **9101**（可配置），目标缺省 `192.168.7.2:9100`。
- 板端把回包发到最近一次通过基本校验的包的源 IP:端口；在收到有效包前不发流/状态。
- 最大总包长 1064 B（SPECTRUM），全部 `< 1472 B` MTU 载荷。

## 2. Header（32 B）

| Offset | Type | Field | Value |
|---|---|---|---|
| 0 | char[4] | magic | `ZAS1` |
| 4 | u8 | type | 1..10 |
| 5 | u8 | flags | 0 |
| 6 | u16 | header_len | 32 |
| 8 | u32 | session | 非零会话号 |
| 12 | u32 | seq | 见各包 |
| 16 | u32 | timestamp_ms | 发送端单调毫秒 |
| 20 | u32 | payload_len | 载荷长度 |
| 24 | u32 | reserved0 | 0 |
| 28 | u32 | reserved1 | 0 |

接收规则：magic/version/header_len/ payload_len 与预期不符则丢弃并计数（当前实现可仅在测试/状态中记录）；未知 type 忽略；session 不匹配的流包丢弃；non-audio 包也必须匹配当前 session。

## 3. 类型与载荷

### 3.1 AUDIO_PC2BOARD = 1 / AUDIO_BOARD2PC = 2
- payload = 960 B：240 帧，每帧 L,R 各 int16 LE。
- PC→board `seq` 从 0 连续递增；board→PC `seq` 从 0 连续递增。
- 板端输入重排窗口 3 包（15 ms）；收到 `seq < expected` 丢弃/重复计数；缺口超过窗口或超时（15 ms）以静音补齐并 `rx_lost++`。
- PC 抖动缓冲 6 包（30 ms），启动前先缓冲 6 包或最长等 80 ms；晚于 60 ms 的包丢弃；缺口补静音并计数。

### 3.2 CONFIG = 3（128 B）
`u16 version(=1); u8 flags; u8 eq_stages; u8 denoise_strength; u8 noise_learn; u8 reserved[2]; Stage stages[6]`（总 8 + 120 = 128）。
`flags`: bit0 vocal, bit1 denoise, bit2 kws。
`Stage`（20 B）：`u8 enabled; u8 type; u16 reserved; f32 fc_hz; f32 q; f32 gain_db; f32 reserved2`。
校验：version==1；flags 只允许 0..7；eq_stages ≤ 6；启用 stage 的 type 0..5；fc 20..20000 且 finite；q 0.1..20 且 finite；gain -24..24 且 finite。
`header.seq` 为配置请求序号；PC 等对应 ACK，50 ms 重发，最多 3 次。

### 3.3 ACK = 4（8 B）
`u16 version(=1); u8 ref_type; u8 status; u32 ref_seq`。
`ref_type`：3=CONFIG，8=CONTROL（其它保留）。
`status`：0 OK；1 版本错；2 阶段数错；3 参数错；4 当前无活动流；5 无噪声谱；6 NPU 未就绪。
失败时保持旧配置；PC 根据错误码显示中文提示（0 表示成功）。

### 3.4 CONTROL = 8（4 B）
`u8 cmd; u8 reserved[3]`：1=START，2=STOP，3=RESET_DSP。PC 连发 3 次（间隔 50 ms）；板端实现幂等，并回 ACK（`ref_type=8`，`ref_seq=header.seq`；无活动流时 STOP 也返回 0，START 总是成功并重置会话/输出序号/DSP）。

### 3.5 STATUS = 5（64 B，板→PC，200 ms）
见 `data-model.md` §4。`flags` 位定义固定：bit0 pl_ready、bit1 noise_ready、bit2 noise_learning、bit3 kws_ready、bit4 stream_active、bit5 denoise_active、bit6 vocal_active、bit7 kws_active。

### 3.6 SPECTRUM = 6（1032 B，板→PC，50 ms）
`u32 sample_index; u16 bins(=512); u16 reserved; u16 magnitude[512]`。
- 输入：最终输出单声道 `(L+R)/2` 最近 1024 样本；Hann 窗；1024 点 FFT；幅度 = `sqrt(re²+im²)/(1024/2)` 归一化并乘 65535，截断到 [0,65535]。
- bin k 中心频率 = `k * 48000/1024 = k*23.4375 Hz`，k=0..511（0..12000 Hz）。

### 3.7 KWS_RESULT = 7（24 B，KWS 启用时每 200 ms）
`u32 sample_index; u8 label; u8 confidence_pct; u8 vad; u8 reserved; u8 probabilities[11]; u8 reserved2[5]`。
标签顺序：0 yes,1 no,2 up,3 down,4 left,5 right,6 on,7 off,8 stop,9 go,10 unknown。
`confidence_pct = probabilities[label]`；`probabilities` 由 int32 logits softmax 后四舍五入到 0..100（每项独立四舍五入，不强制和精确 100）。

### 3.8 PING = 9 / PONG = 10（各 8 B）
PING：`u32 client_ms`；`header.seq` 为 ping 序号。PONG：`u32 client_ms; u32 board_ms`，`header.seq` 回显；`client_ms` 原样返回，PC 用当前单调毫秒减 `client_ms` 得到 RTT。

## 4. 预设（PC 内置，作为 CONFIG 的 Stage[]）

| ID | 名称 | Stage[] |
|---|---|---|
| `bypass` | Bypass | 0 级 |
| `lowpass_1k` | 低通 1 kHz | LP fc=1000 q=0.70710678 gain=0 |
| `highpass_200` | 高通 200 Hz | HP fc=200 q=0.70710678 gain=0 |
| `telephone` | 电话带宽 | HP 300 q=0.70710678；LP 3400 q=0.70710678 |
| `bass_boost` | 低音增强 | LowShelf 120 q=0.70710678 gain=+6 |
| `vocal_presence` | 人声增强 | HP 80 q=0.70710678；PEQ 2500 q=1.0 gain=+4 |
| `custom` | 自定义 | 由 UI 编辑 0..6 级 |

## 5. 错误与重试

- CONFIG：`seq` 递增；未 ACK 每 50 ms 重发最多 3 次；ACK 失败则 UI 显示错误码，保持上次生效配置。
- CONTROL：连发 3 次；START/STOP 幂等。
- 音频：不重传；丢失补静音并计数。
- 状态/频谱/KWS/PONG：不重传，下一周期覆盖。
- PC 1 s 未收到任何 PONG/STATUS 视为板子无响应，停止发送/播放并提示。

## 6. 兼容性规则

- type 1..10、header_len=32、magic `ZAS1`、标签顺序、STAGE 类型枚举与 `flags` 位是 v1 契约；任何变更需升 major（`ZAS2`）并更新客户端/板端/测试。
- 额外字段只能通过保留字段扩展且旧端必须忽略；当前 v1 不使用保留字段。
