# Feature Specification: Zynq Audio Studio

**Feature Branch**: `001-audio-studio`

**Created**: 2027-01-02

**Status**: Draft

**Input**: User description: "做一个很全面的音频系统：Win11 exe 客户端按按钮选择音频文件，经网线实时传给 Zynq AX7Z020 板子处理并回传播放；支持人声提取（纯清唱）、多个滤波/EQ 方案切换、降噪、实时频谱、语音识别；客户端有多个界面，板子上有对应功能；用 Go 写客户端与板端程序；新分支全新项目，最终替代旧仓库项目。"

> **2027-01-02 架构修订（用户选择 B，优先于下文旧 KWS/PL NPU 条目）**：语音识别改为 **PC 本地 ASR 服务**（`asr/`，多语言 Whisper 兼容引擎，**必须支持中文和英文**，自动检测或 `zh`/`en` 强制）；板端 `audio-noded` 通过 HTTP `POST /v1/transcribe` 调用 PC 服务（`--asr-url`），结果用 `ASR_RESULT`（UDP type 11，UTF-8，`language`=`zh`/`en`）回传客户端；客户端“语音关键词”页面改为“歌词/字幕”页面，支持 WAV/MP3/FLAC/OGG/AAC/M4A（PC 端 ffmpeg 解码）。PL 不再实现 KWS CNN/NPU，只保留 4 LED 状态/版本控制器 `audio_ctrl`（AXI-Lite `0x4000_0000`，`LEDS` 0x000C；bit2 表示 ASR 就绪）。旧的 10 词 KWS/PL NPU/权重/训练要求失效；对应任务由 `tasks.md` Phase 9 替换。

## User Scenarios & Testing

### User Story 1 - 实时流播放与滤波/EQ (Priority: P1)

用户在 Windows 11 上打开 `audio-link.exe`，选择本地 WAV/MP3，输入板子地址并开始播放。客户端把音频按小块经 UDP 发给板子，板子处理后回传，客户端实时播放处理后的声音；用户可以在界面上切换低通、高通、电话带宽、低音增强、人声增强或自定义多级 EQ，并立即听到变化。

**Why this priority**: 这是整个系统的主链路，也是所有其他音频功能（人声、降噪、频谱、KWS）的承载平台；单独完成即可交付一个可演示的实时音频处理器。

**Independent Test**: 用 48 kHz 立体声测试 WAV 直连板子（或本地回环服务），在无处理/低通/高通/PEQ 之间切换，记录 UART/UDP 计数并分析输出音频频谱；同时确认 PC 能播放回传音频。

**Acceptance Scenarios**:

1. **Given** 板子与 PC 直连且 `audio-noded` 运行，**When** 用户在客户端选择 30 s WAV 并点击播放，**Then** 客户端显示连接/RTT/流计数，板子回传音频被连续播放且无欠载。
2. **Given** 音频正在播放，**When** 用户切换到“低通 1 kHz”预设，**Then** 配置 ACK 成功，10 kHz 测试分量相对输入衰减 ≥30 dB，且其他界面状态保持。
 3. **Given** 用户处于“自定义”页面，**When** 添加不超过 6 级滤波器并修改 fc/Q/gain，**Then** 参数校验通过并实时生效；非法参数被拒绝且旧配置继续播放。
4. **Given** 板子运行且 4 个 LED 接在 PL Bank35，**When** 流/处理/KWS/告警状态变化，**Then** 4 个 LED 按 `contracts/npu-registers.md` 的 16 组合位掩码（`LED4..LED1` = bit3..bit0，低电平点亮）显示当前状态。

### User Story 2 - 人声提取、降噪与实时频谱 (Priority: P2)

用户在播放立体声歌曲时点击“提取人声”，听到居中的主唱被保留、伴奏被抑制；在噪声场景下先点击“学习噪声”1 s，再开启降噪并调节强度；同时“实时频谱”页面以 20 Hz 刷新显示处理后的频谱与峰值频率。

**Why this priority**: 这三个功能是音频处理的主要卖点，共用板端 STFT 基础设施，完成后即可展示明显听感与可视化效果。

**Independent Test**: 用合成的居中 1 kHz + 侧向 5 kHz 立体声测试文件验证人声掩蔽；用平稳白噪声 + 1 kHz 音调验证降噪 SNR 提升；用 1 kHz 正弦验证频谱峰值 bin；再在真实歌曲上做听感演示。

**Acceptance Scenarios**:

