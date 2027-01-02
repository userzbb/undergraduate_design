# Feature Specification: Zynq Audio Studio（实时音频处理 + 本地 ASR 字幕）

**Feature Branch**: `001-audio-studio`  
**Created**: 2026-01-02  
**Status**: Implemented (board verification pending)

## User Scenarios & Testing

### User Story 1 - 板卡模式实时音频处理 (Priority: P1)

用户选择本地音频文件（WAV/MP3/FLAC/OGG/AAC/M4A 等），Windows 客户端解码为 48 kHz 立体声 S16LE，按 5 ms 块通过 UDP 发给 AX7Z020 板子；板端运行滤波/EQ、人声提取、降噪和频谱，回传处理后的音频块，客户端播放并显示状态与 4-LED 镜像。

**Independent Test**: 板子在 192.168.7.2 运行 `audio-noded`，PC 选择测试 WAV，开启/关闭滤波、人声、降噪，播放无卡顿且界面/状态正确；LED 反映状态。

**Acceptance Scenarios**:
1. Given 板子在线且网络可达，When 开启 48 kHz 文件并播放，Then UDP 音频流建立、板端返回音频、PC 播放并计数正常。
2. Given 预设/自定义 EQ 配置，When 应用低通/高通/PEQ 等参数，Then 输出频谱符合预期，非法参数被 ACK 拒绝且旧配置继续。
3. Given 人声提取或降噪开启，When 应用配置，Then 板端 DSP 生效；10 分钟内无崩溃/明显泄漏。

### User Story 2 - 本地模式（不经过板子）(Priority: P1)

用户在没有板子的情况下使用同一套客户端和 DSP：PC 本地解码、同算法 biquad / 人声提取 / 降噪 / 频谱、本地播放，并直接调用本机 ASR HTTP 服务生成字幕；不发送 UDP、不驱动板载 LED。

**Independent Test**: 断开板子/网络，切换“本地模式”，选择音频文件；滤波、人声、降噪、频谱、字幕均可用，状态明确显示“本地模式（不使用板载 LED）”。

### User Story 3 - 本地 PC ASR 字幕（中文/英文）(Priority: P1)

PC 上运行 `asr/` 本地 ASR 服务（FastAPI + faster-whisper，默认 `large-v3` + CUDA）。板卡模式下由板端 `audio-noded` 把 10 s/2 s hop 的音频窗口 POST 到 PC 的 `/v1/transcribe`，再把 `ASR_RESULT` 发回客户端；本地模式下由客户端直接调用同一 API。支持中英文 auto/zh/en、模型切换、可选“先过滤伴奏再识别”。

**Independent Test**: 启动本地 ASR 服务（服务卡或一键开关），用中文/英文样例测试；两种模式都能显示完整字幕；识别结果按滚动字幕展示且重叠文本去重；ASR 服务不可用时不影响其他功能。

**Acceptance Scenarios**:
1. Given ASR 服务可用且语言 auto，When 播放中文或英文音频，Then 字幕包含完整句/短语，语言标识正确，字幕后端为 UTF-8。
2. Given `large-v3`/`large-v3-turbo`/`medium`/`small` 等模型切换，When 修改模型并重启托管服务，Then 新请求使用新模型，设置跨重启保留。
3. Given ASR 服务未启动但用户只启用人声提取/EQ/降噪，When 应用配置并播放，Then DSP 功能成功，不弹全局“操作失败”；ASR 卡片仅显示非阻塞提示。
4. Given 开启“先过滤伴奏再识别”（`ASR_VOCAL_SOURCE`），When 播放立体声歌曲，Then ASR 使用人声/降噪后音频，播放链仍可使用原始混音；该开关与播放链人声开关独立。

### User Story 4 - 本机 ASR 服务管理与持久化 (Priority: P1)

客户端设置中可配置 ASR 服务文件夹路径（包含 `pyproject.toml`、`uv.lock`、`server.py` 的目录，不写死路径），并通过开关一键启动/停止本机 ASR 服务；所有配置（模式、地址、EQ、人声/降噪、ASR 模型/语言、路径、文件路径等）在刷新/重启后保留。

