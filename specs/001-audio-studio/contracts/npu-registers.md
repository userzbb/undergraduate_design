# Contract: `audio_ctrl` AXI4-Lite Register Map & 4-LED Status

**Feature**: `001-audio-studio` | **Date**: 2027-01-02

架构修订（用户选择 B）：语音识别由 **PC 本地 ASR 服务**完成，板端 `audio-noded` 通过 HTTP/WS 调用并把结果送回客户端；PL 不再实现 KWS CNN/NPU。PL 只保留一个最小 AXI4-Lite 状态/控制块 `audio_ctrl`，用于 4 个板载 LED 和版本标识。

## 1. 总线与基址

- 接口：AXI4-Lite slave，32-bit 数据，地址宽度 16 bit（占用 64 KB），基址 `0x4000_0000`。
- 时钟/复位：`s_axi_aclk` = PS FCLK0 **100 MHz**；`s_axi_aresetn` 低有效。
- 顶层输出：`output logic [3:0] led_n`（低有效，接板载 LED1..LED4）。
- 无中断、无 DMA；除 `led_n[3:0]` 外无 PL 外部 IO。PS 端通过 `/dev/mem` mmap `0x4000_0000` 起 `0x2000` 字节，使用 32-bit atomic 读写。
- 未映射读返回 0，写忽略，BRESP/RRESP=OKAY；AWREADY/WREADY/ARREADY 符合 AXI 握手。

## 2. 寄存器

| 偏移 | 名称 | 读写 | 位/说明 |
|---|---|---|---|
| `0x0000` | ID | R | `0x41554449`（ASCII "AUDI"，固定标识） |
| `0x0004` | STATUS | R | 保留读 0（本块无 FSM） |
| `0x0008` | VERSION | R | `0x0001_0000`（v1.0） |
| `0x000C` | LEDS | R/W | bit0..3 = LED1..LED4 逻辑亮灭（1=亮，0=灭）；reset 0；写入只保存低 4 位；读回 last-written 低 4 位；写后立即生效 |

软件流程：读 VERSION == `0x0001_0000` 得到 `pl_ready`；写 LEDS 更新状态；任意失败则 `pl_ready=0`（LED 不可控，日志如实报告，不影响音频流/DSP）。

## 3. 板载 4 LED 状态指示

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

4 位为独立状态位，组合共 16 种；板端 `audio-noded` 按以下映射写 LEDS（`bit3..bit0` = LED4..LED1）：

- **bit0 流**：`stream_active`（当前 session 正在收音频包）
- **bit1 处理**：`has_enabled_eq_stage || vocal_enable || denoise_active`（`denoise_active` 指降噪开关打开且噪声谱已学习）
- **bit2 ASR**：`asr_enable && asr_ready`（`asr_ready` 指 `--asr-url` 已配置且最近没有不可恢复的 ASR 错误；尚未请求也显示就绪）
- **bit3 注意**：`last_config_error != 0`，或 `denoise_enable && !noise_ready`，或 `asr_enable && !asr_ready`，或最近一次 ASR 请求失败/超时；下一次成功 CONFIG ACK / 成功 ASR 结果/恢复状态时清除

完整 16 组合（`LED4 LED3 LED2 LED1`）：

| 位模式 | 状态 |
|---|---|
| 0000 | 空闲/无流，无处理、无 ASR、无告警 |
| 0001 | 流激活，bypass |
| 0010 | 无流，已配置处理（调试/过渡） |
| 0011 | 流 + 处理（EQ/人声/降噪） |
| 0100 | 无流，ASR 就绪 |
| 0101 | 流 + ASR |
| 0110 | 无流，处理 + ASR |
| 0111 | 流 + 处理 + ASR |
| 1000 | 空闲 + 告警 |
| 1001 | 流 bypass + 告警 |
| 1010 | 无流 + 处理 + 告警 |
| 1011 | 流 + 处理 + 告警 |
| 1100 | 无流 + ASR + 告警 |
| 1101 | 流 + ASR + 告警 |
| 1110 | 无流 + 处理 + ASR + 告警 |
| 1111 | 流 + 处理 + ASR + 告警 |

