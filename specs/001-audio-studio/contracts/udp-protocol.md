# Contract: UDP `ZAS1` Protocol v1

**Feature**: `001-audio-studio` | **Date**: 2027-01-02

所有整数/浮点为 little-endian；代码实现 `internal/protocol`，测试 `internal/protocol/protocol_test.go`。本文件与 `data-model.md` 冲突时以本文件为准。

## 1. 传输与端口

- 板端 `audio-noded` 监听 UDP **9100**。
- PC 客户端绑定 UDP **9101**（可配置），目标缺省 `192.168.7.2:9100`。
- 板端把回包发到最近一次通过基本校验的包的源 IP:端口；在收到有效包前不发流/状态。
- 最大总包长 1064 B（SPECTRUM；ASR_RESULT 为 1056 B），全部 `< 1472 B` MTU 载荷。

## 2. Header（32 B）

| Offset | Type | Field | Value |
|---|---|---|---|
| 0 | char[4] | magic | `ZAS1` |
| 4 | u8 | type | 1..6, 8..11（7 保留） |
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
`flags`: bit0 vocal, bit1 denoise, bit2 asr（ASR 字幕开关）, bit3 asr_vocal_source（ASR 可选使用人声提取后的音频；默认 0=raw，与人声提取功能独立）, bit4 hw_accel（请求板端可编程逻辑 PL 硬件加速 DSP；默认 0=处理器处理，板端不可用/失败自动回退处理器，旧板端忽略该位；客户端总开关在“系统 → 硬件加速”页）。
`Stage`（20 B）：`u8 enabled; u8 type; u16 reserved; f32 fc_hz; f32 q; f32 gain_db; f32 reserved2`。
校验：version==1；flags 只允许 0..31；eq_stages ≤ 6；启用 stage 的 type 0..5；fc 20..20000 且 finite；q 0.1..20 且 finite；gain -24..24 且 finite。
`header.seq` 为配置请求序号；PC 等对应 ACK，50 ms 重发，最多 3 次（重发复用同一 `seq` 与 payload）。
板端对相同 `(session, seq, payload)` 的 CONFIG 重发只重放首次的 ACK（同 status），不重复应用配置、不重复触发 `noise_learn`；新 `seq` 视为新请求。同一 CONFIG 携带 `noise_learn=1` 时每次新请求都会重新开始 375 帧噪声学习（一次性触发语义）。

### 3.3 ACK = 4（8 B）
`u16 version(=1); u8 ref_type; u8 status; u32 ref_seq`。
`ref_type`：3=CONFIG，8=CONTROL（其它保留）。
`status`：0 OK；1 版本错；2 阶段数错；3 参数错；4 当前无活动流；5 无噪声谱；6 ASR 服务不可用（未配置 `--asr-url` 或不可达）。
失败时保持旧配置；PC 根据错误码显示中文提示（0 表示成功）。

### 3.4 CONTROL = 8（4 B）
`u8 cmd; u8 reserved[3]`：1=START，2=STOP，3=RESET_DSP。PC 连发 3 次（间隔 50 ms，每次新 `seq`）；板端实现幂等，并回 ACK（`ref_type=8`，`ref_seq=header.seq`）。
- START：总是成功；同会话且流已活动时是幂等 no-op（不重置会话/输出序号/DSP，避免 3 次重发打断已开始的流）；新会话或流未活动时重置会话/输出序号/DSP。
- STOP：无活动流时也返回 0，重复 STOP 为 no-op。
- RESET_DSP：无活动流时返回 4；活动流时重置 DSP（含软复位清零已学噪声谱），此后到下一个音频块被处理前（且无新 CONFIG/会话变化）的重复 RESET_DSP 视为同一重发突发，仅回 ACK。

### 3.5 STATUS = 5（64 B，板→PC，200 ms）
见 `data-model.md` §4。`flags` 位定义固定：bit0 pl_ready、bit1 noise_ready、bit2 noise_learning、bit3 asr_ready、bit4 stream_active、bit5 denoise_active、bit6 vocal_active、bit7 asr_active、bit8 hw_ready（板端 PL 硬件 DSP 就绪）、bit9 hw_active（当前实际由硬件 DSP 处理）。旧板端不置 bit8/9，客户端按 CPU 回退处理。

### 3.6 SPECTRUM = 6（1032 B，板→PC，50 ms）
`u32 sample_index; u16 bins(=512); u16 reserved; u16 magnitude[512]`。
- 输入：最终输出单声道 `(L+R)/2` 最近 1024 样本；Hann 窗；1024 点 FFT；幅度 = `sqrt(re²+im²)/(1024/2)` 归一化并乘 65535，截断到 [0,65535]。
- bin k 中心频率 = `k * 48000/1024 = k*46.875 Hz`，k=0..511（0..23953 Hz ≈ 0..24 kHz）。

### 3.7 ASR_RESULT = 11（1024 B，板→PC，ASR 窗口结果）

| 偏移 | 类型 | 字段 | 说明 |
|---|---|---|---|
| 0 | u32 | `result_seq` | 每次结果递增（每会话从 0 开始） |
| 4 | u32 | `window_start_ms` | 音频窗口起点（流时间毫秒） |
| 8 | u32 | `window_end_ms` | 音频窗口终点 |
| 12 | u16 | `text_len` | UTF-8 文本字节数，0..1000 |
| 14 | u8 | `status` | 0=OK，1=ASR 错误/超时，2=空结果 |
| 15 | u8 | `flags` | bit0=final；其余保留 0 |
| 16 | u8[8] | `language` | ASCII，如 `"zh"`、`"en"`、`"unknown"`，零填充 |
| 24 | u8[1000] | `text` | UTF-8 歌词/字幕文本，零填充；`text_len` 指定有效字节数 |

type 7 保留（原 KWS 结果已移除）。ASR 服务契约见 `contracts/pl-registers.md` §4：板端每 2 s 发送最近 10 s 窗口（48 kHz S16LE，重叠 8 s）到 PC 本地 `POST /v1/transcribe`，支持中文/英文（`language=auto|zh|en`）。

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

- CONFIG：`seq` 递增；未 ACK 每 50 ms 重发同一 `seq`+payload 最多 3 次，板端重放 ACK 不重复应用；ACK 失败则 UI 显示错误码，保持上次生效配置。
- CONTROL：连发 3 次（每次新 `seq`）；START/STOP/RESET_DSP 幂等（RESET_DSP 重发突发合并为一次重置）。
- 音频：不重传；丢失补静音并计数。
- 状态/频谱/ASR_RESULT/PONG：不重传，下一周期覆盖。
- PC 1 s 未收到任何 PONG/STATUS 视为板子无响应，停止发送/播放并提示。

## 6. 兼容性规则

- type 1..6,8..11、header_len=32、magic `ZAS1`、STAGE 类型枚举与 `flags` 位是 v1 契约；任何变更需升 major（`ZAS2`）并更新客户端/板端/测试。
- 额外字段只能通过保留字段扩展且旧端必须忽略；当前 v1 不使用保留字段。
