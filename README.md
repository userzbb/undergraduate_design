# AX7Z020 数字采集与触发记录系统

基于 **ALINX AX7Z020 非 B 版（AC7Z020，`xc7z020clg400-2`）** 的 Zynq-7000 嵌入式 Linux 数据采集与触发记录系统。

系统在 PL 内产生确定性的数字测试信号，通过 AXI DMA S2MM 写入板载 DDR；Linux 驱动把 DMA 缓冲交接给用户态，板端程序完成连续采集、阈值触发前后窗口记录和 UDP 直播，电脑端负责校验数据、结算缺失并绘图。整个项目按 Spec Kit 的 Spec-Driven Development（SDD）流程维护。

## 当前状态

已完成并离线验证：

- PL 采集核、RTL 自检仿真、Vivado 2026.2 块设计、综合、布局布线、bitstream 和 XSA。
- 100 MHz 时序通过：WNS `+2.014 ns`、WHS `+0.036 ns`，未约束内部端点为 0。
- 从仓库源码可重建 Vivado 工程：`verify_rebuild: PASS`，重建 `zcap.bd` 与基线逐字节一致。
- Linux DMAengine 驱动、板端应用、设备树片段、Yocto layer 源码及 ARM 交叉编译。
- EDF 2026.2 镜像：`boot.bin`、含 `zcap` 与 `zcap.ko` 的 `edf-linux-disk-image` `.wic`/`.wic.xz`（构建机 `miku@192.168.159.150`）。
- 主机接收程序、触发窗口 C 测试、Python 单元测试和验收入口脚本。
- Git 管理和远程仓库交付；生成物、日志和镜像不纳入 Git。

实板已验证（2027-01-02，AX7Z020 非 B）：

- 补 `BOOT.BIN` 到 SD 卡 FAT 分区后，FSBL → U-Boot → Linux（`6.18.40-xilinx-g85261a88dc95`）正常启动；串口登录用户 `amd-edf`，`zcap` 模块加载、`/dev/zcap0` 创建成功。
- 网口：实测板载 KSZ9031 PHY 的 MDIO 地址为 **3**（地址 1 无应答），`eth0` 链路 `1 Gbps/Full`；镜像内置 systemd-networkd 静态 IP `192.168.7.2/24` 与 SSH 公钥，电脑 `192.168.7.1/24` 直连 ping 2 ms、SSH 免密登录成功。
- 修复驱动异常终止：overflow 后 `zcap_finish(abort)` 先写 `CMD_CLEAR` 清空 PL full FIFO，再 `dmaengine_terminate_sync`，同一板子可“正常→overflow→再次采集”。
- SC-001 PASS：4096 帧 / 1,048,576 样本，缺失 0、重复 0、值错误 0；`zcap stop` 后重开会话 ID 不同、重新从 0 开始。
- SC-002 PASS：`pulse-index 2047/2048` 均得到 2049 样本事件、触发偏移 1024。
- SC-003 PASS：板端 `capture_error/overflow`（`capture_errors=1`）、主机丢帧 `missing_frames=1`（`capture_errors=0, tx_errors=0`）、清除后重启首个有效块 0.9812 s。
- SC-004 PASS：61.0048 s、238,282 帧、999,924 samples/s、缺失 0、板端 CPU busy 21.36%。

详细证据和限制见 [verification.md](artifacts/verification.md) 与 [environment.md](artifacts/environment.md)。

## 系统架构

```text
PL: zcap_core (100 MHz, 1 MS/s)
  ramp/pulse 源 -> 256 样本分帧 (1,056 B) -> AXI4-Stream
        |                                      |
        |  AXI4-Lite MMIO                      v
        +-----------------------> AXI DMA S2MM Scatter-Gather
                                               |
PS7 M_AXI_GP0 ---- 控制寄存器                   v
PS7 S_AXI_HP0 <---- DDR -> Linux /dev/zcap0 -> zcap 应用
                                               |  UDP 直播
                                               v
                                      host/zcap_host.py
```

关键参数：

