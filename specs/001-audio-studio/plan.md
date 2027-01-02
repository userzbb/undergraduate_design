# Implementation Plan: Zynq Audio Studio (`001-audio-studio`)

**Branch**: `001-audio-studio` (worktree branch `userzbb/audio-link`, orphan) | **Date**: 2027-01-02 | **Spec**: [spec.md](./spec.md)

**Input**: Feature specification from `/specs/001-audio-studio/spec.md`

## Summary

> **2027-01-02 架构修订 B（覆盖下方旧 KWS/NPU 设计）**：PC 本地运行 ASR 服务（支持中文/英文），板端调用 HTTP API 并通过 UDP `ASR_RESULT`（type 11）把字幕回传客户端；客户端增加字幕页与 ffmpeg 多格式解码。PL 仅保留 `audio_ctrl`（VERSION/LEDS/ID）驱动 4 LED；ML/KWS/PL NPU 训练与 RTL 任务取消（tasks Phase 9 替代）。详见 `contracts/npu-registers.md`（已修订为 PL/ASR 契约）和 `research.md` D12。

在全新 orphan 分支上从零构建一个实时音频处理系统：Windows 11 的 Go + Wails 客户端 `audio-link.exe` 选择 WAV/MP3，按 5 ms 块经 UDP 把 48 kHz 立体声 PCM 发给 Zynq AX7Z020 板子；板端 Go 守护进程 `audio-noded` 执行 biquad EQ、立体声中置人声提取、平稳谱减降噪、1024 点 FFT 频谱，以及 16 kHz VAD/log-mel 特征；KWS CNN（10 关键词 + unknown，int8）由 PL 自研 NPU 通过 AXI4-Lite `/dev/mem` 推理；客户端实时播放回传音频并显示频谱/关键词/状态。最终交付新 Vivado 工程、新 Xilinx XSA、SDT/机器配置/Yocto layer、`.wic.xz` + `BOOT.BIN`、CI/Release。

核心取舍：**PS Go 负责 48 kHz DSP 与流控，PL 只实现计算量最大的 KWS CNN NPU**。Cortex-A9 对 48 kHz 滤波/STFT 余量充足；把滤波器搬进 PL 需要额外 DMA/时序/驱动复杂度而没有显著收益。M1/M2 可把 `audio-noded` SCP 到现有 Linux 临时验证；M3/M4 必须用新项目生成的 `BOOT.BIN` + `.wic.xz` 验收。

## Technical Context

**Language/Version**: Go ≥ 1.24（当前 1.26.4），Wails v2（WebView2），前端原生 HTML/CSS/JS + Canvas（Vite 仅构建）；Python 3.11+ 配 `uv` 用于 KWS 训练/导出；SystemVerilog (Vivado 2026.2)；Yocto/BitBake (AMD EDF 2026.2)

**Primary Dependencies**: Go stdlib、`github.com/wailsapp/wails/v2`、`github.com/hajimehoshi/go-mp3`、`golang.org/x/sys`（Windows winmm / Linux mmap）；Python `torch`、`torchaudio`、`numpy`（仅训练/导出，不打包进板子）；Vivado 2026.2、SDTGen、AMD EDF Yocto

**Storage**: PC 端解码音频到内存；板端无持久化数据库；模型权重/参数编译进 bitstream ROM；噪声谱在板端内存中保存 1 s；产物/模型文件在仓库（权重 14 KB）

**Testing**: `go test ./...`（协议黄金字节、DSP、流控、KWS Go 参考）；`npm run build` + Wails 构建；`ml/verify_model.py`（数据集测试集、量化一致性）；Vivado XSim 3 组向量逐字比对；`cmd/audio-e2e` + `scripts/e2e-board.ps1` 上板验收

**Target Platform**: Windows 11 x64（客户端）；Zynq AX7Z020 非 B 版（`xc7z020clg400-2`，Cortex-A9 Linux + PL 100 MHz）板子

**Project Type**: 桌面客户端 + 嵌入式 Linux 守护进程 + PL NPU + 板级镜像（多组件单仓库，Go monorepo + `hardware/` + `linux/image/`）

**Performance Goals**: 音频流 48 kHz/立体声/5 ms 块持续无欠载；板端单块处理平均 <3 ms、最大 <10 ms；PL KWS 推理 ≤20 ms；KWS 结果 <300 ms 出现；总估计延迟 ≤80 ms；10 分钟稳定

