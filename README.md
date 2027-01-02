# Zynq Audio Studio

基于 **AX7Z020（非 B 版，`xc7z020clg400-2`）** + Windows 11 的实时音频处理、ASR 歌词字幕与板卡状态系统。

`main` 是新项目（Zynq Audio Studio，orphan 历史）；旧项目归档在 `archive/zynq-triggered-capture` 分支/tag，旧文档、旧驱动、旧 Vivado 工程不在 `main`。

## 先做这几步

1. 装依赖：Go 1.24+、Node/npm、Wails v2、ffmpeg、`uv`、PowerShell 7、GNU `make`、`gh`（Win11 自带 WebView2；仅安装包需要 NSIS）。
2. 构建客户端：`make build`
3. 启动客户端：运行 `cmd/audio-link/build/bin/audio-link.exe`
   - 本地模式：选音频文件即可播放，使用滤波/人声/降噪/频谱/字幕（字幕需要本机 ASR 服务）。
   - 板卡模式：板子 `192.168.7.2`，PC 网卡设 `192.168.7.1/24` 直连。
4. 启动本机 ASR 服务（可选，字幕需要）：
   `cd asr && uv run --frozen --extra gpu python server.py --host 0.0.0.0 --port 8765`
   或客户端 `ASR 设置` 选择 `asr/` 文件夹后打开开关。ASR 不可用不阻塞播放/EQ/降噪/频谱。

## 项目做什么

- **Windows 客户端** `audio-link.exe`：Go + Wails v2 + WebView2，前端 React 19 + Vite + TypeScript（`frontend/`）。
- **两种模式**：板卡模式通过 UDP 收发 48 kHz/16-bit/立体声 5 ms 音频块；本地模式复用同一套 Go DSP，winmm 播放，直接调本机 ASR HTTP 服务。
- **功能页**：连接与诊断、均衡与滤波、人声与降噪、实时频谱、歌词字幕、播放、系统（含硬件加速页）。
- **板端 `audio-noded`**（Go，Linux/ARM）：UDP `9100`/`9101`，`ZAS1` 协议（`internal/protocol`）；板端 DSP、ASR 客户端、4 颗 LED（`audio_ctrl` 0x40000000，低电平点亮）。
- **本机 ASR 服务**（`asr/`，仅 PC）：Python 3.12 + `uv` + FastAPI + `faster-whisper`，默认 `large-v3`，10 s 窗口 / 2 s 步进，中英文（`auto`/`zh`/`en`）。
- **音频解码**：内置纯 Go 解码 WAV/MP3；其他格式用 `ffmpeg`，统一输出 48 kHz stereo S16LE。

## 硬件加速（PL）

- 开关只在 `系统 → 硬件加速` 页：唯一总开关“启用板端硬件加速”，对应 CONFIG `FlagHWAccel`（flags bit4）；各工作台页只读显示状态，不放开关。
- PL 端由 **Vitis HLS 生成 IP + Vivado BD 集成**，加速除 ASR 外的全部 DSP：STFT/ISTFT、人声提取、降噪、6 段 biquad、频谱；ASR（Whisper）仍在 PC。
- 总线：控制面 AXI4-Lite（`audio_dsp` @0x40010000），数据面 AXI4-Stream + Xilinx AXI DMA（@0x40020000），PS7 `S_AXI_HP0`，`audio_ctrl` @0x40000000 不变。
- 状态标签：`PL 硬件加速中`、`PL 就绪（硬件加速未启用）`、`已启用，等待板端 PL`、`CPU 回退（板端处理器处理）`、`未启用（CPU 处理）`、`本地模式不适用（无板端 PL）`。
- 关闭、硬件不可用或运行异常时自动回退板端 Go CPU DSP（`internal/dsp` 保留）；旧板端忽略该位并显示处理器回退。

细节见 [`docs/hw-dsp.md`](docs/hw-dsp.md)、[`docs/hw-dsp-sw.md`](docs/hw-dsp-sw.md)、[`docs/board-setup.md`](docs/board-setup.md)。

## 常用命令

