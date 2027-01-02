# Zynq Audio Studio

全新音频项目（orphan 分支 `audio-link`）：Windows 11 Go 客户端 + AX7Z020 板端 Go 守护进程 + PL 自研 KWS NPU。

- Windows 客户端 `audio-link.exe`（React + Vite + TypeScript 前端，Wails v2）：支持 **板卡模式（UDP）**（把 48 kHz 立体声 PCM 发给 AX7Z020 并播放回传结果）与 **本地模式**（不连接开发板，客户端内置 DSP 复用 `internal/dsp` 并经 winmm 播放）。两种模式都提供连接/播放、滤波/EQ、人声提取、降噪、实时频谱与歌词字幕，并共用同一个本机 ASR HTTP 服务（默认 `http://127.0.0.1:8765`）。运行模式、地址、ASR 语言/文件夹与 DSP 配置保存在 `os.UserConfigDir()/audio-link/settings.json`；主题、侧边栏宽度与上次页面保存在界面 localStorage。
- 板端 `audio-noded`：UDP 协议、biquad EQ、立体声中置人声提取、平稳谱减降噪、FFT 频谱、VAD/log-mel；KWS CNN 由 PL NPU 通过 AXI4-Lite `/dev/mem` 推理。
- PL：AXI4-Lite `audio_npu`（`0x4000_0000`），int8 模型 2.35M MAC/次（10 关键词 + unknown）。
- 新镜像：新 Vivado 工程 → XSA → SDT → 机器配置 → `meta-audio` layer → `.wic.xz` + `BOOT.BIN`。

### 范围说明（不夸大能力）

- “语音识别”是 **10 关键词固定词表 + VAD**，不是通用语音转文字。
- “人声提取”是 **立体声中置声道 STFT 掩蔽**，不是 AI 音源分离。
- “降噪”是 **平稳噪声谱减**（先学习 1 s 噪声），不是 AI 降噪。
- 实时音频只走 UDP 直连（板 9100 / PC 9101）；SSH 仅部署/诊断。

### 本机 ASR 服务（客户端一键管理）

- `连接与诊断 → 本机 ASR 服务` 提供「启动本机 ASR 服务 / 停止本机 ASR 服务」开关与状态徽章（未配置 / 已停止 / 启动中 / 可用 / 错误）。
- 首次使用在 `ASR 项目文件夹` 选择仓库中的 `asr/` 目录（必须包含 `pyproject.toml`、`uv.lock`、`server.py`，否则拒绝并提示原因）；路径保存在 `settings.json` 的 `asrDir` 字段，**不写死任何绝对路径**。若可执行文件或工作目录附近存在 `asr/` 目录，界面只把它作为候选路径建议，不会自动应用。
- 启动命令（需要 PATH 中有 `uv`，工作目录为所选文件夹，子进程隐藏控制台并收集日志尾部）：
  `uv run --project <asr-dir> --frozen [--extra gpu] python <asr-dir>/server.py --model <asrModel> --host 0.0.0.0 --port 8765`
  仅当项目的 `pyproject.toml` 在 `[project.optional-dependencies]` 声明了 `gpu` extra 时才追加 `--extra gpu`（本仓库 `asr/` 未声明，因此不追加）。
- 识别模型：`asrModel` 保存在 `settings.json`，界面「本机 ASR 服务 → 识别模型」可选 `large-v3`（默认，最准确）、`large-v3-turbo`（更快）、`medium`、`small`、`base`、`tiny`。切换模型时：若服务由客户端管理且正在运行，会自动停止并用 `--model <新模型>` 重启（界面显示 启动中 → 可用）；若检测到服务由外部进程提供，则只保存设置并提示用 `--model <新模型>` 手动重启外部服务。
- 识别窗口与滚动字幕（本地模式）：每 2 秒取最近 10 秒音频（10 s 窗、2 s 步进，8 s 重叠）调用 `/v1/transcribe`；重叠窗口的文本按中文字/英文词级别合并去重——完整句子分别进入「最近结果」，未说完的尾部作为当前字幕持续更新，静音窗口不会刷屏。本地模式 ASR 请求超时为 30 秒（`cmd/audio-link/app_local.go` 的 `localASRTimeout`），以适配 10 秒窗口 + large-v3 的推理耗时。
- 板卡模式说明：板端的识别窗口常量在 `internal/board/asr.go`（当前为 3 s 窗、1 s 步进），`internal/asr` 的默认 HTTP 超时为 10 秒；若板端也切换到 10 秒窗口 / large-v3，需要由板端实现同步调整这两个常量（本客户端未改动 `internal/asr` 与 `internal/board`）。
- 服务绑定 `0.0.0.0:8765`：本地模式用 `http://127.0.0.1:8765` 直接调用；板卡模式由板端通过 `--asr-url http://<PC 局域网 IP>:8765` 调用（需在防火墙放行入站 TCP 8765）。界面同时显示两种模式的端点。
- 停止服务、关闭窗口或应用退出时会结束整个进程树；启动后轮询 `GET /health`，首次加载模型通常需要 10–20 秒，界面显示「启动中」，超时/进程提前退出显示「错误」与日志尾部，可重试。
- ASR 是可选项：服务未就绪不会阻塞 EQ、人声提取、降噪、频谱与播放；应用配置时若 ASR 不可用，仅保持 ASR 关闭并在 ASR 卡片内提示，其余设置照常生效（板卡模式在收到首个 STATUS 后按板端 ASR 就绪情况决定是否启用 ASR）。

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
