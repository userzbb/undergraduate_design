# Research & Decisions: Zynq Audio Studio

**Date**: 2027-01-02 | **Feature**: `001-audio-studio`

本文件记录实现前已定决策、理由与被否决的替代项；实现期不再重复讨论。

## D1. 客户端技术：Go + Wails v2 + 原生前端

- **决定**：`audio-link.exe` 用 Go + Wails v2（WebView2），前端用原生 HTML/CSS/JS + Canvas，Vite 仅构建；不用 React/Vue/Electron。
- **理由**：Windows 11 自带 WebView2；六个页面、Canvas 频谱与滑块交互用 HTML 最简单；Go 后端直接处理 UDP/解码/winmm；单一 exe 交付。
- **否决**：Fyne（Canvas 绘图/多页 UI 成本高，CGo 依赖）、Walk（纯 Win32 原生控件，图表/布局开发慢）、Electron（体积大且引入 Node 运行时）。

## D2. 音频解码与播放：纯 Go 解码 + winmm（不引入 CGo）

- **决定**：WAV 自己解析 PCM16/24/32、float32、单/立体声；MP3 用 `github.com/hajimehoshi/go-mp3`；输出用 `winmm.dll` `waveOut*`，经 `golang.org/x/sys/windows`/`syscall` 直接调用；不使用 CGo/PortAudio。
- **理由**：CI 和用户机器都无需 MinGW 或额外 DLL；WAV/MP3 足够；winmm 在 Win11 可用且延迟可控（5 ms 块 + 8 块环形缓冲）。
- **否决**：`oto`/`malgo`/PortAudio（CGo/FFI 构建复杂）、WASAPI 独占模式（延迟更低但实现复杂度与设备兼容成本不必要）。
- **重采样**：非 48 kHz 源用线性插值重采样到 48 kHz；验收文件要求 48 kHz 精确直通或合成源可测。

## D3. 传输：UDP `ZAS1`，固定 48 kHz 立体声 S16LE，5 ms 块

- **决定**：板子监听 UDP 9100；PC 绑定 UDP 9101 并把回包发到最近一次有效包的源 IP:端口。一包 240 帧（960 B）+ 32 B 头 = 992 B，低于以太网 MTU，避免 IP 分片。音频不重传，序号+抖动/重排缓冲处理丢包乱序；控制用 ACK+重发、状态/频谱/KWS 推送；PING/PONG 每秒测 RTT。
- **理由**：低延迟直连，无需 TCP 队头阻塞；5 ms 块平衡包率（200 pkt/s）与缓冲延迟；固定格式让板端简单可测。
- **否决**：TCP（丢包重传会造成播放卡顿；SSH 更慢）、10 ms 块（1920 B 超 MTU）、裸 PCM 无序号（无法统计丢包/乱序）。

## D4. 板端 DSP 与 PL 分工：PS Go 做 DSP，PL 只做 KWS CNN NPU

- **决定**：48 kHz biquad/STFT/降噪/FFT/特征提取在 `audio-noded`（Go/Cortex-A9）；PL 实现 10 关键词 CNN 的 int8 推理（8 MAC lane，AXI4-Lite，`0x4000_0000`）。
- **理由**：A9 对 48 kHz 实时 DSP 有大量余量（每块 240 帧 × 6 biquad 仅约 1.5k 乘加）；CNN 约 2.35M MAC/次是最重计算；AXI4-Lite 寄存器/BRAM 窗口即可满足 KWS 2–5 Hz 推理，不需 DMA/中断/多时钟域，显著降低时序与驱动风险。
- **否决**：把滤波器/FFT 放 PL（需 AXI DMA + 驱动 + 多时钟域，时序/验证成本大而无必要收益）；运行 Vitis AI DPU（7020 无合适 DPU 支持且资源/工具链约束大）。

## D5. KWS 模型与量化