| 项目 | 值 |
|---|---|
| 器件 | `xc7z020clg400-2`，AX7Z020 非 B 版 |
| PL 时钟 | 100 MHz（PS FCLK0） |
| 采样率 | 1 MS/s |
| 每帧样本数 | 256，样本格式 `s16 value + u16 flags` |
| 帧长 | 1,056 字节（32 字节头 + 256 × 4 字节样本） |
| 采集核 AXI-Lite 基址 | `0x4000_0000` |
| AXI DMA AXI-Lite 基址 | `0x4040_0000` |
| DMA 接收 | AXI DMA S2MM Scatter-Gather，DMA specifier `1` |
| 中断 | S2MM 完成中断接 PS7 `IRQ_F2P` |
| 控制台 | UART1，MIO48/49，115200 8N1 |
| 网口 | PS GEM0，RGMII，板载 KSZ9031RNX，MDIO 地址 3（上板实测；地址 1 无应答） |
| 设备树节点 | `compatible = "ax7z020,zcap-1.0"`，`dma-names = "rx"` |

## 文档

- [选题汇报](docs/选题汇报.md)：课题背景、目标、系统方案、当前基础和预期成果。
- [SDD 功能规格](specs/001-zynq-triggered-capture/spec.md)：需求、用户故事和成功标准。
- [验收入口](specs/001-zynq-triggered-capture/quickstart.md)：板端与主机端命令。
- [构建产物说明](docs/build-artifacts.md)：本地 `build/` 下每个产物的重建命令；发布/烧录产物优先从 GitHub Release 或 Actions artifact 获取，见 [docs/ci.md](docs/ci.md)。
- [验证记录](artifacts/verification.md)：当前已有的验证证据和限制。

## 仓库结构

```text
hardware/
  rtl/                 PL 采集核和 IP 封装顶层
  sim/                 RTL 自检 testbench
  bd/                  Vivado 重建脚本、块设计 Tcl 和 AX7Z020 板卡预设
linux/
  driver/              DMAengine 平台驱动、UAPI 和 Makefile
  app/                 板端采集、触发窗口、UDP 与终态报告程序
  image/               EDF 设备树片段和 meta-zcap Yocto layer
host/                  电脑端 UDP 接收、实时浏览器上位机、比较、事件校验和绘图
scripts/               离线/板端验收入口与 RTL 仿真入口
tests/                 主机 Python 测试和 C 窗口测试
specs/
  001-zynq-triggered-capture/
                       SDD 功能规格、计划、数据模型、接口、任务和 quickstart
docs/                  项目说明与汇报文档
artifacts/             环境、验证记录和实验证据说明
.specify/, .omp/       Spec Kit 工作流、模板和 OMP 命令
```

## 构建环境

| 部分 | 要求 |
|---|---|
| 硬件工程 | Windows/Linux + Vivado 2026.2（已使用 2026.2 验证） |
| SDT 与 Linux 镜像 | Windows 上运行 SDTGen 2026.2，Ubuntu 24.04 LTS 虚拟机原生运行 AMD EDF 2026.2 / Yocto |
| 板端交叉编译 | ARM Linux 交叉编译器；已使用 `xilinx_v2026.2` 内核树 |
| 主机程序 | Python 3.11+，可用 `matplotlib` 绘图（可选） |
| 本地测试 | Python `unittest`、PowerShell 7、gcc（窗口测试） |