1. **Given** 立体声测试源，**When** 开启人声提取，**Then** 居中 1 kHz 保留 ±1 dB、侧向 5 kHz 衰减 ≥15 dB，输出变为居中单声道。
2. **Given** 降噪未学习噪声谱，**When** 用户尝试开启降噪，**Then** 界面提示先学习噪声且不生效。
3. **Given** 播放噪声+音调文件，**When** 用户点击“学习噪声”等待 1 s 并设强度 80 开启降噪，**Then** 输出 SNR 提升 ≥6 dB。
4. **Given** 1 kHz 正弦输入，**When** 打开频谱页面，**Then** 峰值显示在 1000 Hz ± 1 个 bin（23.4 Hz）内，更新频率约 20 Hz。

### User Story 3 - 语音关键词识别与 PL NPU (Priority: P3)

用户在“语音关键词”页面开启 KWS，播放包含 `yes/no/up/down/left/right/on/off/stop/go` 的语音测试片段。板端计算 VAD 和 log-mel 特征，调用 PL 中自研 CNN NPU 推理，界面显示 VAD 状态、当前关键词、置信度、11 类概率分布和最近事件历史。

**Why this priority**: 这是 PL/NPU 的核心价值；必须在软件链路稳定后接入，且需要全新 bitstream/镜像才能上板验收。

**Independent Test**: 运行离线模型测试（int8 测试集 ≥85%）、RTL 仿真 3 组向量逐字一致、然后在新镜像板子上用测试 WAV 流式验证结果与延迟。

**Acceptance Scenarios**:

1. **Given** 已训练并导出的 int8 KWS 模型，**When** 运行 `ml/verify_model.py`，**Then** 测试集 top-1 ≥85% 且 11 类标签顺序与协议一致。
2. **Given** 3 组输入特征向量，**When** 运行 RTL 仿真与 Go 参考推理，**Then** 两者输出的 11 个 int32 logits 逐字相等。
3. **Given** 新镜像在板子上启动，**When** 用户发送含关键词的 WAV，**Then** `pl_ready=1`，界面在 300 ms 内显示正确标签/置信度，且事件历史记录可查。

### User Story 4 - 全新板级镜像与可复现交付 (Priority: P3)

维护者能在没有旧项目遗留文件的情况下，从新 Vivado 工程生成带 bitstream 的 XSA，经 SDT、机器配置、Yocto layer 构建 `.wic.xz` 与 `BOOT.BIN`，烧到 SD 卡后板子自动启动网络、SSH 与 `audio-noded` 服务；CI 产出可下载的镜像、exe 与哈希。

**Why this priority**: 没有新镜像和可复现流程，项目就不能真正替代旧仓库；但它在软件与硬件功能稳定后执行，属于交付闭环。

**Independent Test**: 从空构建环境按 `docs/ci.md` 手工触发自托管硬件/镜像 workflow，下载产物烧卡，串口验证启动并运行上板验收脚本。

**Acceptance Scenarios**:

1. **Given** 新分支代码，**When** 运行托管 CI，**Then** `go test ./...`、前端构建与 Windows exe 构建通过。
2. **Given** 自托管 Vivado runner，**When** 手动触发硬件 workflow，**Then** 产出 XSA/bitstream/SDT，RTL 向量通过，WNS ≥0。
3. **Given** 自托管 EDF runner，**When** 手动触发镜像 workflow，**Then** 产出新 `.wic.xz` + `BOOT.BIN` + `SHA256SUMS`，烧卡后系统自动进入 `audio-noded` 服务且网络可达。

### Edge Cases

- 板子未上电/网线断开/`audio-noded` 未运行：客户端 1 s 内显示无响应并停止发送/播放，不崩溃。
- UDP 丢包、乱序、重复：音频包有序号；板端重排 3 包、PC 抖动缓冲 6 包；缺包补静音并计数，不阻断界面。
- 输入为单声道：可正常播放/滤波/频谱；人声提取按钮禁用并提示需要立体声。
- 输入采样率非 48 kHz（44.1/96 kHz）：PC 端重采样到 48 kHz 后再发送。
- 文件过短（<1 s）或空文件：结构合法时播放结束并显示；空/损坏文件给出错误。
- 切换滤波/人声/降噪配置时非法参数或 NPU 未就绪：返回明确 ACK 错误，旧配置继续。
- PL 不可用或 `/dev/mem` 被拒：`pl_ready=0`；KWS 开关报错，其余功能不受影响。
- 噪声学习期间停止播放/切换会话：丢弃未完成的噪声谱，状态恢复为“未学习”。
- 长时间运行：10 分钟无崩溃、无内存持续增长，计数正常。

