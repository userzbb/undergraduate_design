# Ubuntu EDF 与开发环境配置

这份文档列出**不在 git 里、但在 Ubuntu 构建机上必须配置一次**的全部内容。仓库 clone 只带源码和配方（`linux/`、`hardware/`、`specs/` 等），不会带 EDF 构建环境、`local.conf`/`bblayers.conf`、SSH key、clangd 数据库；换机器或重装时按本文从零配一遍即可。

> 当前机器（2026-12-25）已按本文配好。预检证据见 [artifacts/environment.md](../artifacts/environment.md)；主机依赖与 AppArmor 的完整命令见 [quickstart](../specs/001-zynq-triggered-capture/quickstart.md#ubuntu-构建主机预检)。

## 0. 总览：哪些在 git 里，哪些是本机配置

| 东西 | 位置 | 在 git 里？ | 谁维护 |
|---|---|---|---|
| 项目源码、配方、设备树片段、文档、测试 | `~/Projects/undergraduate_design`（clone） | 是 | `git pull/push` |
| `linux/driver/Makefile`、`.clangd`、`.gitignore` | 同上 | 是 | 改仓库 |
| EDF / Yocto 源码与构建目录（约 57 GB） | `~/Projects/ax7z020-edf-2026.2` | 否 | 本文 §2，`repo sync` |
| `sources/build/conf/bblayers.conf`、`local.conf` | EDF 构建目录 | 否 | 本文 §6 |
| 机器配置 `conf/machine/zynq-ax7z020-zcap.conf`、`conf/dts/...` | EDF 构建目录 | 否 | 本文 §5 `gen-machine-conf` 生成 |
| `compile_commands.json`、clangd `.cache/`、`*.ko/*.o/*.cmd` | clone 的 `linux/driver/` | 否（已 ignore） | 本文 §7 |
| 构建产物 `boot.bin`、`.wic` | EDF `sources/build/tmp/deploy/`，副本在 Windows `build/release/` | 否（已 ignore） | `bitbake` |
| Vivado 工程/XSA/比特流、仿真 | Windows `build/` | 否（已 ignore） | [build-artifacts.md](build-artifacts.md) |

**不要把 EDF 目录 `git init`，也不要把源码拷进 EDF 目录**：BitBake 通过 `bblayers.conf` 直接读 clone 里的 layer，配方用相对路径取 `linux/driver`、`linux/app`。

## 1. Ubuntu 主机依赖（一次性）

Ubuntu 24.04 LTS。完整命令见 [quickstart · Ubuntu 构建主机预检](../specs/001-zynq-triggered-capture/quickstart.md#ubuntu-构建主机预检)，要点：

- `apt-get install` 安装 Yocto 依赖：`build-essential git repo python3-* device-tree-compiler xz-utils zstd lz4 ...`；
- 生成 `en_US.UTF-8`，每新终端 `export LANG=en_US.UTF-8 LC_ALL=en_US.UTF-8`；
- SSH 入口 `miku@192.168.159.150`，Windows 用免密公钥登录。

## 2. EDF 检出（AMD EDF rel-v2026.2）

```bash
edf_root="$HOME/Projects/ax7z020-edf-2026.2"
mkdir -p "$edf_root/sources"
cd "$edf_root/sources"
repo init -u https://github.com/Xilinx/yocto-manifests -b rel-v2026.2 -m default-edf.xml
repo sync -j"$(nproc)"
```

- 上游：`https://github.com/Xilinx/yocto-manifests`，分支 `rel-v2026.2`，manifest `default-edf.xml`。
- 目录名 `ax7z020-edf-2026.2` 是本地约定（`<板子>-edf-<版本>`），不是上游名字；`repo` 只要求父目录存在。
- 落盘：`sources/.repo`（repo 元数据）、`sources/sources`（23 个 layer，`meta-amd-edf` tag `amd-edf-rel-v26.11` 等，约 337 MB）。
- 首次 `repo sync` 后 `sources/edf-init-build-env` 把构建脚本放在这里。
- `sources/build`（`BUILDDIR`）在首次 `source edf-init-build-env build` 时创建，后续 `bitbake` 的 `tmp/`、`downloads/`、`deploy/` 都在其中（当前约 10 GB downloads + 38 GB tmp）。

## 3. BitBake 环境加载（每个新终端）

```bash
cd ~/Projects/ax7z020-edf-2026.2/sources
source ./edf-init-build-env build
command -v bitbake gen-machine-conf
```

`source` 只对当前 shell 生效；新开终端要重来一次（或写进自己的 shell 函数/alias）。

## 4. AppArmor（Ubuntu 24.04 上 BitBake 需要）

`bitbake -p` 若报 `User namespaces are not usable by BitBake`，给这份 BitBake 加专用规则（完整命令见 quickstart）：

```bash
# profile: /etc/apparmor.d/zcap-edf-bitbake，内容仅对检出目录的 bitbake 授予 userns
profile zcap-edf-bitbake "<realpath of bitbake>" flags=(unconfined) {
  userns,
}
```

- 已加载：`/etc/apparmor.d/zcap-edf-bitbake`；复查系统级 `user.max_user_namespaces` 仍受限。
- `gen-machine-conf` 触发原生工具构建时，用 `aa-exec -p zcap-edf-bitbake -- gen-machine-conf ...` 让子进程继承规则。

## 5. 代码仓库到 Ubuntu（一次性）

Ubuntu 上项目源码单独 clone，**不要**拷进 EDF 目录：

```bash
# 私有仓库需要 GitHub SSH key（本机已生成并加入 GitHub 账号，标题 ax7z020-ubuntu-vm）
ssh-keygen -t ed25519 -N "" -f ~/.ssh/id_ed25519 -C "ax7z020-ubuntu-vm"
# 把 ~/.ssh/id_ed25519.pub 加到 GitHub → Settings → SSH keys（在 Windows 上可用 gh ssh-key add）
ssh-keyscan -t ed25519 github.com >> ~/.ssh/known_hosts

cd ~/Projects
git clone git@github.com:userzbb/undergraduate_design.git undergraduate_design
cd undergraduate_design
git status -sb    # 以后同步：git pull / git add -A && git commit && git push
```

- 路径固定为 `~/Projects/undergraduate_design`（`bblayers.conf` 按这个路径注册 layer）。
- 不需要 sparse checkout；完整仓库约 860 KB，`build/`、`notes/` 已在 `.gitignore`。
- 配方位置：`linux/image/meta-zcap/`；其中 `recipes-kernel/zcap/zcap-module_1.0.bb` 用 `FILESEXTRAPATHS:prepend := "${THISDIR}/../../../../driver:"`，`recipes-support/zcap/zcap_1.0.bb` 用 `.../../../../../app`，所以 `linux/{driver,app,image}` 必须保持同一目录结构。

## 6. 机器配置、SDT 与设备树

1. **Windows：XSA → SDT**（Vivado 出 XSA 后）：

   ```powershell
   ~/.agents/skills/esw-xsa-to-sdt/scripts/gen_sdt.sh build/release/zcap_routed.xsa `
     --outdir build/sdt-routed --custom-dts linux/image/zcap-system.dtsi
   ```

   把 `build/sdt-routed/` 传到 Ubuntu 的 `~/Projects/ax7z020-edf-2026.2/sdt-boot/`（当前机器上就是这个名字）：

   ```powershell
   scp -r build/sdt-routed miku@192.168.159.150:'~/Projects/ax7z020-edf-2026.2/sdt-boot'
   ```

2. **Ubuntu：生成机器配置**（在已 `source edf-init-build-env build` 的 shell 中）：

   ```bash
   edf_root="$HOME/Projects/ax7z020-edf-2026.2"
   aa-exec -p zcap-edf-bitbake -- gen-machine-conf \
     --hw-description "$edf_root/sdt-boot" \
     --machine-name zynq-ax7z020-zcap \
     --add-config CONFIG_SUBSYSTEM_BOOTMODE_5=y parse-sdt \
     --domain-file "$edf_root/sources/sources/meta-xilinx/meta-xilinx-standalone-sdt/conf/domainyaml/zynq-linux-only-base.yaml"
   ```

   产出：`sources/build/conf/machine/zynq-ax7z020-zcap.conf`、`sources/build/conf/dts/zynq-ax7z020-zcap/cortexa9-linux.dts`（SDTGen 已把 `linux/image/zcap-system.dtsi` 合进 SDT，生成结果含 `capture_core`、`ethernet-phy@3`；PHY MDIO 地址已在上板实测为 3）。

## 7. EDF 配置文件（`sources/build/conf/`，不在 git 中）

### `bblayers.conf`

在 `BBLAYERS` 末尾加入项目 layer（当前文件第 55 行）：

```bitbake
  /home/miku/Projects/undergraduate_design/linux/image/meta-zcap \
```

验证：`bitbake-layers show-layers | grep zcap` → `zcap  /home/miku/Projects/undergraduate_design/linux/image/meta-zcap  6`。

### `local.conf`

| 行 | 配置 | 说明 |
|---|---|---|
| 37 | `MACHINE ??= "amd-cortexa9thf-neon-common"` | **2026-12-25 由默认的 `qemuarm64` 改过来**（备份 `local.conf.bak-20261225`）。不改的话 `bitbake zcap-module` 会按 qemuarm64 编，机器/内核全错。`boot.bin` 仍要在命令行显式 `MACHINE=zynq-ax7z020-zcap`，不会变默认值。 |
| 357 | `IMAGE_INSTALL:append:amd-cortexa9thf-neon-common = " zcap"` | 把 `/usr/bin/zcap` 和 `zcap.ko` 装进 rootfs 镜像；`zcap` 依赖 `zcap-module` |
| 92 | `DISTRO ?= "amd-edf"` | EDF 发行版（默认值） |

验证：`bitbake -e | grep -m1 '^MACHINE='` → `MACHINE="amd-cortexa9thf-neon-common"`。

> 不写 `MACHINE=` 时默认值来自 `local.conf`；写在命令前（`MACHINE=x bitbake ...`）只对那条命令生效。

## 8. 单独编译驱动与 clangd（不经过 BitBake）

`linux/driver/Makefile`（在仓库里）已带默认值：

```makefile
KERNEL_SRC ?= /home/miku/Projects/ax7z020-edf-2026.2/sources/build/tmp/work/zynq_ax7z020_zcap-amd-linux-gnueabi/linux-xlnx/6.18.40+git+v2026.2/linux-zynq_ax7z020_zcap-standard-build
CROSS_COMPILE ?= /home/miku/Projects/ax7z020-edf-2026.2/sources/build/tmp/work/zynq_ax7z020_zcap-amd-linux-gnueabi/linux-xlnx/6.18.40+git+v2026.2/recipe-sysroot-native/usr/bin/arm-amd-linux-gnueabi/arm-amd-linux-gnueabi-
ARCH ?= arm
```

```bash
cd ~/Projects/undergraduate_design/linux/driver
make                       # 编出 zcap.ko
```

### clangd 数据库

`compile_commands.json` 不入库，到每台机器重新生成（`make` 产出 `.zcap.o.cmd` 后由内核自带脚本转换）：

```bash
cd ~/Projects/undergraduate_design/linux/driver
make
python3 ~/Projects/ax7z020-edf-2026.2/sources/build/tmp/work-shared/zynq-ax7z020-zcap/kernel-source/scripts/clang-tools/gen_compile_commands.py \
  -d "$PWD" -o "$PWD/compile_commands.json"
make clean                 # 只清 *.o/*.ko/*.cmd，不再删 compile_commands.json
```

- `.clangd`（在仓库里，随 clone 得到）：只 `Remove` 5 个 clang 不认识的 GCC 专有 flag（`-mno-fdpic`、`-fno-ipa-sra`、`-fno-allow-store-data-races`、`-fzero-init-padding-bits=*`、`-fconserve-stack`），5 条来自 `clangd --check=zcap.c` 的报错，删完 0 error。不改真实编译。
- `Makefile` 的 `clean` 故意不转调内核 `clean`：内核顶层 `Makefile:1910` 会把 `compile_commands.json` 列入 `clean: private rm-files` 一起删掉；现在的 `clean` 只删模块产物。
- 记录：`compile_commands.json`（3 条命令，`directory` = clone 的 `linux/driver`）；它和 `.cache/` 都在 `.gitignore` 里。

## 9. 构建镜像与产物

**推荐**：不要本地手工 scp 大文件，用 GitHub Actions（runner 已注册为 Ubuntu VM 上的 `zcap-edf-vm`）：

- 手动触发 `Build EDF image (self-hosted)`，或 `gh workflow run build-image.yml --ref main`；
- 产物在 Actions artifact `zcap-edf-<run_number>`（`.wic.xz`、`BOOT.BIN`、`SHA256SUMS`），也可填 `release_tag` 附到已有 Release；
- 本地 Windows 下载：`gh run download <RUN_ID> -D build/release`；
- 配置与 runner 说明见 [docs/ci.md](ci.md)。本地 `build/` 已清理，只在需要临时重建时执行下面的命令。

本地手工构建（可选）：

```bash
cd ~/Projects/ax7z020-edf-2026.2/sources
source ./edf-init-build-env build

bitbake zcap-module zcap                                  # 编你的驱动 + 应用（默认机器）
bitbake edf-linux-disk-image                              # rootfs .wic
MACHINE=zynq-ax7z020-zcap bitbake packagegroup-boot-artifacts   # boot.bin
```

| 产物 | 路径（Ubuntu） |
|---|---|
| `boot.bin` | `sources/build/tmp/deploy/images/zynq-ax7z020-zcap/boot.bin` → `BOOT-zynq-ax7z020-zcap-20261222061636.bin` |
| `.wic` / `.wic.xz` | `sources/build/tmp/deploy/images/amd-cortexa9thf-neon-common/edf-linux-disk-image-amd-cortexa9thf-neon-common.rootfs.wic(.xz)` |
| `zcap.ko`（进 rootfs 的那份） | `sources/build/tmp/work/amd_cortexa9thf_neon_common-amd-linux-gnueabi/zcap-module/1.0/image/usr/lib/modules/6.18.40-xilinx-g85261a88dc95/updates/zcap.ko` |
| `zcap` 程序 | `sources/build/tmp/work/cortexa9t2hf-neon-amd-linux-gnueabi/zcap/1.0/image/usr/bin/zcap` |

烧录 `.wic` 后还必须把 `BOOT.BIN` 复制到 SD 卡 FAT 分区根目录（Zynq BootROM 只认 8.3 大写名 `BOOT.BIN`；CI artifact 里已改名，本地 deploy 目录里叫 `boot.bin`，要手动改名；通用机器生成的 `.wic` 不含板级 `BOOT.BIN`）。`zcap` recipe 同时安装：

- `/etc/systemd/network/10-eth0-static.network`：`eth0` 静态地址 `192.168.7.2/24`（systemd-networkd 启用）。
- `/home/amd-edf/.ssh/authorized_keys`：Windows 主机公钥（UID/GID 1000，目录 700，文件 600）。

取回 Windows：

- 推荐使用 Release / Actions artifact：`gh run download <RUN_ID> -D build/release`（生成 `build/release/zcap-edf-<n>/`）。
- 仅本地手工构建时才需要 `scp`（脚本见 [quickstart · 镜像与板端启动](../specs/001-zynq-triggered-capture/quickstart.md#镜像与板端启动)）。

## 10. Windows 侧配置（简述）

Vivado 工程重建、SDT 生成、工作区 `subst O:` 映射和全部 `build/` 产物的重建命令见 [build-artifacts.md](build-artifacts.md)。要点：

```powershell
subst O: E:\Users\zizim\orca\workspaces
cd O:\undergraduate_design
vivado -mode batch -source hardware/bd/rebuild.tcl -tclargs --bitstream
```

- 板卡预设来自 ALINX 原厂工程提取，XSA 由 SDTGen 转 SDT；板卡来源 SHA-256 见 `artifacts/environment.md`。
- Windows 不构建 EDF/Yocto；只做 Vivado、SDTGen、`tests/test_window.c`（gcc）和主机 Python 测试。镜像/启动产物由 GitHub Actions 自托管 runner 或 Ubuntu 手工 `bitbake` 构建，从 Release/artifact 获取；本地 `build/` 已清理。

## 11. 常见坑（都已遇到过）

| 现象 | 原因 / 处理 |
|---|---|
| `bitbake zcap-module` 很久没结果、路径里出现 `qemuarm64` | `local.conf` 默认 `MACHINE` 是 `qemuarm64`；已改为 `amd-cortexa9thf-neon-common`，或命令前显式 `MACHINE=` |
| `make clean` 后 clangd 满屏找不到头文件 | 内核 `clean` 删了 `compile_commands.json`；已改为本地删除规则，保留数据库 |
| Ubuntu 上出现两份 `linux/`、Makefile 不一致 | 曾经手工拷贝导致漂移；现在只保留 clone `~/Projects/undergraduate_design`，旧备份 `ax7z020-edf-2026.2/linux.old-20261224` 可删 |
| Windows 编辑后 Ubuntu `md5` 不一致 | CRLF vs LF；用 `git pull` 而不是复制文件 |
| `bitbake -p` 报 `User namespaces are not usable` | 加载 §4 的 AppArmor profile |
| 私有仓库 `Permission denied (publickey)` | Ubuntu 需 §5 的 SSH key 并加到 GitHub |
| 根文件系统里没有 `zcap` / `zcap.ko` | 检查 `local.conf` 的 `IMAGE_INSTALL:append:amd-cortexa9thf-neon-common = " zcap"`，以及 `bblayers.conf` 的 meta-zcap 行 |
| `boot.bin` 没按板卡机器生成 | 这条命令要显式 `MACHINE=zynq-ax7z020-zcap bitbake packagegroup-boot-artifacts` |

## 12. 换机重做清单（顺序）

1. 安装 Ubuntu 主机依赖、locale、AppArmor profile（§1、§4）。
2. `repo init/sync` EDF（§2），`source edf-init-build-env build`（§3）。
3. 生成 GitHub SSH key 并加到账号，`git clone` 仓库到 `~/Projects/undergraduate_design`（§5）。
4. Windows 生成 SDT 传到 Ubuntu，`gen-machine-conf` 生成 `zynq-ax7z020-zcap` 机器配置（§6）。
5. 改 `bblayers.conf`（meta-zcap）和 `local.conf`（`MACHINE ??=`、`IMAGE_INSTALL:append`）（§7）。
6. 需要 IDE 补全时生成 `compile_commands.json`（§8）。
7. 构建产物：优先触发 GitHub Actions `Build EDF image (self-hosted)` 并下载 artifact/Release；需要本地诊断时执行 §9 的 `bitbake` 命令。
8. 检查 `git status` 干净、`bitbake-layers show-layers` 有 `zcap`、`bitbake -e | grep ^MACHINE=` 正确。
