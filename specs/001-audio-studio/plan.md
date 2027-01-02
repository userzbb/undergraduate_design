# Implementation Plan: Zynq Audio Studio

**Branch**: `main`（另保留归档分支 `archive/zynq-triggered-capture`） / Spec Kit feature `001-audio-studio`  
**Status**: software/PL implemented; board image build + real-board verification pending

## Summary

Zynq-7000（AX7Z020 非 B）+ AMD EDF 的实时音频系统：Windows 客户端（Go/Wails v2 + React/Vite/TypeScript）选择音频文件，经 UDP `ZAS1` 发给板端 `audio-noded` 做 biquad/EQ、人声提取、降噪、频谱并通过 UDP 回传播放；同一客户端支持无板子的“本地模式”，复用 Go DSP 并直接调用 PC 本地 ASR 服务。ASR 服务（FastAPI + faster-whisper，GPU `large-v3`）在 PC 上运行，支持中文/英文、模型切换、10 s/2 s 窗口；客户端可配置 `asrDir` 一键启动/停止。PL 包含 `audio_ctrl`（AXI4-Lite LED/ID/VERSION）与硬件加速 DSP 引擎 `audio_dsp_top`（Vitis HLS C++ 核心生成 IP，经 Vivado BD 集成；AXI4-Lite 控制 @0x40010000 + AXI4-Stream/AXI DMA 数据面 @0x40020000，保留 CPU 回退）。CI 使用托管 runner 构建客户端 exe/NSIS，自托管 runner 构建 Vivado 与 EDF 镜像。

## Technical Context

- **Board**: AX7Z020 非 B（xc7z020clg400-2），1 GB DDR3，GEM0 PHY KSZ9031 地址 3（实测），LED1..4=J14/K14/J18/H18（Bank35，低有效），SD 启动 SW1=OFF/OFF，`BOOT.BIN` 大写；板 IP 192.168.7.2/24、PC 直连 192.168.7.1/24。
- **PL**: `audio_ctrl` AXI4-Lite @0x40000000（ID 0x41554449、VERSION 0x00010000、LEDS 0x000C），Vivado 2026.2 + XSim；DSP 加速 `audio_dsp_top` 由 Vitis HLS C++ 核心（`ap_fixed`/`hls::stream`/`hls::task`）通过 `vitis-run --mode hls`/`v++ --mode hls` 导出 IP + 薄 SystemVerilog 契约 wrapper，经 Vivado BD 集成（AXI4-Lite @0x40010000 + AXI DMA @0x40020000）。
- **Board software**: Go `audio-noded`（UDP ZAS1、DSP、ASR HTTP 客户端、`/dev/mem` `audio_ctrl`、LED、systemd）。
- **PC client**: Wails v2 + React 19 + Vite 8 + TypeScript 7；ffmpeg 解码多格式；winmm 播放；Go DSP 本地模式；`settings.json` + localStorage 持久化；Magpie 风格 UI。
- **ASR service**: Python 3.11+ / uv / FastAPI / faster-whisper / numpy；CUDA 12 + cuDNN 9（`gpu` extra 的 nvidia wheels + `cuda_runtime.py`）；默认 `large-v3` float16 beam5；`/health` 与 `/v1/transcribe`。
- **CI**: `ci.yml`（GitHub 托管 Ubuntu/Windows：go vet/test、frontend build、ASR pytest、wails build -nsis、artifact）；`release-client.yml`（tag `v*`/dispatch → GitHub Release exe+安装包+SHA256SUMS）；`build-hardware.yml`/`build-image.yml`（自托管，手动，仓库变量配置，不写死路径/ID）。
- **No KWS/NPU**: 已按用户选择架构 B 移除；旧 KWS/模型/NPU 设计不在主线。

## Constitution Check

- 证据优先：测试/仿真/实板分开；未运行不声称通过。
- 不写死路径/ID：机器路径、runner 标签、`asrDir`、下载 run ID 均参数化/动态获取。
- 公开仓库只提交公钥，不提交私钥/密码/模型权重。
- 板级事实以 `ax7z020` skill 为准。

## Project Structure