## Requirements

### Functional Requirements

- **FR-001**: 系统 MUST 提供 Windows 11 桌面客户端 `audio-link.exe`（Go + Wails），支持选择 WAV/MP3 文件并显示播放/连接状态。
- **FR-002**: 客户端 MUST 将输入解码为 48 kHz 立体声 S16LE PCM，并按 5 ms（240 帧/960 B）块通过 UDP 发往板子；同时接收板子回传 PCM 实时播放。
- **FR-003**: 客户端 MUST 提供连接/播放、滤波/EQ、人声提取、降噪、实时频谱、语音关键词六个界面；所有配置经 UDP CONFIG 发送并显示 ACK 结果。
- **FR-004**: 客户端 MUST 提供预设（Bypass、低通 1 kHz、高通 200 Hz、电话带宽、低音增强、人声增强、自定义），自定义支持 0–6 级 biquad（LP/HP/BP/PEQ/LowShelf/HighShelf，参数 fc/Q/gain）。
- **FR-005**: 客户端 MUST 显示状态：会话、RTT、收发包、丢包/乱序/欠载、板端处理耗时、PL/KWS/噪声谱状态、削波计数。
- **FR-006**: 板端 `audio-noded` MUST 监听 UDP 9100，按 `ZAS1` 协议处理音频、CONFIG、CONTROL、PING，并回送音频、ACK、STATUS、SPECTRUM、KWS_RESULT、PONG。
- **FR-007**: 板端 MUST 对 L/R 声道逐级执行 biquad 滤波并限幅，输出饱和采样计入 `clipped_samples`。
- **FR-008**: 板端 MUST 实现立体声中心人声提取（512 点 STFT，hop 128，Hann，中置掩蔽），启用时输出居中单声道。
- **FR-009**: 板端 MUST 实现平稳噪声谱减（1 s 噪声学习、强度 0–100），未学习时拒绝开启降噪。
- **FR-010**: 板端 MUST 对最终输出每 50 ms 计算 1024 点 FFT 并发送 512 个归一化幅度 bin（0–24 kHz，每个 bin 46.875 Hz）。
- **FR-011**（修订 B）: 板端 MUST 实现本地 ASR 客户端：在 ASR 开启时，每 1 s 取最近 3 s 的 48 kHz 立体声窗口 POST 到 PC `--asr-url` 的 `/v1/transcribe`（支持 `language=auto|zh|en`），并把 UTF-8 文本以 `ASR_RESULT` type 11 回传；超时/错误发送 status=1 且不影响音频/DSP。
- **FR-012**（修订 B）: PC 本地 ASR 服务 MUST 支持**中文和英文**识别（自动检测/强制语言），支持 UTF-8 字幕输出；客户端提供歌词/字幕页面并显示语言/窗口时间/最近结果；测试覆盖中文和英文样例。支持 WAV/MP3/FLAC/OGG/AAC/M4A（PC 端 ffmpeg 解码）。
- **FR-013**（修订 B）: PL MUST 实现最小 AXI4-Lite 控制器 `audio_ctrl`（基址 `0x4000_0000`，VERSION 0x00010000，LEDS 0x000C，ID 0x41554449），顶层 `led_n[3:0]` 低有效驱动 LED1..LED4（J14/K14/J18/H18，Bank35 LVCMOS33）；不包含 KWS/NPU 计算。
- **FR-014**（修订 B）: 板端 MUST 通过 `/dev/mem` mmap `audio_ctrl`；`VERSION` 不匹配则 `pl_ready=0` 且 LED 不可控（不影响音频/DSP）；`--asr-url` 为空且开启 ASR 时 CONFIG 返回 ACK 错误码 6（ASR 不可用）。
- **FR-015**: 系统 MUST 提供新的 Vivado 重建脚本、XSim 测试台与新 Yocto layer（`audio-noded` 服务、静态 IP、SSH 公钥、PHY 地址 3），生成 `.wic.xz` 与 `BOOT.BIN`。
- **FR-016**: 系统 MUST 提供托管轻量 CI（Go 测试/前端构建/Windows exe）与自托管 Vivado/EDF workflow，不写死 runner 绝对路径。
- **FR-017**: 系统 MUST 提供 `audio-e2e` 上板验收工具与 `artifacts/acceptance/*.json` 证据，覆盖流、滤波、人声、降噪、频谱、KWS、长稳与延迟。
- **FR-018**: 系统 MUST 遵守错误处理：非法 CONFIG 返回 ACK 错误码；无流时学习噪声/控制返回错误；未知包忽略并计数；不静默降级。
- **FR-019**（修订 B）: 系统 MUST 使用板载 4 个 LED（LED1 J14 / LED2 K14 / LED3 J18 / LED4 H18，PL Bank35，低电平点亮）表示状态：bit0 流激活、bit1 处理（EQ/人声/降噪有效）、bit2 ASR 就绪、bit3 注意/告警；`audio_ctrl` 的 `LEDS` 寄存器（0x000C）控制，完整 16 组合按 `contracts/npu-registers.md` 映射，状态变化后立即更新。