- **决定**：16 kHz 单声道，log-mel 40×49（25 ms 窗、20 ms hop、40 mel、裁剪/补齐为 49 帧）；模型：
  - Conv3×3×16 valid + ReLU + MaxPool2×2
  - Conv3×3×32 valid + ReLU + MaxPool2×2
  - Conv3×3×32 valid + ReLU
  - GAP(6×8)→32，FC 32→11 logits
  - 权重 int8 对称 per-tensor，激活 int8 对称 per-tensor（ReLU 后 0..127），bias int32，层间 requant `qmul/2^shift`（qmul 16-bit 16384..32767）；FC 输出 int32 logits 由 Go softmax。
- **理由**：约 2.35M MAC、14.3 KB 权重，100 MHz × 8 lane 理论 2.93 ms，20 ms 预算内；数据量小适合 BRAM ROM；结构简单便于手写 RTL 与逐字验证。
- **否决**：MFCC+DS-CNN 大模型（权重/推理量更大，手写 RTL 复杂）、运行时权重加载（增加 AXI 窗口/校验/bitstream 复用复杂度；KWS 模型变化频率低，重建 bitstream 可接受）、PTQ 不行再上 QAT（脚本同时支持，目标 ≥85%）。

## D6. 权重/特征布局与访问方式

- **决定**：激活布局 HWC（C 连续）；卷积权重 `[kh][kw][C_in][C_out]`（C_out 最快），FC `[C_in][C_out]`（C_out 补到 16）；`.mem` 以 32-bit 字小端打包 4 个 int8。`audio_npu` AXI-Lite 窗口：输入 512 字（2 KB，0x0100..0x08FF），输出 11 个 int32 logits（0x1000..0x102C），CTRL/STATUS/VERSION 在 0x0000..0x0008；无中断，轮询 done。
- **理由**：C_out 连续的权重组让 8 个输出通道 lane 一次读取 8 字节（2 字），BRAM 带宽够；GAP/FC 简单；输入窗口 2 KB 适配 AXI-Lite 32-bit 访问。
- **否决**：AXI DMA（增加内核驱动/dmaengine 与缓冲区管理，当前数据量仅 2 KB/inference）、CMSIS-NN 风格 NHWC 内部布局（RTL 复杂）、权重在线加载。

## D7. `/dev/mem` 访问 NPU

- **决定**：`audio-noded` 以 root systemd 服务运行，`/dev/mem` mmap 0x4000_0000 起 0x2000 字节；用 atomic 32-bit 读写；errcode/pl_ready 状态诚实上报；`--software-kws` 仅供开发参考，默认不用。
- **理由**：无需内核模块/设备树驱动即可访问 AXI-Lite；KWS 频率低，轮询 done 可接受。
- **风险处置**：M3 第一步在目标内核验证 `/dev/mem`；若被严格限制，加最小 misc 驱动暴露同一映射（`internal/npu` 接口不变）。

## D8. 板级镜像与构建

- **决定**：新项目从新 Vivado 工程生成 `audio_routed.xsa`（PS7 + AXI Interconnect + `audio_npu`，FCLK0 100 MHz，无 PL IO/DMA/IRQ）→ SDTGen → `gen-machine-conf` → 新 Yocto layer `meta-audio`。`audio-noded` 是 CI/脚本交叉编译的静态 Go 二进制，放入 layer `files/` 后由 recipe 安装（避免依赖 Yocto Go 工具链）；systemd 服务 root 启动；`10-eth0-static.network` 配 `192.168.7.2/24`；`authorized_keys` 只放公钥；dtsi 片段设置 GEM PHY 地址 3；产物 `.wic.xz` + `BOOT.BIN` 大写。
- **理由**：Go 静态二进制对根文件系统最简单；新工程完全不复用旧 `zcap` 文件；PHY 3 是板级实测事实；`BOOT.BIN` 大写是 Zynq-7000 BootROM 要求。
- **否决**：在 Yocto 内编 Go（EDF 工具链支持不确定、增量慢）；复用旧 `zcap` 镜像/bitstream（违反全新项目隔离且含旧 PL 逻辑）。

## D9. CI/发布