Ubuntu Server 最小安装即可。按验证指南安装主机依赖和同步 EDF，然后记录 BitBake 实际使用的本地文件系统、可用空间、元数据解析结果和 layers。 [Ubuntu 构建主机预检](specs/001-zynq-triggered-capture/quickstart.md#ubuntu-构建主机预检) · [当前环境](artifacts/environment.md)

## 快速开始

### 1. 重建 Vivado 工程

Vivado 2026.2 下执行：

```powershell
vivado -mode batch -source hardware/bd/rebuild.tcl
```

需要带 bitstream 的 XSA 时：

```powershell
vivado -mode batch -source hardware/bd/rebuild.tcl -tclargs --bitstream
```

主要输出位于本地 `build/vivado/`；带 bitstream 的 XSA 为 `build/vivado/zcap_routed.xsa`（本地构建生成，不纳入 Git；发布版见 GitHub Release 的 `zcap_routed.xsa`）。当前工程已生成并通过 `verify_rebuild: PASS`。

### 2. RTL 仿真

使用仓库内 testbench 和 Vivado XSim 2026.2：

```powershell
python scripts/simulate.py `
  --vivado-bin <Vivado安装目录>/bin `
  --ross <vivado-simulate-rtl技能目录>
```

历史离线运行结果为 `TEST_PASS`，详见 [verification.md](artifacts/verification.md)。

### 3. 离线测试

```powershell
pwsh -File scripts/acceptance.ps1 -Mode offline
```

该命令运行：

- `tests/test_host.py`：UDP 帧解码、乱序/重复/缺失统计、事件文件校验和本地回环；
- `tests/test_window.c`：2047/2048 跨 DMA 块边界、零窗口、历史不足和窗口缺口。

### 4. Linux 镜像

完成 [Ubuntu 构建主机预检](specs/001-zynq-triggered-capture/quickstart.md#ubuntu-构建主机预检) 后，在已初始化的 AMD EDF 2026.2 环境生成机器配置并构建镜像。

1. 用 SDTGen 从带 bitstream 的 XSA 生成 SDT，并加入 `linux/image/zcap-system.dtsi` 设备树片段。
2. 用 `gen-machine-conf` 生成 `zynq-ax7z020-zcap` 机器配置。
3. 将本仓库 clone 到 `~/Projects/undergraduate_design`，把 `~/Projects/undergraduate_design/linux/image/meta-zcap` 加入 EDF 的 `conf/bblayers.conf`（配方用相对路径取 `linux/driver`、`linux/app`，三者须同在一个 `linux/` 下）。在 `conf/local.conf` 设置 `MACHINE ??= "amd-cortexa9thf-neon-common"` 与 `IMAGE_INSTALL:append:amd-cortexa9thf-neon-common = " zcap"`；`zcap` 依赖 `zcap-module`，镜像会一并安装驱动，同时安装板端静态网络配置（`eth0 192.168.7.2/24`，systemd-networkd）和 `/home/amd-edf/.ssh/authorized_keys`（Windows 主机公钥）。当前机器上的完整配置与命令见 [artifacts/environment.md](artifacts/environment.md#edf-构建配置ubuntu-侧不在-git-中)。按顺序构建：

```bash
bitbake edf-linux-disk-image                                # 默认 MACHINE=amd-cortexa9thf-neon-common
MACHINE=zynq-ax7z020-zcap bitbake packagegroup-boot-artifacts
```

烧录 `.wic` 到 SD 卡后，必须把同一来源的 `BOOT.BIN`（Actions artifact / 新 Release 中已命名为 `BOOT.BIN`；v1.1.0 及更早 Release 和本地手工构建的 deploy 文件叫 `boot.bin`，复制后改名）复制到 SD 卡 FAT 分区根目录；`edf-linux-disk-image` 使用通用机器，不含板级 `BOOT.BIN`，缺它 BootROM 不会启动。板卡实测 PHY MDIO 地址为 3（设备树片段已改为 `ethernet-phy@3`）。

具体机器配置和当前构建环境见 [artifacts/environment.md](artifacts/environment.md) 与 [specs/001-zynq-triggered-capture/quickstart.md](specs/001-zynq-triggered-capture/quickstart.md)。**Ubuntu 上需要手工配置的全部内容（EDF 检出、AppArmor、代码 clone、SDT/机器配置、`bblayers.conf`/`local.conf`、clangd 数据库、构建命令与产物）见 [docs/edf-ubuntu-setup.md](docs/edf-ubuntu-setup.md)。**

### 5. 云端 / 自托管构建（推荐）

不需要本地保留 `build/`，也不需要手工 `scp` 取镜像：

- **GitHub Actions（自托管 runner）**：`Actions → Build EDF image (self-hosted) → Run workflow`。runner 在 Ubuntu VM 上执行 `bitbake edf-linux-disk-image` 与 `MACHINE=zynq-ax7z020-zcap bitbake packagegroup-boot-artifacts`，上传 artifact `zcap-edf-<run_number>`（含 `.wic.xz`、`BOOT.BIN`、`SHA256SUMS`）；填写 `release_tag` 时会附到已有 GitHub Release。
- **Vivado 自托管运行（Windows）**：`Actions → Build hardware bitstream (self-hosted Windows) → Run workflow` 生成 `zcap_routed.xsa` / 原始 `.bit` artifact；runner 需装 Vivado 2026.2 与标签 `self-hosted, Windows, X64, zcap-vivado`。
- **轻量托管 CI**：push/PR 自动运行 `tests/test_host.py`、`tests/test_window.c`、`tests/test_terminal.c` 编译检查（不产出镜像）。
- **固定版本烧录产物**：直接下载 [Latest Release](https://github.com/userzbb/undergraduate_design/releases/latest) 的 `.wic.xz` 与 `BOOT.BIN`（旧 Release 仍是 `boot.bin`）。
- 下载到本地到 `build/release/`：`gh run download <RUN_ID> -D build/release`（会生成 `zcap-edf-<n>/` 子目录）。runner 注册、路径和触发说明见 [docs/ci.md](docs/ci.md)。

### 实时上位机界面（浏览器）

`host/dashboard/` 是基于 Bun 的实时上位机：监听板端 UDP 流，浏览器显示实时波形（1,024–65,536 样本窗口，大窗口自动 min/max 包络）、帧/样本速率、唯一/缺失/重复/乱序/非法帧、ramp 值校验、触发 flag 计数和最近数据帧表。无第三方依赖。

```bash
bun run host/dashboard/server.ts --udp-port 5000 --http-port 8080
# 浏览器打开 http://localhost:8080
# 板端（sudo）：zcap run --mode ramp --duration 8 --dest 192.168.7.1:5000 --out /tmp/zcap
```

空闲 1.5 s 后收到新 session 会自动重置统计；实时吞吐实测 3,908 帧/s、1.00 MS/s、缺失 0、ramp 错误 0。

### 6. 上板验收（有板时）

按 [quickstart.md](specs/001-zynq-triggered-capture/quickstart.md) 执行：

- 连续采集 1,048,576 个样本并逐样校验；
- 在样本索引 2,047 和 2,048 处触发，保存前后窗口；
- 注入板端过载和接收中断，核对故障分类及 5 秒内恢复；
- 连续运行至少 60 秒，归档吞吐、CPU 和计数证据到 `artifacts/us1/`、`artifacts/us2/`、`artifacts/us3/`。

实板已验证 SD 启动、串口登录、`/dev/zcap0`、PHY 地址 3 与网口直连 ping 通；四项验收结果已记录在 `artifacts/us1/`、`artifacts/us2/`、`artifacts/us3/`（详见 `artifacts/verification.md`）。包含驱动恢复修复的最终镜像已重建并发布到 `v1.1.0-board-verified`；旧本地 `build/` 已清理，后续从 Release/CI 产物烧录。

## Spec Kit SDD 流程

项目使用 Spec Kit 1.5.0 原生 OMP 集成，流程为：

```text
/speckit.constitution
        ↓
/speckit.specify -> /speckit.clarify -> /speckit.plan
        ↓                                  ↓
/speckit.checklist -> /speckit.tasks -> Ubuntu EDF 主机预检 -> /speckit.implement
        ↓                                                        ↓
/speckit.converge                                            /speckit.thesis（最后一步）
```

工作流定义在 [.specify/workflows/speckit/workflow.yml](.specify/workflows/speckit/workflow.yml)，当前包含：

1. `specify`
2. `review-spec` 人工确认门
3. `plan`
4. `review-plan` 人工确认门
5. `tasks`
6. `review-linux-host` 确认 Ubuntu EDF 主机预检通过并已记录
7. `implement`
8. `review-implementation` 确认实现、验证和上板数据齐备
9. `thesis` 根据已完成的实现和真实证据撰写毕业论文

### 毕业论文阶段

`.omp/commands/speckit.thesis.md` 是最后一步的专用命令。它不会提前生成论文内容，而是强制检查：

- `tasks.md` 中是否还有未完成任务；
- `artifacts/us1/`、`artifacts/us2/`、`artifacts/us3/`、XSA、Linux 镜像和实测证据是否齐备；
- 每个功能需求和成功标准是否能追溯到源文件或实验记录。

任一条件缺失时，命令会停止并列出缺失项，不会编造测试数据、图表或结论。所有离线实现和实板数据完成后，再执行 `/speckit.thesis` 生成 `thesis/` 草稿和证据索引。

## 许可与归属

- 板卡事实来自 [AX7Z020 板级技能](.agents/skills/ax7z020/SKILL.md)。
- Vivado 工程、RTL、Linux 驱动、板端程序和主机软件为本项目源码。
- 原始 ALINX 工程和第三方工具仅作为构建依据，未将二进制文件提交到仓库。
