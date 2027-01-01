# CI 与自托管构建

## 1. GitHub 托管 CI（`.github/workflows/ci.yml`）

每次 push / pull request 在 `ubuntu-latest` 上运行，**不产出烧录镜像**：

- `python -m unittest discover -s tests -v`：主机协议、事件窗口、loopback 测试。
- 编译并运行 `tests/test_window.c`（`-Wall -Wextra -Werror`）。
- 编译 `tests/test_terminal.c`，防止实板回归程序语法/头文件退化（不执行，需要 `/dev/zcap0`）。

## 2. 自托管 runner：构建 `.wic` 与 `boot.bin`

`.github/workflows/build-image.yml` 只能在装有 Vivado/EDF 的 Ubuntu 构建机上运行，runner 需要以下标签：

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
   - `boot.bin`
   - `SHA256SUMS`
5. 上传为 Actions artifact `zcap-edf-<run_number>`，保留 14 天。
6. 若 `workflow_dispatch` 填了 `release_tag`（例如 `v1.1.0-board-verified`），再把 `dist/*` 上传到该 GitHub Release（会 `--clobber` 同名资产）。

### 触发方式

GitHub 仓库 **Actions → Build EDF image (self-hosted) → Run workflow**：

- `ref`：可选，分支/标签/SHA；留空使用所选分支。
- `release_tag`：可选，已有 Release 的 tag；留空只上传 artifact。

注意：runner 必须已开机且 `VCU`/VM 电源、Vivado 许可证、EDF 下载缓存可用；同机 `bitbake` 默认按仓库串行执行（`concurrency` 已在 workflow 中限制同一 ref）。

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
   - 清理 `build/vivado`，执行 `vivado -mode batch -source hardware/bd/rebuild.tcl -tclargs --bitstream`；
   - 上传 artifact `zcap-hardware-<run_number>`，包含 `zcap_routed.xsa`（内嵌 bitstream）、可选 `zcap_wrapper.bit`、`SHA256SUMS`；
   - 填 `release_tag` 可覆盖更新该 Release 的硬件资产。

**注意**：硬件 workflow 不会自动修改 Ubuntu runner 的 SDT/机器配置；RTL 改动并生成新 XSA 后，仍需在 Ubuntu 侧重生成 SDT/`zynq-ax7z020-zcap` 机器配置并重新构建 `boot.bin`（或先触发硬件 workflow 得到 XSA 后按 `docs/edf-ubuntu-setup.md` §6/§9 更新），再重新触发 `.wic`/`boot.bin` 构建。