- **决定**：`.github/workflows/ci.yml` 托管 runner 跑 Go 测试、前端构建、Windows exe 构建；`build-hardware.yml` 自托管 Windows+Vivado 2026.2 跑 XSim + rebuild + SDTGen；`build-image.yml` 自托管 Ubuntu+EDF 先构建 `audio-noded` 再 bitbake 镜像与 boot。路径从 runner env/仓库变量读取，不写死；产物上传 artifact，可选 release tag。
- **否决**：托管 runner 产出镜像/bitstream（需要 Vivado 许可证与 EDF 大量下载缓存，不可行）；把构建产物提交 GD。

## D10. 协议错误处理策略

- **决定**：非法 CONFIG 返回 ACK 错误码并保留旧配置；无活动流时 `noise_learn`/CONTROL 返错；NPU 不可用且未指定 `--software-kws` 时 KWS CONFIG 返回错误码 6；音频丢包补静音并计数；PC 1 s 无 PONG/STATUS 报无响应并停止播放。
- **理由**：可诊断、无静默行为变化；符合宪法第 III 条。

## D11. 板载 4 LED 状态指示

- **决定**：利用 AX7Z020 板载 4 个 PL Bank35 LED（LED1 J14、LED2 K14、LED3 J18、LED4 H18，低电平点亮），在 `audio_npu` AXI-Lite 增加 `LEDS` 寄存器（偏移 `0x000C`，bit0..3），顶层输出 `led_n[3:0]=~LEDS[3:0]`。板端 daemon 用 4 个独立状态位表示：bit0=流激活、bit1=处理（EQ/人声/降噪有效）、bit2=KWS 就绪、bit3=注意/告警；完整 16 组合见 `contracts/npu-registers.md` 2.1。
- **理由**：用户要求用 4 LED 亮灭组合表示实现状态；LED 是 PL 物理 IO（非 MIO/EMIO），接在现有寄存器最省资源；低有效极性已按板级表核对（Bank35 默认 3.3V）。所有组合含义固定，便于上板目测与验收（0000/0001/0011/0101/0111/1111）。
- **否决**：用 EMIO 或额外 GPIO IP（不需要，AXI-Lite 已存在）；用 LED 闪烁编码（用户只要求亮灭组合且闪烁难验收）；把状态位塞进协议 STATUS flags（会改协议且 PC 无需依赖 LED 状态）。

## D12. 架构修订 B：PC 本地 ASR + 板端调用（取代 KWS/PL NPU）

- **决定**：用户选择 B：PC 运行本地 ASR 服务（Python `asr/`，`faster-whisper` 或兼容引擎，支持中/英文自动检测及 `zh`/`en` 强制）；板端 `audio-noded` 用 HTTP 调 `${asr-url}/v1/transcribe`，把结果用 `ASR_RESULT`（type 11）发给客户端；PC 客户端新增歌词/字幕页面，文件格式由 ffmpeg 解码。PL 取消 KWS/NPU，仅保留 `audio_ctrl`（LEDS/VERSION/ID）驱动 4 LED。
- **理由**：Zynq-7020 PL 无法实时运行通用多语言 ASR；本地 PC ASR 效果/语言能力远好于 10 词 KWS；板端负责流式缓冲/DSP/调用，保留“板子调用本地云端 API”的架构演示；LED 仍可表示流/处理/ASR/告警。
- **取舍**：需 PC 开机并运行 ASR 服务；网络直连 192.168.7.1:8765 需放行；字幕延迟取决于 ASR 模型/硬件（GPU 推荐 `small/medium`，CPU 可用 `base/small`）；歌曲带伴奏时建议 PC 端可选人声分离（后续增强），板子中置掩蔽仅作辅助。
- **否决**：板端 PL KWS（无法识别歌曲歌词/多语言）；板端运行 Whisper/FunASR（资源不足）；云端公网 API（隐私/联网/费用，用户选择本地）。

## 开放问题

无。`spec.md` 的假设与上文 D1–D10 已覆盖实现所需决定；执行中如发现与板卡/工具链事实冲突，必须记录证据并更新本文件与 plan/contracts。