**Constraints**: UDP `ZAS1`、固定采样格式、无 TCP 音频、 除 `led_n[3:0]` 外无 PL 外部引脚/DMA/中断；AXI4-Lite `0x4000_0000` 64 KB；`LEDS` 寄存器（0x000C）控制 4 个低电平点亮 LED（J14/K14/J18/H18，Bank35 LVCMOS33）；PL 资源 LUT ≤45k、FF ≤90k、BRAM ≤100/140、DSP ≤40/220；WNS ≥0；镜像需 `BOOT.BIN` 大写放 FAT 根；PHY 地址 3；`pl_ready`/`kws_ready` 状态必须如实上报

**Scale/Scope**: 1 个 Windows 客户端 + 1 个板端守护进程 + 1 个 NPU RTL 核 + 1 个新板级镜像/CI；UI 6 个页面；协议 10 种包；模型 14.3 KB 权重/2.35M MAC

## Constitution Check

*GATE: Must pass before Phase 0 research. Re-check after Phase 1 design.*

- **Scope Honesty**: spec/plan/UI 明确 KWS 非 ASR、人声提取非 AI 分离、降噪非 AI；无虚假能力声明。PASS
- **Evidence-First Gates**: 每阶段有可执行测试/证据路径（`go test`、`verify_model.py`、XSim、Vivado timing、`e2e-board.ps1`、`artifacts/acceptance/*.json`）。PASS
- **Protocol Compatibility**: `contracts/udp-protocol.md` 固定包头/载荷/错误码/标签；黄金字节测试；无静默降级。PASS
- **Hardware/Efficient Boundary**: 48 kHz DSP 留在 PS Go；PL 只放 KWS NPU + 4 LED 状态输出，AXI4-Lite 无 DMA/中断；有性能测量门禁。PASS
- **Bit-Exact Model / Reproducible Factory**: 模型文件/测试向量/生成 SV 提交；XSim 与 Go/Python 逐字一致；新 XSA→SDT→机器→layer→image/boot 流程。PASS
- **LED 状态**：4 个 PL Bank35 LED 低有效，`LEDS` 寄存器（0x000C）+ 16 组合映射在 `contracts/npu-registers.md` 2.1 固定；RTL/板端/验收均覆盖。PASS
- **Fresh Project Isolation**: orphan 分支 `audio-link`，无旧项目源码/spec/驱动/Vivado；旧 main 保留归档。PASS

无违规项，Complexity Tracking 无需填。

## Project Structure

### Documentation (this feature)

```text
specs/001-audio-studio/
├── spec.md
├── plan.md                 # this file
├── research.md             # Phase 0 decisions
├── data-model.md           # Phase 1 entities/wire structs
├── quickstart.md           # build/test/deploy commands
├── contracts/
│   ├── udp-protocol.md
│   └── npu-registers.md
├── tasks.md                # /speckit.tasks output
└── checklists/requirements.md
```

### Source Code (repository root)

```text
cmd/
  audio-link/            # Wails main/app entry, Go bindings to frontend
  audio-noded/           # board daemon entry
  audio-e2e/             # headless stream test (send WAV, receive WAV, JSON)
internal/
  protocol/              # ZAS1 headers/payloads/config/status/spectrum/kws encoding
  audio/                 # WAV/MP3 decode, resampler, PCM, winmm player
  dsp/                   # biquad, FFT, STFT, vocal mask, spectral subtraction, log-mel, VAD, 16k downsample
  kws/                   # model loader, int8 Go reference inference
  npu/                   # NPU interface, linux/arm /dev/mem mmap, mock
  stream/                # PC client state machine, board UDP server, jitter/reorder buffers
  config/                # config validation and presets
frontend/                # Wails frontend: index.html, src/*.js, style.css, Canvas pages
models/kws/              # model.json, weights.mem, bias.mem, accuracy.json, labels.txt, test_vectors/
ml/                      # download_dataset.py, train_kws.py, export_npu.py, verify_model.py, pyproject.toml
hardware/
  rtl/npu/               # audio_npu_top.sv, conv_layer.sv, pool_layer.sv, requant.sv, gap_fc.sv, npu_params_pkg.sv
  sim/                   # tb_audio_npu.sv, mem files
  bd/rebuild.tcl         # Vivado 2026.2 rebuild entry
linux/image/meta-audio/  # Yocto layer: recipes-apps/audio-noded, systemd, network, authorized_keys, dtsi
scripts/                 # build.ps1, build-board.sh, deploy-board.ps1, verify.ps1, e2e-board.ps1
.github/workflows/       # ci.yml, build-hardware.yml, build-image.yml
docs/                    # architecture.md, protocol.md, dsp.md, npu.md, board-setup.md, acceptance.md, ci.md
artifacts/               # acceptance summaries (large raw files ignored)
```

