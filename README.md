# Zynq Audio Studio

基于 **AX7Z020（非 B 版，`xc7z020clg400-2`）** 和 Windows 11 的实时音频处理、ASR 歌词字幕与板卡状态系统。

仓库当前结构：

- **`main`**：新项目（Zynq Audio Studio，orphan 历史）。
- **`archive/zynq-triggered-capture`**：旧项目归档分支（同时有同名 tag）。
- 旧文档、旧驱动、旧 Vivado 工程不在 `main` 中。

## 功能

### Windows 客户端 `audio-link.exe`

- **Go + Wails v2 + WebView2** 桌面应用，前端 **React 19 + Vite + TypeScript**（`frontend/`）。
- 界面参考 Magpie 的视觉与交互：暖中性/深色主题 token、可拖动侧边栏、响应式布局、Magpie 式配色与控件；设计流程使用 `ui-ux-pro-max` 与 `impeccable`。
- 两种运行模式：
  - **板卡模式**：客户端通过 UDP 把 48 kHz/16-bit/立体声 5 ms 音频块发给 AX7Z020，板端做 DSP/ASR 客户端，客户端播放回传并显示频谱、字幕与 4 LED 镜像。
  - **本地模式**：不连接开发板；客户端复用同一套 Go DSP（`internal/dsp`）做滤波/人声/降噪/频谱，用 winmm 播放，直接调用本机 ASR HTTP 服务。
- 功能页面：连接与诊断、滤波/EQ（预设与自定义 biquad 级）、人声提取（扇区/中置声道 STFT 掩蔽）、降噪（学习 1 s 平稳噪声后谱减）、实时频谱（0–24 kHz，1024 FFT/Hann，512 bins，20 Hz 刷新）、歌词字幕、状态/LED。
- 音频格式：`ffmpeg` 解码 WAV/MP3/FLAC/OGG/AAC/M4A 等任意常见格式，统一为 48 kHz stereo S16LE。
- ASR 模型可选并持久化：`large-v3`（默认）、`large-v3-turbo`、`medium`、`small`、`base`、`tiny`；切换模型会选择重启客户端托管的 ASR 服务。
- 本机 ASR 服务一键管理：`ASR 设置` 中选择 `asr/` 文件夹（保存到 `settings.json` 的 `asrDir`，不写死路径），自动启动/停止 `uv run --project <asr-dir> --frozen [--extra gpu] python <asr-dir>/server.py --model <model> --host 0.0.0.0 --port 8765`，显示状态并轮询 `/health`。
- ASR 可选：ASR 服务不可用不会阻塞 EQ/滤波、人声提取、降噪、频谱、播放或配置应用；只在 ASR 卡片显示非阻塞提示。
- **硬件加速（板端可编程逻辑 PL）**：`系统 → 硬件加速` 页面提供唯一总开关“启用板端硬件加速”，映射 CONFIG `FlagHWAccel`（flags bit4），修改先进入草稿、点击底部“应用配置”后随 CONFIG 发送。开启后板端人声提取、降噪、均衡与滤波、实时频谱与流式时频变换全部由板端可编程逻辑计算；关闭、硬件不可用或运行异常（溢出/超时/映射错误）时自动整体回退板端处理器处理，不阻塞播放与配置。状态来自 STATUS `FlagHWReady`（bit8）/`FlagHWActive`（bit9），界面文案：`PL 硬件加速中`、`PL 就绪（硬件加速未启用）`、`已启用，等待板端 PL`、`CPU 回退（板端处理器处理）`、`未启用（CPU 处理）`、`本地模式不适用（无板端 PL）`；“硬件加速”页同时说明加速硬件为板端 Zynq-7020 PL（FPGA 可编程逻辑）DSP 引擎（Vitis HLS 生成 IP，经 Vivado BD 集成），数据面 AXI4-Stream + AXI DMA、控制面 AXI4-Lite，PS（ARM CPU）只负责网络/控制/搬运与回退，ASR（Whisper）仍在 PC；“硬件加速”页还只读列出 PL 端实现模块（STFT/ISTFT、人声掩蔽、降噪、6 段 biquad、1024 点频谱 FFT）、对应算法（512 点 Hann/hop 128、中/侧声道功率比掩蔽、375 帧噪声学习 + 谱减、RBJ biquad、20 Hz 频谱）及不加速部分（ASR/Whisper 在 PC，回退由 PS ARM Cortex-A9 运行原 Go CPU DSP）。均衡与滤波、人声与降噪、实时频谱、播放页只读显示硬件加速状态标签及算法归属（不放开关键关）；歌词字幕（ASR）仍在电脑端本机服务完成，不使用板端加速且无硬件开关。旧板端忽略该位并按处理器回退显示；本地模式无板端可编程逻辑，开关禁用且不发送该标志；默认关闭（保持原处理器行为）。
- 识别窗口：本地模式和板卡模式均为 **10 s 窗口 / 2 s 步进**（8 s 重叠），中英文（`auto`/`zh`/`en`）；重叠窗口字幕在客户端做合并去重，避免重复刷屏。
- 持久化：模式、地址、ASR 目录/模型/语言、DSP 配置（含 `config.hwAccel`）和上次文件路径保存在 `os.UserConfigDir()/audio-link/settings.json`；主题、侧边栏宽度、当前页面保存在 `localStorage`；刷新/重启恢复配置但不自动播放。