### Key Entities

- **AudioBlock**: 240 帧立体声 S16LE（960 B）音频载荷，带 session/seq/timestamp。
- **StreamConfig**: 会话级配置（vocal/denoise/kws 开关、降噪强度/学习脉冲、0–6 个 Stage）。
- **Stage**: biquad 定义（enabled、type、fc_hz、q、gain_db）。
- **StatusSnapshot**: 板端计数、指标与状态位（pl_ready/noise_ready/kws_ready 等）。
- **SpectrumFrame**: 输出端 1024 点 FFT 的 512 个归一化幅度（sample_index + magnitude[512]）。
- **KwsResult**: 11 类概率/标签、置信度、VAD 与 sample_index。
- **ModelSpec**: KWS 模型元数据（版本、训练/量化参数、层形状、qmul/shift、标签顺序、准确率）。
- **BoardImage**: 新 XSA/bitstream/SDT、`.wic.xz`、`BOOT.BIN`、SHA256SUMS 组成的交付产物集合。
- **LedState**: 4-bit 状态位（bit0 流、bit1 处理、bit2 KWS、bit3 注意），写入 `LEDS` 寄存器并映射到低有效 `led_n[3:0]`。

## Success Criteria

### Measurable Outcomes

- **SC-001**: PC 客户端在直连板子情况下选择 48 kHz WAV 并开始播放后，30 s 流播放无欠载、丢包 <0.1%；切换低通/高通/PEQ 后测试音定量指标达标。
- **SC-002**: 人声提取对合成居中/侧向源达保留 ±1 dB、侧向衰减 ≥15 dB；降噪在合成噪声+音调（强度 80）下 SNR 提升 ≥6 dB；频谱 1 kHz 峰值误差 ≤1 bin。
- **SC-003**: KWS int8 测试集 top-1 ≥85%；PL 3 组向量 logits 与 Go 参考逐字一致；板端关键词结果 <300 ms 出现。
- **SC-004**: 同时开启全部功能连续运行 10 分钟，板端单块处理平均 <3 ms、最大 <10 ms，客户端不崩溃；总估计延迟 ≤80 ms。
- **SC-005**: 新镜像 `.wic.xz` + `BOOT.BIN` 在 SD 卡启动后无需手工操作即进入 `audio-noded.service`，PC 可 ping 通并开始流；托管 CI 绿、自托管硬件/镜像 workflow 产出并通过 SHA256 校验。
- **SC-006**: 4 个 LED 上电全灭（0000）；开始流、开启 EQ/人声/降噪、启用 KWS、产生告警时分别点亮对应位，至少覆盖 0000、0001、0011、0101、0111、1111 六种组合并与 `LEDS` 寄存器一致。

## Assumptions

- 目标板为 AX7Z020 非 B 版（`xc7z020clg400-2`），1 GB DDR3，AX7Z020 板级事实以 `ax7z020` skill 为准；上级需求默认按此板型实施。
- “语音识别”限定为 10 词 KWS + unknown + VAD；不做开放词表 ASR。
- “人声提取”限定为立体声中置声道 STFT 掩蔽；不做 AI 音源分离。
- “降噪”限定为平稳噪声谱减（1 s 学习）；不保证非平稳噪声。
- 实时传输固定 48 kHz/立体声/S16LE/5 ms 块；客户端负责把任意源重采样到 48 kHz。
- 板端 DSP 在 PS Go 中实现；只有 KWS CNN 使用 PL NPU。PHY 地址按实测 3；网络为 PC 直连静态 IP。
- 开发期 M1/M2 允许使用现有板子 Linux 临时部署二进制验证软件；最终交付以新项目生成的 `BOOT.BIN` + `.wic.xz` 为准。
- 旧 `main` 保留为归档；在 M4 验收通过前不改默认分支/不删除旧内容。
