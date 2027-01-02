# Quickstart — 验收入口

命令为实现接口。运行环境和相应程序就绪后执行，按 [实现任务](tasks.md) 记录证据。下面的预期结果属于验收目标。

## 0. 硬件工程重建

在 Vivado 2026.2 中从仓库源码重建工程，输出到 `build/vivado/`。需要带 bitstream 的 XSA 时追加 `-tclargs --bitstream`。

```powershell
vivado -mode batch -source hardware/bd/rebuild.tcl
vivado -mode batch -source hardware/bd/rebuild.tcl -tclargs --bitstream
```

工作区映射、`[Common 17-354]`/`[Common 17-1257]` 报错说明、每个产物的重建命令和对应技能，见 [构建产物与重建入口](../../docs/build-artifacts.md)。

## 1. 环境与启动

### Ubuntu 构建主机预检

当前构建机的 SSH 入口为 `miku@192.168.159.150`，已配置免密公钥登录。在全新的 Ubuntu 24.04 LTS 虚拟机安装主机依赖。以下命令在 Ubuntu 的 Bash 中执行；从 Windows 连接当前构建机时先运行 `ssh miku@192.168.159.150`。全部本机手工配置（含 clone、`bblayers.conf`/`local.conf`、SDT、clangd 数据库、常见坑）汇总在 [docs/edf-ubuntu-setup.md](../../docs/edf-ubuntu-setup.md)。

```bash
sudo apt-get update
sudo apt-get install --no-install-recommends \
  build-essential ca-certificates chrpath cpio curl debianutils diffstat \
  device-tree-compiler file gawk git iproute2 libegl1 locales lz4 openssh-client \
  python3 python3-git python3-jinja2 python3-pexpect python3-pip python3-subunit \
  python3-yaml repo rsync socat texinfo tmux unzip util-linux wget xz-utils zstd
sudo locale-gen en_US.UTF-8
export LANG=en_US.UTF-8 LC_ALL=en_US.UTF-8

edf_root="$HOME/Projects/ax7z020-edf-2026.2"
mkdir -p "$edf_root/sources"
cd "$edf_root/sources"
repo init -u https://github.com/Xilinx/yocto-manifests -b rel-v2026.2 -m default-edf.xml
repo sync -j"$(nproc)"
```

在干净的 Bash 中加载 EDF 环境。后续 `gen-machine-conf` 和 BitBake 命令沿用同一个已初始化的 shell，新会话需重新加载。

```bash
export LANG=en_US.UTF-8 LC_ALL=en_US.UTF-8
edf_root="$HOME/Projects/ax7z020-edf-2026.2"
source "$edf_root/sources/edf-init-build-env" "$edf_root/sources/build"
command -v bitbake gen-machine-conf
edf_tmpdir=$(bitbake-getvar --value TMPDIR) && (
  set -e
  test "${edf_tmpdir#/}" != "$edf_tmpdir"
  edf_fs_path="$edf_tmpdir"
  while [ ! -d "$edf_fs_path" ]; do edf_fs_path=$(dirname "$edf_fs_path"); done
  findmnt -T "$edf_fs_path"
  df -h "$edf_fs_path"
)
bitbake-getvar --value NATIVELSBSTRING
bitbake-getvar --value SANITY_TESTED_DISTROS
bitbake -p
bitbake-layers show-layers
```

在 [环境记录](../../artifacts/environment.md) 登记初始化路径、实际 `TMPDIR`、文件系统与剩余容量、解析结果和 layers。确认 `TMPDIR` 位于 Linux 本地文件系统，且已加载 `meta-xilinx-core`、`meta-xilinx-standalone` 与 `meta-xilinx-standalone-sdt`。构建前按选定的 `MACHINE` 再检查 EDF 的 `--env-check` 资源报告。