**Independent Test**: 选择 `asr/` 文件夹（通过文件夹选择器），打开服务开关，健康检查变为可用；刷新浏览器/重启客户端后设置仍在；停止服务后本地/板卡模式共用状态正确；空/无效路径明确报错。

### User Story 5 - 可复现构建、CI 与发布 (Priority: P2)

托管 CI 自动跑 Go/前端/ASR 测试并构建 Windows `audio-link.exe` + NSIS 安装包；`release-client.yml` 发布客户端 Release；自托管 Windows/Ubuntu workflow 分别构建 Vivado XSA/SDT 与 `.wic` + `BOOT.BIN`。

**Independent Test**: push 后托管 CI 通过并产生 artifact；打 tag 或 dispatch 发布 exe/安装包/SHA256SUMS；硬件/镜像 workflow 在自托管 runner 上产出带校验的文件。

### Edge Cases

- 板子未上电/断网/`audio-noded` 未运行：客户端 1 s 内显示无响应并停止播放，不崩溃。
- UDP 丢包/乱序/重复：音频按序号重排/抖动缓冲，缺包补静音并计数；不阻断 UI。
- 单声道/不同采样率：单声道可播放/滤波/频谱，人声提取提示需立体声；44.1/96 kHz 由客户端重采样到 48 kHz。
- 空/损坏/不支持格式：解码失败给出明确错误，不开始播放；ffmpeg 缺失时提示。
- 配置非法/ASR URL 缺失/噪声谱未学习：返回对应 ACK 错误；旧配置继续；ASR 不可用不阻塞非 ASR 功能。
- ASR 服务超时/返回错误/空文本：`ASR_RESULT` 带 status/空结果，音频与 DSP 继续，不刷全局错误。
- 刷新/重启：恢复设置与草稿配置，但不自动开始播放；不持久化瞬时状态（播放中、缓冲、RTT、LED、噪声谱、字幕历史）。
- 窗口缩放/极端尺寸：侧边栏可拖动并 clamp；内容自适应重排，不裁剪/不横向溢出。

## Requirements

### Functional Requirements