实现要求：`audio_ctrl_top` 顶层暴露 `output logic [3:0] led_n`；`led_n = ~LEDS[3:0]`；reset 后 `LEDS=0` 即所有 LED 灭；`LEDS` 写入立即生效；不包含 KWS/NPU 逻辑。

## 4. 板端 ASR 客户端（B 架构）

- 板端 `audio-noded` 新增 `--asr-url`（默认空；PC 直连时例如 `http://192.168.7.1:8765`）；`--asr-language` 默认 `auto`，可选 `zh` / `en`。
- CONFIG `flags` bit2 = `ASR_ENABLE`，bit3 = `ASR_VOCAL_SOURCE`；启用 ASR 但 `--asr-url` 空 → ACK 错误码 6（ASR service unavailable）。
- **两个功能独立，人声提取送识别是可选（推荐开启用于歌曲）**：人声提取（`VocalEnabled`）用于播放/频谱；语音识别（`ASREnabled`）可单独开启，默认 ASR source = **原始输入**（raw），不依赖人声提取。CONFIG `flags` bit3 = `ASR_VOCAL_SOURCE`；仅当该位=1 时，ASR 使用人声提取/降噪后的音频（ASR tap；若此时 `VocalEnabled=0`，内部仍需计算人声 STFT，但不改变播放输出）。
- ASR tap 规则：`ASR_VOCAL_SOURCE=1` 时取人声提取（若启用，或仅为 ASR 计算）+ 降噪（若启用）后的音频，位于 biquad EQ 之前；`ASR_VOCAL_SOURCE=0` 时取原始输入。对 ASR tap 维护环形缓冲；每 2 s 取最近 10 s 的 48 kHz 窗口（重叠 8 s；人声提取有效时为单声道，否则立体声）作为窗口，POST 到 `${asr-url}/v1/transcribe?start_ms=<窗口起点毫秒>&window_ms=10000&rate=48000&channels=<1|2>&language=<auto|zh|en>`，Body 为对应 S16LE 字节；请求超时 30 s。
- ASR 服务返回 JSON（UTF-8）：`{"status":0,"text":"...","language":"zh|en|...", "window_start_ms":..., "window_end_ms":...}`；`status` 0 成功，非 0 失败（错误文本可放在 `text` 或 `error`）。
- 板端把结果打包为 `ASR_RESULT`（UDP type 11，1024 B payload）发给 PC；`result_seq` 每次递增；`window_start_ms/window_end_ms` 为流时间；`language` 8 字节 ASCII（`zh`/`en`/`unknown`）；`status` 0=OK、1=错误/超时、2=空结果；`flags` bit0=final；`text` 为 UTF-8（最多 1000 字节，中文按 UTF-8 字节计，截断不得切断多字节字符）。
- **中英文支持**：服务端默认自动检测中/英文（Whisper 多语言模型），也可由板端 `--asr-language zh|en` 强制；界面/协议 `language` 显示 `zh`/`en`；测试必须覆盖中文和英文样例（可用服务端 mock 或真实 Whisper tiny/small 冒烟）。
- **效果增强**：板端中置掩蔽对居中主唱有效，但伴奏残留/宽声场时识别会下降；PC ASR 服务可选集成 Demucs 人声分离作为后续增强（不在 v1 强制，避免额外模型/延迟），但 ASR tap 必须优先使用板端人声提取结果。
- 若 ASR 请求失败/超时：发送 `ASR_RESULT` status=1（text 可含简短中文错误），设置 ATTN 位；不影响音频回传/DSP；下次成功清除 ATTN。
- 板端不运行 Python/Whisper；PC 上运行 `asr/` 本地服务（`faster-whisper`，模型可配置，建议 GPU 用 `medium`/`large-v3`，CPU 用 `small`/`base`）。

## 5. 修订说明

原 KWS CNN/NPU 方案（int8 10 词、权重 ROM、INPUT/OUTPUT 寄存器）**不在本修订范围内**；相关文件/模型不再作为交付要求。`audio_ctrl` 替代原 `audio_npu` 的 LED/版本控制功能，PL 资源/时序目标相应更容易满足（仅 LED 控制器，无 BRAM/DSP 压力）。