若 `bitbake -p` 报告 `User namespaces are not usable by BitBake`，并且 Ubuntu 内核日志确认是 AppArmor 拒绝，可为当前检出的 BitBake 加载专用规则。以下命令用于全新主机，路径来自同一个已初始化的 EDF shell。加载后重新运行解析与 layer 检查。 [Ubuntu 24.04 发布说明](https://discourse.ubuntu.com/t/ubuntu-24-04-lts-noble-numbat-release-notes/39890#unprivileged-user-namespace-restrictions) · [Yocto 邮件列表](https://lists.yoctoproject.org/g/poky/message/13608)

```bash
(
  set -eu
  bitbake_path=$(realpath "$(command -v bitbake)")
  test -x "$bitbake_path"
  profile_path=/etc/apparmor.d/zcap-edf-bitbake
  sudo test ! -e "$profile_path"
  sudo tee "$profile_path" >/dev/null <<EOF
abi <abi/4.0>,
include <tunables/global>

profile zcap-edf-bitbake "$bitbake_path" flags=(unconfined) {
  userns,
}
EOF
  sudo apparmor_parser -a -T "$profile_path"
)
```

若直接运行 `bitbake -p` 已通过，但 `gen-machine-conf` 构建原生工具时仍在 `bb.utils.disable_network` 写入 `uid_map` 失败，先确认内核日志有对应的 AppArmor 拒绝记录。确认本构建目录空闲后运行 `bitbake -m` 关闭旧的 BitBake 服务，再用 `aa-exec -p zcap-edf-bitbake -- gen-machine-conf ...` 执行原来的机器生成命令，使它启动的 BitBake 服务和 worker 使用上面的规则。

### 镜像与板端启动

在 Windows 使用 SDTGen 2026.2 从带 bitstream 的 XSA 生成 SDT，纳入 `linux/image/zcap-system.dtsi`。在 Ubuntu 上 `git clone` 本仓库到 `~/Projects/undergraduate_design`（勿把源码拷进 EDF 目录），把 `linux/image/meta-zcap` 加入 EDF 的 `conf/bblayers.conf`，并在 `conf/local.conf` 设置 `MACHINE ??= "amd-cortexa9thf-neon-common"` 与 `IMAGE_INSTALL:append:amd-cortexa9thf-neon-common = " zcap"`。在 EDF 环境生成板卡机器配置；用板卡机器构建启动产物，用 Cortex-A9 通用机器构建根文件系统。登记镜像、内核、XSA、工具版本和 PS7 板级配置来源；本机已做的配置清单见 [artifacts/environment.md](../../artifacts/environment.md#edf-构建配置ubuntu-侧不在-git-中)。 [镜像构建目标](../../README.md#4-linux-镜像)

**推荐使用 CI/Release，不在本地保留 `build/`：**

1. GitHub 仓库 `Actions → Build EDF image (self-hosted) → Run workflow`（或 `gh workflow run build-image.yml --ref main`）；runner 在 Ubuntu VM 上执行 `bitbake edf-linux-disk-image` 和 `MACHINE=zynq-ax7z020-zcap bitbake packagegroup-boot-artifacts`。
2. 下载 artifact `zcap-edf-<run_number>`（包含 `.wic.xz`、`BOOT.BIN`、`SHA256SUMS`）：

```powershell
gh run download <RUN_ID> -D build/release
# 产物在 build/release/zcap-edf-<n>/
xz -d build\release\zcap-edf-<n>\edf-linux-disk-image-amd-cortexa9thf-neon-common.rootfs.wic.xz
```

固定版本可直接下载 [v1.1.0-board-verified](https://github.com/userzbb/undergraduate_design/releases/tag/v1.1.0-board-verified)（最新版见 Releases）。runner 配置见 [docs/ci.md](../../docs/ci.md)。

仅在需要本地诊断时手工构建：

```bash
cd ~/Projects/ax7z020-edf-2026.2/sources
source ./edf-init-build-env build
bitbake edf-linux-disk-image                                # 默认 MACHINE=amd-cortexa9thf-neon-common
MACHINE=zynq-ax7z020-zcap bitbake packagegroup-boot-artifacts
```

用 `.wic` 烧录 MicroSD（SW1 1/2 OFF/OFF，断电拨档）后，还必须把同一来源的 `BOOT.BIN`（新 artifact/Release 已是大写名；v1.1.0 及更早 Release 与本地手工构建的 deploy 文件叫 `boot.bin`，复制后改名）复制到 SD 卡 FAT 分区根目录，否则 BootROM 找不到启动镜像（通用机器镜像不含板级 `BOOT.BIN`）。`BOOT.BIN` 也可用于 QSPI 烧写或 JTAG 一次性启动。

板端经 Mini USB 串口观察 Linux（115200 8N1），默认用户 `amd-edf`，首次串口登录会要求修改密码（root 账户锁定）；镜像 recipe 已内置板端静态地址 `eth0=192.168.7.2/24` 与 Windows 主机 SSH 公钥。电脑设 `以太网=192.168.7.1/24` 后执行 `ping 192.168.7.2`、`ssh amd-edf@192.168.7.2`。板载 KSZ9031 PHY 的 MDIO 地址实测为 **3**（地址 1 无应答）。板端执行 `uname -a`、`ip -br addr`、`lsmod | grep zcap`、`ls -l /dev/zcap0`。 [板卡资料](../../.agents/skills/ax7z020/references/board.md)

## 2. 连续采集 SC-001

电脑先执行 `python -m host.zcap_host listen --port 5000 --out artifacts/us1/receiver.json`。板端执行 `zcap run --mode ramp --samples 1048576 --dest 192.168.7.1:5000 --out /tmp/zcap-us1`。结束并取回板端 `status.json` 后，执行 `python -m host.zcap_host compare --receiver artifacts/us1/receiver.json --board-status artifacts/us1/status.json`。

期望 4,096 个块和 1,048,576 个值均匹配的样本，无重复或缺失。用 `zcap stop` 停止一次持续采集并重开，核对会话 ID 和起始索引。

## 3. 跨块事件 SC-002

分别以 2,047 和 2,048 为 `--pulse-index`，板端执行 `zcap run --mode pulse --pulse-index <index> --threshold 0 --pre 1024 --post 1024 --timeout-ms 2000 --out /tmp/zcap-event-<index>`。取回目录后，运行 `python -m host.zcap_host event --dir artifacts/event --expect-pulse-index <index> --plot`。

每个完整事件应包含 2,049 个样本，触发位于零基位置 1,024。继续验证零窗口、历史不足、超时、取消和窗口缺口。异常会话只生成终态统计，无有效事件文件。

## 4. 恢复和性能 SC-003/004

- 电脑制造一次接收缺口并恢复，取回板端统计，确认是传输缺失。然后在板端暂停读者制造过载，确认是采集故障。清除注入并重开后，首个完整块应在 5 秒内到达电脑。
- 在稳定链路运行 `zcap run --mode ramp --duration 61 --dest 192.168.7.1:5000 --out /tmp/zcap-bench`，以板端实际采集时间核对至少 60 秒。用 `compare` 复核接收数和平均有效吞吐应达到 0.99 MS/s，收齐所有成功采集的样本。
- 归档链路状态、命令、板端 CPU 快照、计数、恢复时间及仿真/上板结果。测试过程可从证据中复现。
