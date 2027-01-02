# Quickstart: Zynq Audio Studio (`001-audio-studio`)

**Date**: 2027-01-02

所有命令在项目根目录（orphan 分支 `audio-link` 的 worktree）执行；路径用相对路径，不写死用户目录。

## 1. 离线测试（不依赖板子）

```bash
go test ./...
cd frontend && npm ci && npm run build && cd ..
```

- Go 测试覆盖协议黄金字节、流控、DSP、KWS Go 参考；首次 `go test ./...` 需要网络下载 Go 依赖（Wails、go-mp3、x/sys）。
- 前端/Wails 构建（Windows）：
  ```powershell
  go install github.com/wailsapp/wails/v2/cmd/wails@latest
  wails build -platform windows/amd64
  ```

## 2. 本地回环（无板子）

- 启动板端守护进程为本机回环模式（M1 实现后）：
  ```bash
  go run ./cmd/audio-noded --udp 127.0.0.1:9100 --software-kws
  ```
- 用无界面工具发 WAV 并收结果：
  ```bash
  go run ./cmd/audio-e2e --board 127.0.0.1:9100 --in samples/test.wav --out out/test_out.wav
  ```

## 3. 构建板端二进制与开发期部署

```bash
GOOS=linux GOARCH=arm GOARM=7 CGO_ENABLED=0 go build -o dist/audio-noded ./cmd/audio-noded
# 部署（需要板子可 SSH；仅部署，不用于实时音频链路）
scp dist/audio-noded amd-edf@192.168.7.2:/tmp/audio-noded
ssh amd-edf@192.168.7.2 'chmod +x /tmp/audio-noded && sudo /tmp/audio-noded --udp :9100 --software-kws'
```

## 4. 模型训练与导出（需要 Python/uv、PyTorch CPU、数据集）

```bash
cd ml
uv sync
uv run python download_dataset.py          # Google Speech Commands v2 → ml/data/
uv run python train_kws.py                 # 训练 + 量化 + 导出 models/kws/
uv run python export_npu.py                # 生成 weights.mem/bias.mem/npu_params_pkg.sv/test_vectors
uv run python verify_model.py              # int8 测试集 ≥85% + Go 测试向量一致性
```

模型与生成文件需提交：`models/kws/model.json`、`weights.mem`、`bias.mem`、`accuracy.json`、`test_vectors/`、`hardware/rtl/npu/npu_params_pkg.sv`。数据集与训练缓存不入库。

## 5. Vivado 工程与硬件产物（Windows + Vivado 2026.2）

```powershell
vivado -mode batch -source hardware/bd/rebuild.tcl -tclargs --bitstream
```

- 产出 `build/vivado/audio_routed.xsa`（含 bitstream）、`audio.xsa`、时序/资源报告。
- RTL 仿真（XSim）测试台 `hardware/sim/tb_audio_npu.sv`；向量 `.mem` 来自 `models/kws/test_vectors/`。
- 结果门槛：3 组 logits 逐字相等；WNS ≥0、无未约束内部端点；资源 LUT ≤45k、FF ≤90k、BRAM ≤100/140、DSP ≤40/220。

## 6. 新板级镜像（Ubuntu + AMD EDF 2026.2）

1. 先 `scripts/build-board.sh` 生成静态 `audio-noded` 并放到 `linux/image/meta-audio/recipes-apps/audio-noded/files/`（CI 同样执行）。
2. 用 `audio_routed.xsa` → SDT（`esw-xsa-to-sdt`）→ `gen-machine-conf` 生成机器配置；设备树 dtsi 设 GEM0 PHY 地址 3。
3. 构建：
   ```bash
   bitbake edf-linux-disk-image
   MACHINE=<board-machine> bitbake packagegroup-boot-artifacts
   ```
4. 产物：`edf-linux-disk-image-amd-cortexa9thf-neon-common.rootfs.wic.xz`、`BOOT.BIN`（deploy 的 `boot.bin` 改大写）、`SHA256SUMS`。
5. 烧录：`.wic.xz` 写入 SD 卡；`BOOT.BIN` 放 FAT 根目录；SW1 = OFF/OFF；上电。
6. 板端检查：
   ```bash
   systemctl status audio-noded
   ip addr show eth0          # 期望 192.168.7.2/24
   ```

## 7. 上板验收（PC 直连）

```powershell
# PC 网卡设为 192.168.7.1/24，网线直连板子
scripts/e2e-board.ps1 -Board 192.168.7.2
```

- 脚本调用 `audio-e2e` 生成/发送测试 WAV，保存输出与 `artifacts/acceptance/*.json`；覆盖流、滤波、人声、降噪、频谱、KWS、长稳与延迟。
- 详细门槛见 `docs/acceptance.md` 与 `spec.md` 的 Success Criteria。

## 8. CI/Release

- 托管 CI：`.github/workflows/ci.yml`（Go tests / frontend build / Windows exe artifact）。
- 硬件构建：`.github/workflows/build-hardware.yml`（自托管 Windows + Vivado；XSim + rebuild + SDTGen；artifact `audio-hardware-<n>`、`audio-sdt`）。
- 镜像构建：`.github/workflows/build-image.yml`（自托管 Ubuntu + EDF；先构建 `audio-noded`，再 bitbake；artifact `audio-edf-<n>`；可选 release tag）。
- 路径通过 runner 环境/仓库变量提供，详见 `docs/ci.md`。

## 9. 已知限制（验收/文档必须保留）

- KWS 是 10 词固定词表 + unknown，不是通用语音转文字。
- 人声提取是立体声中置掩蔽，不是 AI 音源分离；单声道源无效。
- 降噪是平稳噪声谱减，需先学习 1 s 噪声。
- 实时音频只走 UDP 直连；SSH 不参与实时链路。
- 最终交付必须使用新项目构建的 `BOOT.BIN` + `.wic.xz`，临时 SCP 二进制不算镜像验收。