```text
cmd/audio-link/        Wails 客户端入口 + settings + ASR service manager
cmd/audio-noded/       板端守护进程（Linux/ARM）
cmd/audio-e2e/         上板/回环验收 CLI
frontend/              React + Vite + TS + Wails 前端（tokens/组件/页面/预览后端）
internal/protocol/     ZAS1 头/包/配置/状态/频谱/ASR_RESULT/校验/测试
internal/board/        板端 UDP 服务、重排、ASR 窗口（10 s/2 s）、配置、LED
internal/dsp/          biquad、FFT、STFT、人声提取、降噪、音量/统计
internal/asr/          Go ASR HTTP 客户端（30 s 超时）
internal/client/       板卡模式 PC 引擎/抖动缓冲/事件
internal/local/        PC 本地模式引擎（复用 DSP，10 s/2 s ASR，文本合并）
internal/audio/        WAV/MP3/ffmpeg 解码、重采样、winmm
asr/                   PC 本地 ASR 服务（FastAPI/faster-whisper/uv/pytest）
hardware/              audio_ctrl RTL、HLS DSP 源/IP 工程与脚本、XDC、Vivado BD/Tcl、XSim testbench
linux/image/meta-audio/ Yocto layer（audio-noded recipe/systemd/network/SSH/DTS）
scripts/               build-board(.sh/.ps1)、deploy-board、verify、sim-pl、e2e-board
docs/                  ci.md、board-setup.md、pl.md、协议/使用说明
specs/001-audio-studio/ 当前 Spec Kit 产物（本目录）
```

## Contracts

- `contracts/udp-protocol.md`：ZAS1 包头 32 B、AUDIO/CONFIG/ACK/STATUS/SPECTRUM/ASR_RESULT(1024 B)/CONTROL/PING/PONG。
-- `contracts/pl-registers.md`：PL `audio_ctrl` 寄存器与 4-LED 状态表（无 NPU）。
- `data-model.md`、`research.md`、`quickstart.md`、`tasks.md`。

## Phases & Status

| Phase | Scope | Status |
|---|---|---|
| 0 | 新 orphan 分支、Spec Kit、spec/plan/contracts/tasks | Done |
| 1 | ZAS1 协议、Config/Presets/ASR_RESULT/ACK/Status 测试 | Done |
| 2 | 板端 `audio-noded`：DSP/人声/降噪/频谱/ASR 10 s/2 s/LED/`/dev/mem` | Done（70+ 测试；窗口 10 s/2 s 合并 `71441f5`） |
| 3 | `asr/` 服务（zh/en、GPU large-v3、模型可选、84 pytest） | Done（`5a7adb1`；GPU 实测通过） |
| 4 | PC 客户端：React+TS Magpie UI、本地/板卡模式、ASR 管理/不可用解耦、持久化、173 测试 | Done（`e5e4eee`）；模型切换/10 s 本地窗口/文本合并 follow-up 进行中 |
| 5 | PL `audio_ctrl`：RTL/XDC/BD/XSA + XSim | Done（`135772e`；WNS +4.283 ns, WHS +0.098 ns） |
| 6 | 托管 CI exe+NSIS、ASR pytest、release-client | Done（CI 绿 `53287306710`；客户端 artifact 已下载；tag 发布未执行） |
| 7 | 新 `.wic.xz` + `BOOT.BIN` 构建、烧卡、上板与 LED/UDP/ASR/音质验收 | **Pending** |
| 8 | 真实歌曲歌词准确率/延迟/长稳证据、旧 main 归档切换 | **Pending** |

## Open Work

1. `audio-pc` follow-up：ASR 模型切换（`large-v3` 默认；`large-v3-turbo/medium/small/base/tiny`）、本地 10 s/2 s 窗口、重叠字幕去重；合并后重新构建客户端。
2. 运行自托管 Windows/Ubuntu 或手工：`audio_routed.xsa` → SDT → `gen-machine-conf` → `meta-audio` layer BitBake → `.wic.xz` + `BOOT.BIN`；配好 runner 变量/标签（不写死）。
3. 烧卡并上板：串口启动、`audio-noded`、静态 IP/SSH、LED 16 组合、UDP 流、板卡模式调用本机 ASR、真实中文/英文歌曲字幕测试；定位“板卡模式不好听”的原因。
4. 在合适 tag（如 `v0.1.0`）运行 `release-client.yml` 发布 exe+安装包。