```bash
make help          # 列出全部目标
make build         # Windows 客户端 + audio-e2e
make verify        # Go 测试 + 前端构建
make hw-hls        # Vitis HLS core csim + csynth + 导出 IP
make pl            # 先 hw-hls，再 Vivado 建工程并综合/实现/出 bitstream+XSA
make sim           # PL XSim 门禁（audio_ctrl + audio_dsp wrapper 协议）
make build-board   # 交叉编译 audio-noded（linux/arm）
make deploy        # 开发部署 audio-noded 到板卡并重启服务
make e2e           # 板卡 UDP 验收（结果写 artifacts/acceptance/）
make verify-sim    # verify + XSim
make verify-board  # verify + 上板验收
make clean         # 删除全部本地构建产物
```

可覆盖变量：`BOARD=192.168.7.2`、`BOARD_USER=amd-edf`、`NODED_BIN=dist/audio-noded`、`PRESET=bypass`、`DEPLOY_ARGS=`、`E2E_ARGS=`、`PWSH=`、`VIVADO=`。

### 下载 CI 产物

```bash
make download          # client + hardware + image
make download-client   # build/client/：audio-link.exe、安装包
make download-hardware # build/hardware/：audio-hardware-<n>/、audio-sdt/
make download-image    # build/image/：*.wic.xz、BOOT.BIN、SHA256SUMS（自动校验）
```

### 发布 Release

```bash
make release TAG=v0.1.0         # 客户端 + 硬件 + 镜像（依次执行 3 个 workflow）
make release-client TAG=v0.1.0  # 仅客户端
make release-hardware TAG=v0.1.0
make release-image TAG=v0.1.0
make release TAG=v0.1.0 HARDWARE_RUN=<id>  # 复用已有硬件 run
```

Release 文字写入根目录 `CHANGELOG.md` 对应小节，再执行 `make release-notes TAG=v0.1.0`；流程和产物清单见 [`docs/release.md`](docs/release.md)。

### 不用 Make

```powershell
# 客户端
cd frontend; npm ci; npm run build
cd ../cmd/audio-link; wails build -platform windows/amd64 -nsis

# 板端守护进程
bash scripts/build-board.sh
```

```bash
go test ./...
go vet ./...
cd frontend && npm run build
cd ../asr && uv run --frozen pytest -q
```

产物：
- `cmd/audio-link/build/bin/audio-link.exe`
- `cmd/audio-link/build/bin/audio-link-amd64-installer.exe`
- `dist/audio-e2e.exe`

## 板端镜像状态

- 已有 `audio_routed.xsa`、PL 仿真/Vivado 实现、`.wic.xz` + `BOOT.BIN`（`make download-image` 可取到 `build/image/`）。
- **尚未烧卡上板验证**。
- 流程：XSA → SDT（含 PHY-3 dtsi）→ `gen-machine-conf` → `meta-audio` layer → EDF BitBake → `.wic.xz` + `BOOT.BIN`；`BOOT.BIN` 大写放 SD FAT 根目录，SW1=OFF/OFF。

## 目录

```text
cmd/audio-link/            Windows 客户端（Wails 后端）
cmd/audio-noded/           板端守护进程
cmd/audio-e2e/             端到端测试 CLI
frontend/                  React + Vite + TypeScript 前端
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

## 文档入口

- [`specs/001-audio-studio/quickstart.md`](specs/001-audio-studio/quickstart.md) — 快速上手
- [`docs/build-env.md`](docs/build-env.md) — Win11 / Ubuntu EDF 工具链、Runner、仓库变量
- [`docs/ci.md`](docs/ci.md) — CI、Runner、产物下载
- [`docs/release.md`](docs/release.md) — 发布流程
- [`docs/board-setup.md`](docs/board-setup.md) — 板卡接线、PHY、LED、镜像
- [`docs/pl.md`](docs/pl.md) — PL 寄存器、引脚、重建/仿真
- [`docs/hw-dsp.md`](docs/hw-dsp.md) — 硬件 DSP 契约、定点模型、黄金向量

## 许可与归属

- 板卡事实来自 `ax7z020` 板级 skill（AX7Z020 非 B 版/AC7Z020）。
- 第三方工具/模型（若下载）不提交到仓库；公钥文件只包含 SSH 公钥。
