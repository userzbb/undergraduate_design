# CI 与自托管构建

## 1. GitHub 托管 CI（`.github/workflows/ci.yml`）

每次 push / pull request 在 `ubuntu-latest` 上运行，**不产出烧录镜像**：

- `python -m unittest discover -s tests -v`：主机协议、事件窗口、loopback 测试。
- 编译并运行 `tests/test_window.c`（`-Wall -Wextra -Werror`）。
- 编译 `tests/test_terminal.c`，防止实板回归程序语法/头文件退化（不执行，需要 `/dev/zcap0`）。

## 什么时候需要 Vivado

只有重建 PL 硬件（`hardware/` 下的 RTL、块设计 Tcl、约束、地址映射/IRQ）时才需要 Vivado：走 `Build hardware bitstream (self-hosted Windows)`（Windows + Vivado 2026.2，见第 3 节）。其余都不需要 Vivado：

| 改动 | 要跑的 workflow / CI | 需要 Vivado |
|---|---|---|
| `hardware/` RTL、`hardware/bd/` 块设计、约束 | 先 `Build hardware bitstream`（Windows）→ 再 `Build EDF image` 并填 `hardware_run_id` | 是（仅硬件 workflow） |
| `linux/driver/`（如 `zcap.c`）、`linux/app/`、`linux/image/`（meta-zcap、设备树片段、静态 IP/SSH） | `Build EDF image`（`ref` 指向分支/PR；PL 不变时 `hardware_run_id` 留空） | 否 |
| `host/`、`tests/`、`scripts/`、`docs/` | 托管 CI（`ci.yml`，push/PR 自动跑） | 否 |
| 只需本地 RTL 仿真（XSim） | 本地 `scripts/simulate.py`（不在 CI 里） | 是（Windows 本机） |

判断规则：**PL bitstream / XSA / SDT 变了 → 需要 Vivado 重新生成硬件；只改软件、驱动、镜像配置 → 只用 Ubuntu EDF 的 `bitbake`。**

## 2. 自托管 runner：构建 `.wic` 与 `BOOT.BIN`

`.github/workflows/build-image.yml` 在已初始化 AMD EDF 2026.2 的 Ubuntu 构建机上运行，**不需要 Vivado**（硬件 SDT 由 Windows 硬件 workflow 的 `zcap-sdt` artifact 提供，或复用 Ubuntu 上已有 `sdt-boot`）。runner 需要以下标签：

```text
self-hosted, linux, x64, zcap-edf
```

### 注册 runner（在 Ubuntu VM 上，用户 `miku`，一次性）

1. 打开仓库 **Settings → Actions → Runners → New self-hosted runner**，按页面下载 runner 包并复制注册 token。
2. 在 VM 上执行（token 用页面显示的替换）：

```bash
mkdir -p ~/actions-runner && cd ~/actions-runner
# 解压从 GitHub 下载的 actions-runner-linux-x64-*.tar.gz
./config.sh \
  --url https://github.com/userzbb/undergraduate_design \
  --token <RUNNER_TOKEN> \
  --name zcap-edf-vm \
  --labels self-hosted,linux,x64,zcap-edf \
  --unattended
./run.sh
```

用 systemd 常驻：

```bash
sudo ./svc.sh install miku
sudo ./svc.sh start
```

### 工作流默认路径

| 环境变量 | 默认值 | 用途 |
|---|---|---|
| `ZC_SOURCES` | `/home/miku/Projects/ax7z020-edf-2026.2/sources` | EDF Yocto `sources` 目录（含 `edf-init-build-env`） |
| `ZC_PROJECT` | `/home/miku/Projects/undergraduate_design` | `bblayers.conf` 引用的 `meta-zcap` 工程目录 |

工作流会：

1. checkout 指定 `ref`（留空则当前触发分支）；
2. 用 `rsync -a --delete` 把仓库 `linux/` 同步到 `ZC_PROJECT/linux/`；
3. 执行：

```bash
cd /home/miku/Projects/ax7z020-edf-2026.2/sources
source ./edf-init-build-env build
bitbake edf-linux-disk-image
MACHINE=zynq-ax7z020-zcap bitbake packagegroup-boot-artifacts
```

4. 从 deploy 目录收集：
   - `edf-linux-disk-image-amd-cortexa9thf-neon-common.rootfs.wic.xz`
   - `BOOT.BIN`（deploy 目录里叫 `boot.bin`，这里直接改成 BootROM 要求的 8.3 大写名）
   - `SHA256SUMS`
5. 上传为 Actions artifact `zcap-edf-<run_number>`，保留 14 天。
6. 若 `workflow_dispatch` 填了 `release_tag`（例如 `v1.1.0-board-verified`），再把 `dist/*` 上传到该 GitHub Release（会 `--clobber` 同名资产）。

### 触发方式

GitHub 仓库 **Actions → Build EDF image (self-hosted) → Run workflow**：

- `ref`：可选，分支/标签/SHA；留空使用所选分支。
- `release_tag`：可选，已有 Release 的 tag；留空只上传 artifact。

注意：runner 所在 VM 必须开机、EDF 下载缓存（`downloads/`）与 `sstate-cache` 可用；同机 `bitbake` 默认按仓库串行执行（`concurrency` 已在 workflow 中限制同一 ref）。