- **FR-001**: 系统 MUST 提供 Windows 11 桌面客户端 `audio-link.exe`（Go + Wails v2 + React + Vite + TypeScript），支持选择 WAV/MP3/FLAC/OGG/AAC/M4A/Opus（ffmpeg 解码，WAV/MP3 可回退 Go 解码）。
- **FR-002**: 客户端 MUST 解码为 48 kHz 立体声 S16LE，按 5 ms（240 帧/960 B）块通过 UDP（PC:9101 ↔ 板:9100）发送/接收，并使用 `ZAS1` 协议。
- **FR-003**: 客户端 MUST 提供页面：连接与诊断、播放、滤波/EQ、人声提取、降噪、实时频谱、歌词/字幕；界面参考 Magpie 风格，浅/深主题、集中设计 token、可拖动侧边栏、响应式布局。
- **FR-004**: 客户端 MUST 提供运行模式切换：**板卡模式**（UDP + 板端 DSP）与**本地模式**（PC 本地解码/DSP/播放，无 UDP、不驱动 LED）；本地模式直接调用本机 ASR API。
- **FR-005**: 客户端 MUST 提供 Bypass、低通、高通、电话带宽、低音增强、人声增强、自定义预设；自定义支持 0–6 级 biquad（LP/HP/BP/PEQ/LowShelf/HighShelf，fc/Q/gain）。
- **FR-006**: 板端 `audio-noded` MUST 监听 UDP 9100，处理音频、CONFIG、CONTROL、PING，回送音频、ACK、STATUS、SPECTRUM、ASR_RESULT、PONG；未知包忽略并计数。
- **FR-007**: 板端/本地 MUST 对 L/R 逐级执行 biquad 并限幅，削波计入 `clipped_samples`。
- **FR-008**: 板端/本地 MUST 实现立体声中心人声提取（512 点 STFT、hop 128、Hann、中置掩蔽），可独立于 ASR 开关使用。
- **FR-009**: 板端/本地 MUST 实现平稳噪声谱减（1 s 噪声学习、强度 0–100），未学习时拒绝开启降噪。
- **FR-010**: 板端/本地 MUST 计算 1024 点 Hann FFT，512 个归一化幅度 bin（0–24 kHz，bin 46.875 Hz），20 Hz 推送；客户端对数/线性显示并可切换窗口。
- **FR-011**: 板端 MUST 实现本地 ASR HTTP 客户端：ASR 开启时每 2 s 取最近 10 s 的 48 kHz 立体声窗口 POST 到 PC `--asr-url` 的 `/v1/transcribe`（`language=auto|zh|en`），超时 30 s；返回 UTF-8 文本以 `ASR_RESULT`（type 11）回传；超时/错误带 status 且不影响音频/DSP；默认使用原始输入，`ASR_VOCAL_SOURCE` 可选使用人声/降噪后的音频。
- **FR-012**: PC 本地 ASR 服务（`asr/`）MUST 支持中文/英文（auto/zh/en）识别和 UTF-8 JSON 输出；接受 4–192 kHz 单/立体声 S16LE，重采样至 16 kHz 单声道；提供 `GET /health`、`POST /v1/transcribe`；默认 `large-v3` + CUDA float16 + beam 5。
- **FR-013**: 客户端 MUST 提供 ASR 模型选择（`large-v3` 默认、`large-v3-turbo`、`medium`、`small`、`base`、`tiny`），持久化；切换时重启托管的本地 ASR 服务；外部服务提示手动重启。
- **FR-014**: 客户端 MUST 支持 ASR 服务文件夹路径配置（持久化 `asrDir`，不写死路径），并一键启动/停止本地 ASR 服务（`uv run --project <asrDir> --frozen [--extra gpu] python <asrDir>/server.py`），轮询 `/health`、隐藏/记录日志、停止时清理进程树、退出时停止。
- **FR-015**: 客户端 MUST 在刷新/重启后恢复模式、UM/地址、EQ 配置、人声/降噪、ASR 开关/语言/模型、文件路径等（`settings.json` + localStorage 主题/侧边栏等），不自动播放，不持久化瞬时状态。
- **FR-016**: ASR 服务不可用 MUST NOT 阻塞 EQ/滤波、人声提取、降噪、频谱、播放或配置应用；ASR 错误只在 ASR 卡片/状态内提示，不显示全局“操作失败”；ASR 被强制关闭时其余配置仍成功应用。
- **FR-017**: 客户端 MUST 对 10 s/2 s 重叠 ASR 结果做文本合并/去重（中文/英文），避免历史字幕重复同一句。
- **FR-018**: 系统 MUST 提供 `audio_ctrl` AXI4-Lite PL 模块（基址 `0x4000_0000`，ID `0x41554449`，VERSION `0x00010000`，LEDS `0x000C`），`led_n[3:0]` 低有效驱动 LED1..LED4（J14/K14/J18/H18，Bank35 LVCMOS33）；bit0 流、bit1 处理、bit2 ASR、bit3 注意/告警（16 组合见 `contracts/npu-registers.md`）。
- **FR-019**: 系统 MUST 提供新 Yocto layer（`audio-noded` 服务、静态 `192.168.7.2/24`、SSH 公钥、PHY 地址 3）、Vivado 重建脚本/XSim testbench、SDT→machine config→BitBake 镜像构建与 CI workflow。
- **FR-020**: 托管 CI MUST 跑 `go vet`/`go test`、前端 `npm run build`、`asr` pytest；Windows job MUST 产出 `audio-link.exe` + NSIS 安装包；`release-client.yml` MUST 发布客户端 Release（exe、安装包、SHA256SUMS）。
- **FR-021**: 自托管硬件/镜像 workflow MUST 通过仓库变量配置 runner 标签与工具路径，不写死机器路径/run ID；文档下载命令 MUST 动态查最新成功 run。
- **FR-022**: 系统 MUST 遵守错误处理：非法 CONFIG 返回 ACK 错误；无流时噪声学习/控制报错；ASR 不可用、PL 不可用只影响对应功能，不静默降级。

