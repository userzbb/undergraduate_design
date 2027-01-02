# Data Model & Wire Structures: Zynq Audio Studio

**Feature**: `001-audio-studio` | **Date**: 2027-01-02

所有多字节整数/浮点均为 **little-endian**。协议实现位于 `internal/protocol/`；本文件是实体与字段的定义来源。

> **2027-01-02 修订 B**：KWS/KWSResult/ModelSpec 实体不再使用；ASR 由 PC 本地服务完成，板端通过 `ASR_RESULT`（type 11，1024 B，`result_seq/window_start_ms/window_end_ms/text_len/status/flags/language[8]/text[1000]`）回传 UTF-8 字幕；`Config.flags` bit2=`ASR`；`Status.flags` bit3=`asr_ready`、bit7=`asr_active`；ACK status 6=`ASR service unavailable`。PL 实体改为 `audio_ctrl`（ID/VERSION/LEDS），完整定义见 `contracts/npu-registers.md`。

## 1. 会话与流

### AudioStream
| 字段 | 类型 | 说明 |
|---|---|---|
| `session` | uint32 | PC 每次 Start 随机生成的非零会话号；板端新 session 重置重排/输出序号/DSP/噪声谱/KWS 缓冲 |
| `sample_rate` | const 48000 | 传输固定采样率 |
| `channels` | const 2 | 立体声 |
| `sample_format` | const S16LE | 16-bit 有符号小端 |
| `frames_per_block` | const 240 | 5 ms |
| `block_bytes` | const 960 | 240 × 2 × 2 |

### AudioBlock
| 字段 | 类型 | 说明 |
|---|---|---|
| `header` | Header (32 B) | type=1 或 2，seq 从 0 递增 |
| `payload` | [960]byte | 交织 L,R S16LE |

## 2. 协议包头

### Header（32 字节）
| 偏移 | 类型 | 字段 | 取值/说明 |
|---|---|---|---|
| 0 | [4]byte | `magic` | `"ZAS1"` |
| 4 | uint8 | `type` | 1..10，见 PacketType |
| 5 | uint8 | `flags` | 0（保留） |
| 6 | uint16 | `header_len` | 32 |
| 8 | uint32 | `session` | 会话号，非零 |
| 12 | uint32 | `seq` | 含义随类型（音频/配置/ping） |
| 16 | uint32 | `timestamp_ms` | 发送端单调毫秒 |
| 20 | uint32 | `payload_len` | 载荷长度 |
| 24 | uint32 | `reserved0` | 0 |
| 28 | uint32 | `reserved1` | 0 |

### PacketType
`1 AUDIO_PC2BOARD`, `2 AUDIO_BOARD2PC`, `3 CONFIG`, `4 ACK`, `5 STATUS`, `6 SPECTRUM`, `7 KWS_RESULT`, `8 CONTROL`, `9 PING`, `10 PONG`。

### 包长
| Type | 载荷 | 总长 |
|---|---|---|
| 1/2 | 960 | 992 |
| 3 | 128 | 160 |
| 4 | 8 | 40 |
| 5 | 64 | 96 |
| 6 | 1032 | 1064 |
| 7 | 24 | 56 |
| 8 | 4 | 36 |
| 9/10 | 8 | 40 |

## 3. 配置

### StreamConfig（CONFIG 载荷 128 B）
| 偏移 | 类型 | 字段 | 校验/说明 |
|---|---|---|---|
| 0 | uint16 | `version` | ==1 |
| 2 | uint8 | `flags` | bit0 vocal, bit1 denoise, bit2 kws |
| 3 | uint8 | `eq_stages` | 0..6 |
| 4 | uint8 | `denoise_strength` | 0..100 |
| 5 | uint8 | `noise_learn` | 1=触发 1 s 噪声学习脉冲 |
| 6 | [2]byte | `reserved` | 0 |
| 8 | [6]Stage | `stages` | 每项 20 B，只用前 `eq_stages` 项 |

### Stage（20 B）
| 偏移 | 类型 | 字段 | 校验 |
|---|---|---|---|
| 0 | uint8 | `enabled` | 0/1 |
| 1 | uint8 | `type` | 0=LP,1=HP,2=BP,3=PEQ,4=LowShelf,5=HighShelf |
| 2 | uint16 | `reserved` | 0 |
| 4 | float32 | `fc_hz` | 20..20000（有限数） |
| 8 | float32 | `q` | 0.1..20（有限数） |
| 12 | float32 | `gain_db` | -24..24（有限数；LP/HP/BP 忽略） |
| 16 | float32 | `reserved2` | 0 |

### ConfigPreset（PC 内置）
| 名称 | stages |
|---|---|
| Bypass | 0 |
| 低通 1 kHz | LP 1000 Hz Q0.707 |
| 高通 200 Hz | HP 200 Hz Q0.707 |
| 电话带宽 | HP 300 Hz Q0.707 + LP 3400 Hz Q0.707 |
| 低音增强 | LowShelf 120 Hz +6 dB Q0.707 |
| 人声增强 | HP 80 Hz Q0.707 + PEQ 2500 Hz +4 dB Q1.0 |
| 自定义 | 0..6 任意合法 Stage |

### Ack（8 B）
| 偏移 | 字段 |
|---|---|
| 0 | uint16 `version` (=1) |
| 2 | uint8 `ref_type`（3=CONFIG，8=CONTROL） |
| 3 | uint8 `status`（0 成功；1 版本错，2 阶段数错，3 参数错，4 无活动流，5 无噪声谱，6 NPU 未就绪） |
| 4 | uint32 `ref_seq`（对应请求 header.seq） |