### 板端 `audio-noded`（Go，Linux/ARM）

- 监听 UDP `9100`（客户端 `9101`），协议 `ZAS1`（`internal/protocol`）：音频、配置、控制、ACK、状态、频谱、ASR 结果、Ping/Pong。
- DSP：biquad/EQ（最多 6 级，LP/HP/BP/PEQ/LowShelf/HighShelf，RBJ 公式）、中置声道人声提取（512 点 STFT/Hann，128 hop）、平稳噪声谱减（学习 1 s）、1024 FFT 频谱（512 bins，0–24 kHz，20 Hz）。
- ASR 客户端：前向 PC 本地服务（`--asr-url http://192.168.7.1:8765`），10 s/2 s 窗口、30 s 超时，支持 `auto|zh|en`；可选择先把板端提取的人声/降噪结果送去识别（`ASR_VOCAL_SOURCE`，独立于播放链的人声开关）。
- 4 颗板载 LED：通过 AXI4-Lite `audio_ctrl`（`0x4000_0000`）的 `LEDS@0x000C` 控制，**低电平点亮**（LED1..4 = J14/K14/J18/H18，Bank35 3.3 V）；bit0 STREAM、bit1 DSP、bit2 ASR、bit3 ATTN，共 16 种组合（仅板卡模式有效；本地模式不驱动 LED）。

### PL `audio_ctrl`

- 最小 AXI4-Lite 外设：`ID=0x41554449`、`STATUS`、`VERSION=0x00010000`、`LEDS`；PS7 + AXI Interconnect + `audio_ctrl`，无 NPU/KWS/DMA。
- Vivado 2026.2 重建：`hardware/bd/rebuild.tcl`（`-tclargs --bitstream`），XSim 自测：`scripts/sim-pl.ps1`。
- 结果：WNS `+4.283 ns`、WHS `+0.098 ns`，408 LUT/510 FF，无 BRAM/DSP。

### 本机 ASR 服务（`asr/`，仅 PC，不进板子）

- Python 3.12 + `uv`（已提交 `uv.lock`）+ FastAPI + `faster-whisper`。
- 默认 `large-v3` + CUDA `float16` + `beam_size=5`（自动检测 GPU）；CPU 可用但慢；`--model`/`ASR_MODEL` 覆盖。
- 接口：`GET /health`，`POST /v1/transcribe?language=auto|zh|en&rate=48000&channels=2&start_ms=...&window_ms=...`，body 为 raw S16LE PCM；服务端混成立体声→单声道、重采样到 16 kHz、转写并返回 UTF-8 JSON。
- 中文/英文支持；可选 `--extra gpu` 安装 CUDA 运行库（`nvidia-cublas-cu12`、`nvidia-cudnn-cu12`）。
- 测试：`asr/tests/` 84 个 pytest（mock 后端）。

## 快速开始

要求：Go 1.24+、Node/npm、Wails v2、WebView2（Win11 自带）、NSIS（仅安装包）、ffmpeg（多格式解码）、`uv`（本机 ASR 服务）、PowerShell 7（脚本）、GNU `make` 与 `gh`（Make 目标）。

### Make 快捷命令

根目录 `Makefile` 统一封装 `scripts/` 下的构建/测试/上板脚本和 CI 产物下载：