**Structure Decision**: 单一 Go module（`github.com/userzbb/undergraduate_design`）包含三个可执行文件与共享 internal 包；硬件与 Linux 镜像作为同仓库一等目录，便于 Spec Kit 任务与 CI 一起版本化。`cmd/audio-link` 仅在 Windows 编译，`internal/audio/player_windows.go` 用 build tag，CI 在 Linux 只跑不依赖 Windows API 的测试；`internal/npu/devmem_linux_arm.go` 用 build tag，非 ARM 测试使用 mock。

## Complexity Tracking

No violations.

## 实施阶段（与 Spec Kit tasks.md 对应）

### Phase 0 — 研究与决策（`research.md`）

- 选定 Wails v2 + 原生前端；winmm 播放不引入 CGo；Go 解码 WAV/MP3；UDP `ZAS1`；PS Go DSP + PL KWS NPU；int8 对称量化 + 8 MAC lane；`/dev/mem` 访问；新 Yocto layer 预构建 `audio-noded` 静态二进制。
- 所有决定记录理由与被否决的简单替代方案。

### Phase 1 — 设计与契约

- `data-model.md` 定义协议结构体、配置、状态、频谱、KWS、模型/层、板级产物。
- `contracts/udp-protocol.md` 定义所有包偏移/长度/错误码/标签/预设。
- `contracts/npu-registers.md` 定义寄存器、形状、权重布局、量化公式、资源/延迟预算。
- `quickstart.md` 给出构建/测试/回环/板端部署/验收命令。
- 门禁：黄金字节测试、契约与 model shape 一致性检查。

### Phase 2 — M0 Setup/Foundational（本阶段先完成）

- orphan 分支与 Spec Kit 产物；`.gitignore`；`go.mod`；`README.md`；`internal/protocol` 完整实现 + 单元测试（黄金字节、边界、配置校验、预设）。
- 退出：`go test ./internal/protocol` 通过；Spec Kit 门禁产物存在；无旧项目文件。

### Phase 3 — US1 实时流 + 滤波/EQ（P1 MVP）

- PC：WAV/MP3 解码、48k 重采样、5 ms 分块、UDP 客户端/抖动缓冲、winmm 播放、Wails 页面骨架（连接/播放、滤波/EQ）。
- 板子：UDP 服务、重排缓冲、biquad 链、状态/ACK；可 SCP 到现有板子。
- 测试：loopback + 板上 30 s 流；低通/高通/PEQ 定量测试。
- 退出：M1 验收表通过。

### Phase 4 — US2 人声提取/降噪/频谱（P2）

- 板端 512 点 STFT 基础设施、人声掩蔽、谱减学习、1024 点频谱；PC 三个页面与实时 Canvas。
- 测试：合成人声/侧向、噪声+音调 SNR、1 kHz 频谱 bin。
- 退出：M1/M2 软件验收通过。

### Phase 5 — US3 KWS + PL NPU（P3）

- `ml/` 训练/量化/导出、Go KWS 参考、VAD/log-mel 重采样、KWS 页面（软件模式先行）。
- RTL NPU + XSim 3 组向量 + `hardware/bd/rebuild.tcl` + timing/资源报告；`/dev/mem` 接入。
- 退出：accuracy ≥85%；RTL 逐字一致；新镜像板上 `pl_ready=1` 且 PL logits 与 Go 参考一致。

### Phase 6 — US4 新镜像 + CI/Release（P3）

- 新 SDT/机器配置/`meta-audio` layer（`audio-noded.service`、静态 IP、SSH 公钥、PHY 3）；`.wic.xz` + `BOOT.BIN`；托管 CI + 自托管 hardware/image workflows；发布产物与哈希；文档。
- 退出：M3/M4 全部验收，`scripts/e2e-board.ps1` 全通过；CI 绿；可烧录新镜像。

### Phase 7 — Polish / 跨故事

- 10 分钟长稳、延迟测量、错误路径、文档审查、`/speckit.converge` 追溯；不把生成物/旧项目文件带入分支。