### Control（4 B）
`uint8 cmd (1 START,2 STOP,3 RESET_DSP); uint8 reserved[3]`。

## 4. 遥测

### StatusSnapshot（64 B）
| 偏移 | 类型 | 字段 |
|---|---|---|
| 0 | uint32 | `uptime_ms` |
| 4 | uint32 | `session` |
| 8 | uint32 | `rx_audio_packets` |
| 12 | uint32 | `rx_lost` |
| 16 | uint32 | `rx_reordered` |
| 20 | uint32 | `tx_audio_packets` |
| 24 | uint32 | `tx_dropped` |
| 28 | uint32 | `processing_us_avg` |
| 32 | uint32 | `processing_us_max` |
| 36 | uint32 | `clipped_samples` |
| 40 | uint32 | `flags`（见下） |
| 44 | uint32 | `config_seq` |
| 48 | uint32 | `model_version` |
| 52 | [3]uint32 | `reserved` |

`flags`：bit0 `pl_ready`，bit1 `noise_ready`，bit2 `noise_learning`，bit3 `kws_ready`，bit4 `stream_active`，bit5 `denoise_active`，bit6 `vocal_active`，bit7 `kws_active`。

### SpectrumFrame（1032 B）
| 偏移 | 类型 | 字段 | 说明 |
|---|---|---|---|
| 0 | uint32 | `sample_index` | 输出端每声道已处理帧数 |
| 4 | uint16 | `bins` | 512 |
| 6 | uint16 | `reserved` | 0 |
| 8 | [512]uint16 | `magnitude` | 0..65535 线性幅度，bin k = k×23.4375 Hz |

### KwsResult（24 B）
| 偏移 | 类型 | 字段 | 说明 |
|---|---|---|---|
| 0 | uint32 | `sample_index` | 输入流每声道已处理帧数 |
| 4 | uint8 | `label` | 0..10（0..9 关键词，10=unknown） |
| 5 | uint8 | `confidence_pct` | 0..100 |
| 6 | uint8 | `vad` | 0/1 |
| 7 | uint8 | `reserved` | 0 |
| 8 | [11]uint8 | `probabilities` | 0..100，约等于 100 |
| 19 | [5]byte | `reserved2` | 0 |

### Ping / Pong（8 B）
- Ping payload：`uint32 client_ms`；header.seq 为 ping 序号。
- Pong payload：`uint32 client_ms`，`uint32 board_ms`；header.seq 回显。

## 5. KWS 模型实体

### ModelSpec（`models/kws/model.json`）
| 字段 | 类型 | 说明 |
|---|---|---|
| `version` | uint32 | 模型版本（与 STATUS.model_version 对应） |
| `sample_rate` | int | 16000 |
| `window_ms` / `hop_ms` | int | 25 / 20 |
| `n_mels` | int | 40 |
| `frames` | int | 49 |
| `labels` | string[11] | `yes,no,up,down,left,right,on,off,stop,go,unknown` |
| `input` | object | 归一化 `mean`、`std`、量化 `scale` |
| `layers` | LayerSpec[5] | L1,L2,L3,GAP,FC，含形状/qmul/shift/权重文件 |
| `accuracy` | object | `float`、`int8` 测试集 top-1 |

### LayerSpec
`name`、`type`（conv2d/pool/relu/gap/fc）、`in_shape` `[H,W,C]`、`out_shape`、`kernel`、`stride`、`weights_file`、`bias_file`、`qmul`（uint16）、`shift`（uint8）、`output_scale`（float32，供参考/导出）。

### NpuRom
- `models/kws/weights.mem`：32-bit 字，4 个 int8 小端，顺序：L1 权重、L2 权重、L3 权重、FC 权重（FC 的 C_out 补到 16）。
- `models/kws/bias.mem`：int32，顺序 L1(16)、L2(32)、L3(32)、FC(11)。
- `hardware/rtl/npu/npu_params_pkg.sv`：由 `ml/export_npu.py` 从 `model.json` 生成的 localparam（地址基址、形状、qmul、shift）。

## 6. 板端与镜像实体

### BoardImage
| 字段 | 说明 |
|---|---|
| `xsa` | `audio_routed.xsa`（含 bitstream） |
| `boot_bin` | `BOOT.BIN`（FSBL + bitstream + U-Boot + DTB） |
| `wic_xz` | 新 EDF rootfs 镜像（含 `audio-noded` 服务/网络/SSH） |
| `sha256sums` | 上述产物的 SHA256 |

### RuntimeState（板端内存）
- `session`、`stream_active`、`config`、`config_seq`、`noise_psd[2][257]`、`noise_ready`、`noise_learning_remaining`、`biquad_states[6][2]`、`stft_overlap[2][512]`、`kws_ring_48k`、`vad_state`、`npu`、`counters`、`processing_us` 滚动窗口。

## 7. 状态转换

- `Idle → Streaming`：CONTROL START 或收到首个新 session 音频包；重置状态。
- `Streaming → Idle`：CONTROL STOP 或超时（10 s 无音频包）；停止输出/清空重排缓冲。
- `CONFIG`：校验通过才更新 `config`/`config_seq` 并发 ACK；否则 ACK 错误码且保留旧配置。
- `noise_learn`：仅在 Streaming 中允许；置 `noise_learning` 1 s，完成后 `noise_ready` 置位；若中途停止则丢弃。
- `KWS`：仅当 `kws_enable` 且 (`pl_ready` 或 `--software-kws`) 时启用；否则 CONFIG 返错 6。