```bash
make help          # 列出全部目标
make build         # Windows 客户端 + audio-e2e（scripts/build.ps1）
make verify        # Go 测试 + 前端构建（scripts/verify.ps1）
make pl            # Vivado 一键建工程到 build/vivado 并综合/实现/出 bitstream+XSA（= make vivado）
make sim           # PL audio_ctrl XSim 门禁（scripts/sim-pl.ps1，要求 TEST_PASS）
make build-board   # 交叉编译 audio-noded（linux/arm）并暂存进 meta-audio layer
make deploy        # 开发部署 audio-noded 到板卡并重启服务（scripts/deploy-board.ps1）
make e2e           # 板卡 UDP 验收（scripts/e2e-board.ps1，结果写 artifacts/acceptance/）
make verify-sim    # verify + XSim
make verify-board  # verify + 上板验收
make clean         # 删除全部本地构建产物（build/、dist/、Wails 输出、暂存的 audio-noded）
make clean-image   # 只删某个产物：clean-client / clean-hardware / clean-image / clean-sim / clean-pl / clean-dist / clean-wails / clean-board
```

可覆盖变量：`BOARD=192.168.7.2`、`BOARD_USER=amd-edf`、`NODED_BIN=dist/audio-noded`、`PRESET=bypass`、`DEPLOY_ARGS=`、`E2E_ARGS=`（透传脚本参数）、`PWSH=`、`VIVADO=`（默认 `vivado`）。

### 如何运行项目

1. **启动本机 ASR 服务（可选，字幕需要）**：客户端 `ASR 设置` 里选 `asr/` 文件夹后打开开关；或手动：
   `cd asr && uv run --frozen --extra gpu python server.py --host 0.0.0.0 --port 8765`。
   服务不可用不阻塞播放/EQ/降噪/频谱，只在字幕卡片提示。
2. **运行客户端**：先 `make build`，再启动 `cmd/audio-link/build/bin/audio-link.exe`。
   - **本地模式**：不需要板卡；选音频文件即可播放并使用滤波/人声/降噪/频谱/字幕。
   - **板卡模式**：板子 `192.168.7.2`，PC 网卡设 `192.168.7.1/24` 直连；板端 `audio-noded` 通过 `--asr-url http://192.168.7.1:8765` 调用 PC 的 ASR 服务。
3. **板端运行（二选一）**：
   - 正式镜像：烧录 `*.wic.xz` + 大写 `BOOT.BIN`（SW1=OFF/OFF），见 `docs/board-setup.md`。
   - 开发部署：`make build-board && make deploy` 把 `/usr/bin/audio-noded` 更新到已启动的板子并重启服务。
4. **上板验收**：`make e2e`；结果 JSON/WAV 写入 `artifacts/acceptance/`。

### 下载 CI 云端产物（幂等）

`make download*` 自动下载 `main` 上最新一次成功构建的产物，下载前先删除对应旧目录：

```bash
make download          # client + hardware + image
make download-client   # build/client/：audio-link.exe、audio-link-amd64-installer.exe
make download-hardware # build/hardware/audio-hardware-<n>/、build/hardware/audio-sdt/
make download-image    # build/image/：*.wic.xz、BOOT.BIN、SHA256SUMS（自动 sha256sum -c 校验）
```

### 发布 Release

现有 `release-client.yml` / `build-hardware.yml` / `build-image.yml` 在云端构建并把资产上传到同一个 GitHub Release；`make release` 把它们按顺序串起来，一条命令发布全部产物：

```bash
make release TAG=v0.1.0
# 1/3 release-client.yml  -> audio-link-windows-amd64.exe、安装包、SHA256SUMS.txt
# 2/3 build-hardware.yml  -> audio_routed.xsa、audio.xsa、时序/资源报告、audio-sdt.zip（等它成功后记下 run id）
# 3/3 build-image.yml     -> 用上一步的 hardware_run_id 构建并上传 *.wic.xz、BOOT.BIN、SHA256SUMS
# 结束打印 GitHub Release URL；任何一步失败立即停止
```

前提：两个自托管 runner 都在线（`zcap-vivado-win11` 需按 `docs/build-env.md` §2.5 手动启动，`zcap-edf-vm` 常驻）。可以只发一部分：

```bash
make release-client   TAG=v0.1.0   # 仅客户端（hosted，约 2–3 分钟）
make release-hardware TAG=v0.1.0   # 仅重打 PL 并上传硬件资产
make release-image    TAG=v0.1.0   # 仅镜像，SDT 用最新成功 build-hardware run（或 HARDWARE_RUN=<id>）
make release TAG=v0.1.0 HARDWARE_RUN=<id>    # 复用已有硬件 run，跳过 build-hardware（不重传硬件资产，镜像用其 SDT）
```