## 3. Windows 自托管 runner：Vivado bitstream / XSA

`.github/workflows/build-hardware.yml` 在已安装 **Vivado 2026.2** 的 Windows 主机上运行，runner 标签：

```text
self-hosted, Windows, X64, zcap-vivado
```

注册 runner（管理员或普通用户均可，普通用户模式关闭窗口会停止；长期使用请用管理员安装为服务）：

1. 仓库 **Settings → Actions → Runners → New self-hosted runner**，选择 Windows x64，下载 `actions-runner-win-x64-*.zip` 并获取 token。
2. 解压到短路径（如 `C:\actions-runner-zcap`），执行：

```powershell
cd C:\actions-runner-zcap
.\config.cmd --url https://github.com/userzbb/undergraduate_design `
  --token <RUNNER_TOKEN> --name zcap-vivado-win11 `
  --labels self-hosted,Windows,X64,zcap-vivado --unattended --replace
.\run.cmd
```

3. 确认 `vivado` 在系统 PATH（`Get-Command vivado`），且 Vivado 2026.2 许可证可用；工作区建议使用短路径，避免 IP cache 路径过长。
4. 手动触发 `Actions → Build hardware bitstream (self-hosted Windows) → Run workflow`：
   - checkout 指定 ref；
   - 清理 `build/vivado`，执行 `vivado -mode batch -source hardware/bd/rebuild.tcl -tclargs --bitstream`（导出 `zcap_routed.xsa`、`zcap.xsa`）；
   - 用 SDTGen 从 `zcap_routed.xsa` 生成 SDT（`build/sdt-routed/`，含 `zcap_routed.bit`）；
   - 上传 artifact `zcap-hardware-<run_number>`：`zcap_routed.xsa`、`zcap.xsa`（若生成）、`zcap_wrapper.bit`（若生成）、`zcap_bd.tcl`、`sdt-boot.tar.gz`、`SHA256SUMS`；
   - 另上传 `zcap-sdt` artifact（`sdt-boot.tar.gz`），供 Ubuntu 镜像构建使用；
   - 填 `release_tag` 可覆盖更新该 Release 的硬件资产。

### 硬件 → 镜像全链路（RTL 改动后）

1. 先触发上面的 Windows 硬件 workflow，得到 run ID（例如 `53184916012`）和 `zcap-hardware-<n>` / `zcap-sdt` artifacts。
2. 触发 `Build EDF image (self-hosted)`，填：
   - `hardware_run_id`: 上一步的 Windows run ID；
   - `release_tag`: 可选，例如 `v1.2.0`（需先创建该 Release / tag）。
3. Ubuntu job 会下载 `zcap-sdt`，替换 `~/Projects/ax7z020-edf-2026.2/sdt-boot/`，执行 `gen-machine-conf` 重新生成 `zynq-ax7z020-zcap` 机器配置，再执行 `bitbake edf-linux-disk-image` 与 `MACHINE=zynq-ax7z020-zcap bitbake packagegroup-boot-artifacts`，上传 `zcap-edf-<run_number>` artifact（`.wic.xz`、`boot.bin`、`SHA256SUMS`），并把产物附到 `release_tag`（若填写）。
4. 不填 `hardware_run_id` 时沿用 Ubuntu 上现有 SDT/机器配置，只重建 `.wic`/`BOOT.BIN`。

## 4. 下载 CI 产物到本地

方式一：GitHub 页面 `Actions → 选择对应 workflow 的最近一次成功 run → 页面底部 Artifacts`，点击 `zcap-edf-<n>` 或 `zcap-hardware-<n>` 下载 zip 后解压。

方式二：`gh` 命令行（推荐）：

```bash
# 看某个 workflow 最近几次 run（输出里的 ID 即 run ID）
gh run list --workflow=build-image.yml --limit 5

# 下载镜像构建产物到 build/release（会生成 zcap-edf-<run_number>/ 子目录）
gh run download 53244294063 -D build/release

# 下载硬件构建产物（zcap-hardware-<n> + zcap-sdt）到 build/hardware
gh run download 53241055755 -D build/hardware
```

`gh run download` 的数字是 run ID（Actions 页面 URL 最后一段）。只知道 workflow、不想查 ID 时：

```bash
gh run list --workflow=build-image.yml --status success --limit 1 --json databaseId --jq '.[0].databaseId'
```

下载后的目录结构（`build/` 已被 `.gitignore` 忽略，不会污染仓库）：

```text
build/release/zcap-edf-<run_number>/
  edf-linux-disk-image-amd-cortexa9thf-neon-common.rootfs.wic.xz
  BOOT.BIN
  SHA256SUMS
build/hardware/zcap-hardware-<run_number>/
  zcap_routed.xsa
  zcap.xsa
  zcap_wrapper.bit
  zcap_bd.tcl
  sdt-boot.tar.gz
  SHA256SUMS
build/hardware/zcap-sdt/
  sdt-boot.tar.gz
```

烧卡使用 `build/release/zcap-edf-<run_number>/...rootfs.wic.xz`，烧完把同目录的 `BOOT.BIN` 复制到卡 FAT 分区根目录（产物里已经是大写，不用改名）。
