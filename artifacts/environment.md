# 开发环境预检

| 环境 | 已确认 |
|---|---|
| 主机 | Windows x64、PowerShell 7、Vivado 与 SDTGen 2026.2。工作区 `E:\Users\zizim\orca\workspaces` 映射为 `O:`，以缩短 Vivado 路径，登录时由 Run 注册表项恢复。 |
| 目标 | `xc7z020clg400-2`。已从 ALINX `course_s1/08_net_test` 原厂工程提取并读回 108 项板卡预设，包含 DDR3 和 MIO Bank 501 电压。 [项目板卡定义](../hardware/bd/boards/ax7z020_non_b/1.0/board.xml) · [PS7 预设](../hardware/bd/boards/ax7z020_non_b/1.0/preset.xml) |
| Linux 构建主机 | SSH 入口 `miku@192.168.159.150`（免密公钥登录）。原生 Ubuntu 24.04.5 LTS 虚拟机，x86-64，16 个逻辑 CPU、约 15 GiB 内存。150 GiB 虚拟磁盘已扩展至根文件系统，`df -hT` 显示 ext4 容量约 146 GiB；2026-12-22 镜像构建时可用 107 GiB。 |
| Linux 构建 | 主机依赖及 `en_US.UTF-8` 已就绪，AMD EDF `rel-v2026.2` 的 `default-edf.xml` 同步成功。`bitbake -p` 解析 6,380 个配方文件，0 个错误。已确认 `gen-machine-conf` 和三个 Xilinx layers 可用。 |
| 板卡 | 当前无实板。SD 启动、网口和采集性能验收留到有板时执行。 |

## Ubuntu EDF 预检结果

- EDF 根目录为 `~/Projects/ax7z020-edf-2026.2`。初始化脚本为 `sources/edf-init-build-env`，`BUILDDIR` 为 `sources/build`。
- BitBake 版本为 `2.18.0`。实际 `TMPDIR` 为 `sources/build/tmp`，所在文件系统是本地 ext4。`NATIVELSBSTRING` 为 `ubuntu-24.04`，已列入本次 EDF 的 `SANITY_TESTED_DISTROS`。
- `gen-machine-conf` 来自 `sources/sources/meta-xilinx/meta-xilinx-core/gen-machine-conf/`。`bitbake-layers show-layers` 返回 `meta-xilinx-core`、`meta-xilinx-standalone` 和 `meta-xilinx-standalone-sdt`。
- 首次解析被 AppArmor 的用户命名空间限制拦截。Ubuntu 虚拟机已加载 `/etc/apparmor.d/zcap-edf-bitbake`，仅对这份检出的 BitBake 授予 `userns`。复查系统级限制为 `1`，随后解析通过。日志保存于 EDF 根目录的 `sync.log`、`parse.log` 和 `layers.log`。
- 新机的板卡机器配置及 Linux 域设备树已生成。`gen-machine-conf` 启动原生工具构建时通过 `aa-exec -p zcap-edf-bitbake` 使用上述规则。内核模块链接及镜像验收见 T008、T020。

板卡来源的 SHA-256 为 `net_test.xpr` 的 `043f9bdc7131caa1d095f531eaa3316958cf393e2b8cb9226402f542b3156f76` 和 PS7 `.xci` 的 `a35b77b70538e0873408efb1115f19fd0909aa426d046d18efa5f6d3db55b0df`。

## EDF 构建配置（Ubuntu 侧，不在 git 中）

这些是 EDF `sources/build/conf/` 里的本机配置；重建虚拟机时按 [quickstart 预检](../specs/001-zynq-triggered-capture/quickstart.md#ubuntu-构建主机预检) 之后照下表重做即可。完整的从零步骤、clangd 数据库、构建产物位置和常见坑见 [docs/edf-ubuntu-setup.md](../docs/edf-ubuntu-setup.md)。EDF 根目录 `~/Projects/ax7z020-edf-2026.2` 本身不是本项目仓库，项目源码放在单独 clone 里。

| 文件 / 位置 | 配置 | 作用 |
|---|---|---|
| `~/Projects/undergraduate_design` | 本仓库的完整 `git clone`（`git@github.com:userzbb/undergraduate_design.git`）；Ubuntu 公钥 `ax7z020-ubuntu-vm` 已加到 GitHub 账号用于拉取/推送 | 代码源，`git pull/push` 都在这 |
| `sources/build/conf/bblayers.conf:55` | `  /home/miku/Projects/undergraduate_design/linux/image/meta-zcap \` | 把项目 layer 注册进 BitBake；`meta-zcap` 的配方用 `../../../../driver`、`../../../../app` 取源码，所以 `image/` 必须和 `driver/`、`app/` 同在 clone 的 `linux/` 下 |
| `sources/build/conf/local.conf:37` | `MACHINE ??= "amd-cortexa9thf-neon-common"`（2026-12-25 由 `qemuarm64` 改为 rootfs/Cortex-A9 机器；备份 `local.conf.bak-20261225`） | 不带 `MACHINE=` 时默认编根文件系统机器；`boot.bin` 仍需在命令前显式 `MACHINE=zynq-ax7z020-zcap` |
| `sources/build/conf/local.conf:357` | `IMAGE_INSTALL:append:amd-cortexa9thf-neon-common = " zcap"` | 把 `/usr/bin/zcap` 和 `zcap.ko` 装进 rootfs 镜像 |
| `sources/build/conf/local.conf:92` | `DISTRO ?= "amd-edf"` | EDF 发行版（默认值，未改） |
| `sources/build/conf/machine/zynq-ax7z020-zcap.conf`、`conf/dts/zynq-ax7z020-zcap/` | `gen-machine-conf` 从 XSA+SDT 生成，并纳入 `linux/image/zcap-system.dtsi` | 板卡机器与设备树配置 |
| `linux/driver/Makefile`（在仓库里） | `KERNEL_SRC ?=` 指向 EDF `.../linux-zynq_ax7z020_zcap-standard-build`；`CROSS_COMPILE ?=` 指向 Yocto 原生工具链；`ARCH ?= arm` | 脱离 BitBake 单独 `make` 模块、生成 clangd 数据库 |
| `/etc/apparmor.d/zcap-edf-bitbake` | 只给这份检出的 BitBake 授予 `userns` | Ubuntu 24.04 AppArmor 下 BitBake 解析/原生工具构建所需 |

在 Ubuntu 上构建（每个新终端先加载环境）：

```bash
cd ~/Projects/ax7z020-edf-2026.2/sources
source ./edf-init-build-env build

# 驱动 + 应用（默认 MACHINE=amd-cortexa9thf-neon-common）
bitbake zcap-module zcap

# SD 根文件系统镜像
bitbake edf-linux-disk-image

# 启动产物 boot.bin（必须显式指定板卡机器）
MACHINE=zynq-ax7z020-zcap bitbake packagegroup-boot-artifacts
```

产物：`sources/build/tmp/deploy/images/zynq-ax7z020-zcap/boot.bin`、`sources/build/tmp/deploy/images/amd-cortexa9thf-neon-common/edf-linux-disk-image-*.rootfs.wic(.xz)`。改完仓库代码不必搬进 EDF：BitBake 按 `bblayers.conf` 读 `~/Projects/undergraduate_design/linux/image/meta-zcap`，`bitbake -e zcap-module` 的 `FILESEXTRAPATHS`/`SRC_URI` 可核对源码位置。

> 2026-12-25 前 `local.conf` 的默认 `MACHINE` 是 `qemuarm64`，直接 `bitbake zcap-module` 会编错机器（慢且内核/工具链不同）；现已改为 `amd-cortexa9thf-neon-common`。