Release 页面文字：`release-client.yml` 首次创建 Release 时用 `gh release create --generate-notes`（本仓库直接提交到 main，自动生成通常只有 `Full Changelog` 链接；hardware/image 若先创建则写入 run 占位文案）。用 AI 写好 notes 后：把新版本一节写进仓库根目录的 `CHANGELOG.md`（Keep a Changelog 风格，`## [v0.1.0] - 日期`），然后 `make release-notes TAG=v0.1.0` 自动抽取该节作为 Release 正文（`gh release edit --notes-file`）；也可用 `NOTES=<md 文件>` 直接指定文件。抽出的副本在 gitignored 的 `build/` 下。

`git tag v0.1.0 && git push origin v0.1.0` 只自动触发 `release-client.yml`；硬件/镜像仍需手动 dispatch。

### 手动构建与测试（不用 Make）

```powershell
# 客户端（等价 scripts/build.ps1）
cd frontend
npm ci
npm run build
cd ../cmd/audio-link
wails build -platform windows/amd64 -nsis

# 板端守护进程（等价 scripts/build-board.sh）
bash scripts/build-board.sh
```

```bash
go test ./...              # 202 个 Go 测试，12 包
go vet ./...
cd frontend && npm run build
cd ../asr && uv run --frozen pytest -q   # 84 个 ASR 测试
```

产物：
- `cmd/audio-link/build/bin/audio-link.exe`
- `cmd/audio-link/build/bin/audio-link-amd64-installer.exe`
- `dist/audio-e2e.exe`（`scripts/build.ps1`）

更详细内容见：

- `specs/001-audio-studio/quickstart.md`
- `docs/build-env.md`（Win11 / Ubuntu EDF 两端的工具链、环境配置、Runner 启动与仓库变量）
- `docs/ci.md`（CI、Runner、产物下载命令）
- `docs/release.md`（发布流程：`make release`、各 workflow 产物清单、发布后校验与 release notes 要求）
- `docs/board-setup.md`（板卡接线、PHY、LED、镜像）
- `docs/pl.md`（PL 寄存器、引脚、重建/仿真）
- `specs/001-audio-studio/`（Spec Kit 规格/计划/任务/契约）

## 板端镜像

当前状态：`audio_routed.xsa`、PL 仿真/Vivado 实现已完成；`.wic.xz` + `BOOT.BIN` 已由自托管 `build-image` 构建并上传（`make download-image` 可取到 `build/image/`，含 `SHA256SUMS`）；**尚未烧卡上板验证**。

流程：新 XSA → SDT（含 PHY-3 dtsi）→ `gen-machine-conf` → `meta-audio` layer → EDF BitBake 生成 `.wic.xz` 与 `BOOT.BIN`；`BOOT.BIN` 大写放 SD FAT 根目录，SW1=OFF/OFF。

## 目录

```text
cmd/audio-link/            Windows 客户端（Wails 后端）
cmd/audio-noded/           板端守护进程
cmd/audio-e2e/             端到端测试 CLI
frontend/                  React + Vite + TypeScript 前端（输出到 cmd/audio-link/web）
internal/protocol/         ZAS1 协议编解码
internal/dsp/              滤波/FFT/STFT/人声/降噪/频谱
internal/board/            板端 UDP 服务、ASR 客户端、LED
internal/local/            客户端本地模式 DSP 引擎
internal/asr/              ASR HTTP 客户端
internal/audio/            ffmpeg/WAV/MP3 解码、winmm 播放
internal/client/           客户端 UDP/缓冲/状态
internal/pl/               audio_ctrl AXI-Lite `/dev/mem` 访问
asr/                       PC 本地 ASR 服务（Python/uv）
hardware/                  audio_ctrl RTL、HLS DSP 源/IP 工程与脚本、XDC、Vivado BD、仿真
linux/image/meta-audio/    新 Yocto layer（audio-noded、systemd、网络、SSH 公钥）
scripts/                   build/deploy/verify/sim 脚本
docs/                      构建环境、CI、板卡、PL 文档
specs/001-audio-studio/    Spec Kit 规格/计划/任务/契约
```

## 许可与归属

- 板卡事实来自 `ax7z020` 板级 skill（AX7Z020 非 B 版/AC7Z020）。
- 第三方工具/模型（若下载）不提交到仓库；公钥文件只包含 SSH 公钥。
