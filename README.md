# Zynq Audio Studio

全新音频项目（orphan 分支 `audio-link`）：Windows 11 Go 客户端 + AX7Z020 板端 Go 守护进程 + PL 自研 KWS NPU。

- Windows 客户端 `audio-link.exe`：选择 WAV/MP3，经 UDP 实时把 48 kHz 立体声 PCM 发给板子并播放回传结果；提供连接/播放、滤波/EQ、人声提取、降噪、实时频谱、语音关键词页面。
- 板端 `audio-noded`：UDP 协议、biquad EQ、立体声中置人声提取、平稳谱减降噪、FFT 频谱、VAD/log-mel；KWS CNN 由 PL NPU 通过 AXI4-Lite `/dev/mem` 推理。
- PL：AXI4-Lite `audio_npu`（`0x4000_0000`），int8 模型 2.35M MAC/次（10 关键词 + unknown）。
- 新镜像：新 Vivado 工程 → XSA → SDT → 机器配置 → `meta-audio` layer → `.wic.xz` + `BOOT.BIN`。

### 范围说明（不夸大能力）

- “语音识别”是 **10 关键词固定词表 + VAD**，不是通用语音转文字。
- “人声提取”是 **立体声中置声道 STFT 掩蔽**，不是 AI 音源分离。
- “降噪”是 **平稳噪声谱减**（先学习 1 s 噪声），不是 AI 降噪。
- 实时音频只走 UDP 直连（板 9100 / PC 9101）；SSH 仅部署/诊断。

### Spec Kit

- 规格与计划：`specs/001-audio-studio/`（`spec.md`、`plan.md`、`research.md`、`data-model.md`、`contracts/`、`quickstart.md`、`tasks.md`）。
- 进度账本：`specs/001-audio-studio/tasks.md`；证据放 `artifacts/acceptance/`。
- 宪法：`.specify/memory/constitution.md`。
- 当前阶段：M0（项目骨架 + 协议包 + 黄金字节测试）。

### 目录

```text
cmd/ audio-link | audio-noded | audio-e2e
internal/ protocol | audio | dsp | kws | npu | stream | config | local（本地模式 DSP 引擎）
frontend/                  Wails 前端（React + Vite + TypeScript），构建输出到 cmd/audio-link/web
models/kws/                model.json、weights.mem、bias.mem、test_vectors/
ml/                        数据集/训练/量化/NPU 导出脚本
hardware/rtl/npu|sim|bd    PL NPU 与 Vivado 重建
linux/image/meta-audio/    新 Yocto layer
scripts/ .github/workflows/ docs/
```

### 快速验证（M0）

```bash
go test ./...
```

客户端构建（需要 Node.js 与 Wails CLI）：

```bash
cd frontend && npm install && npm run build   # 输出到 cmd/audio-link/web
cd ../cmd/audio-link && wails build -platform windows/amd64
```

板子/镜像/客户端完整步骤见 `specs/001-audio-studio/quickstart.md`。
