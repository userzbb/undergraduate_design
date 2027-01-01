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