### Key Entities

- **AudioBlock**: 240 帧立体声 S16LE（960 B）音频载荷，带 session/seq/timestamp。
- **StreamConfig / Stage**: 会话配置（vocal/denoise/asr/asr_vocal_source、降噪强度/学习脉冲、0–6 级 biquad 参数）。
- **StatusSnapshot**: 板端计数、处理耗时、削波、配置序号、功能/PL/ASR 状态位。
- **SpectrumFrame**: 1024 点 FFT 的 512 个归一化幅度（0–24 kHz，20 Hz 推送）。
- **ASRResult**: type 11，`result_seq/window_start_ms/window_end_ms/text_len/status/flags/language[8]/text[1000]`。
- **LocalASRHealth / ServiceState**: URL、checked/ok/message、模型、进程状态（stopped/starting/ready/error）、日志。
- **RunMode**: 板卡模式 / 本地模式；影响数据路径、LED 可用性。
- **Settings**: `settings.json`（模式、地址、asrDir/asrModel/language、EQ 配置、文件路径等）+ localStorage UI 偏好。
- **LedState**: 4-bit 状态位（流/处理/ASR/注意），仅板卡模式驱动。
- **BoardImage**: 新 XSA/bitstream/SDT、`.wic.xz`、`BOOT.BIN`、SHA256SUMS。

## Success Criteria

- **SC-001**: `go vet`/`go test ./...`（173+ 测试）、前端 `tsc --noEmit` + Vite 构建、ASR pytest（84+）通过；托管 Linux/Windows CI 绿。
- **SC-002**: 托管 Windows CI 产出 `audio-link.exe` 与 `audio-link-amd64-installer.exe`，Release workflow 可发布并生成 SHA256SUMS。
- **SC-003**: 本地模式不使用板子完成解码、EQ、人声提取、降噪、频谱、播放与本地 ASR 字幕。
- **SC-004**: 板卡模式连接 192.168.7.2 完成 5 分钟 48 kHz 立体声流，无异常丢包/欠载（正常直连网络），音频可播放。
- **SC-005**: ASR 服务停止时，人声提取/EQ/降噪/频谱/播放仍可配置并工作；ASR 恢复后中英文（auto/zh/en）字幕正常。
- **SC-006**: 10 s/2 s 窗口与重叠文本去重在真实中文/英文歌曲/语音上避免明显半句与重复（待真实歌曲实测确认）。
- **SC-007**: 4-LED 16 组合在板上有对应行为；LED 低有效、mode 切换不伪造 LED。
- **SC-008**: 新 `.wic.xz` + `BOOT.BIN` 构建成功，烧卡启动、静态 IP/SSH、`audio-noded` 与 LED 实板验证通过（待执行）。
- **SC-009**: 设置刷新/重启后保留；窗口尺寸 720–1600 px 无裁剪/横向溢出；侧边栏可拖动并持久化。

## Assumptions

1. 采用最终架构 B：通用 ASR 在 PC 本地服务，板子通过 HTTP 调用；**不含**板端 KWS/NPU 训练或推理。
2. PL 仅 `audio_ctrl` LED/版本控制器；所有 DSP 在 PS/PC 的 Go 代码；实测 CPU 资源充足。
3. 音频传输固定 48 kHz 立体声 S16LE、5 ms 块；ASR 窗口 10 s、hop 2 s、HTTP 超时 30 s。
4. 默认 ASR 模型 `large-v3`，GPU 优先（RTX 4060 8 GB 实测 CUDA 可用），无 GPU 时回退 CPU；模型下载/缓存不提交仓库。
5. 本地 ASR 需要 Python 3.11+ 与 `uv`；客户端通过可配置 `asrDir` 启动，不写死机器路径。
6. 板级事实来自 `ax7z020` skill（PHY 地址 3、LED 引脚/低有效、Bank35 3.3 V、SD 启动 SW1=OFF/OFF、`BOOT.BIN` 大写）。
7. 旧项目 `001-zynq-triggered-capture` 保留在旧 main 归档；新分支完全替代旧项目。
