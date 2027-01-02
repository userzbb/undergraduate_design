# 构建产物与重建入口

`build/` 全部是生成物，不纳入 Git。**2027-01 起本地 `build/` 已清理，发布和烧录产物统一从 GitHub Release / Actions artifact 获取；本地 `build/` 只作为临时构建目录，需要时再重建。**

推荐流程：

1. **固定版本烧录产物**：下载 [v1.1.0-board-verified](https://github.com/userzbb/undergraduate_design/releases/tag/v1.1.0-board-verified)（或最新 Release）中的 `.wic.xz` 和 `boot.bin`（v1.1.0 及更早的 Release 用 `boot.bin` 名，烧卡时改成 `BOOT.BIN`）。
2. **重新构建**：GitHub Actions → `Build EDF image (self-hosted)` → `Run workflow`；runner 在 Ubuntu VM 上构建并上传 artifact `zcap-edf-<run_number>`（`.wic.xz` + `BOOT.BIN` + `SHA256SUMS`）。详见 [docs/ci.md](ci.md)。
3. **下载到 Win11**：`gh run download <RUN_ID> -D build/release`，产物位于 `build/release/zcap-edf-<n>/`。
4. **本地重建**（可选）：下表命令仍适用于临时生成 Vivado/XSim/驱动/镜像证据。

本文是 [quickstart](../specs/001-zynq-triggered-capture/quickstart.md) 的细节附录。

## 路径

可先把工作区映射到短盘符，避免 IP 缓存路径接近 Windows 260 字符限制（Vivado `[IP_Flow 19-4995]` 警告）：

```powershell
subst O: E:\Users\zizim\orca\workspaces
cd O:\undergraduate_design
```

需要在每次登录后恢复时，在 `HKCU\Software\Microsoft\Windows\CurrentVersion\Run` 加入 `cmd /c subst O: E:\Users\zizim\orca\workspaces`。

若日志出现 `[Common 17-354] Could not open 'C' for writing` 或 `[Common 17-1257] Failed to create directory 'C'`，这不是路径长度问题：Vivado 进程的当前工作目录不可写（常见于从 `C:\` 驱动器根目录启动）。从工程目录启动 Vivado 即可，消息出现后综合通常仍会成功。

## 产物、重建命令与技能

| 产物 | 重建命令 | 技能 |
|---|---|---|
| `build/vivado/`、`build/release/zcap_routed.xsa` | `vivado -mode batch -source hardware/bd/rebuild.tcl -tclargs --bitstream` | `vivado-ipi-assembler`、`vivado-revision-control` |
| `build/zcap-assembly.tcl` | 同上，由装配流程生成 | `vivado-ipi-assembler` |
| `build/iprepo/` | `vivado -mode batch -source hardware/bd/package_zcap.tcl`（临时工程 `build/zcap_package_<pid>/` 在结束时自动删除） | `vivado-ip-configurator` |
| `build/sdt-routed/` | `gen_sdt.sh build/release/zcap_routed.xsa --outdir build/sdt-routed --custom-dts linux/image/zcap-system.dtsi` | `esw-xsa-to-sdt` |
| `build/xsim/` | `python scripts/simulate.py --vivado-bin <Vivado>/bin --ross <vivado-simulate-rtl技能目录>` | `vivado-simulate-rtl` |
| `build/zcap_core_ooc_utilization.rpt` | `vivado` OOC 综合 `zcap_core`（`xc7z020clg400-2`） | 无专用技能（直接使用 Vivado） |
| `build/test_window.exe` | `gcc -std=c11 -Wall -Wextra -Werror -Ilinux/app tests/test_window.c linux/app/zcap_window.c -o build/test_window.exe` | 无专用技能（直接使用 gcc） |
| `build/arm/zcap.o`（驱动） | `make -C linux/driver KERNEL_SRC=<xilinx_v2026.2 内核树> ARCH=arm CROSS_COMPILE=arm-amd-linux-gnueabi-` | 无专用技能（直接使用交叉工具链） |
| `build/arm/zcap`（应用） | `make -C linux/app CC=arm-amd-linux-gnueabi-gcc` | 无专用技能（直接使用交叉工具链） |
| `.wic.xz` / `BOOT.BIN` | 推荐：GitHub Actions `Build EDF image (self-hosted)` artifact 或 Release；本地：Ubuntu 构建机执行 `bitbake edf-linux-disk-image` + `MACHINE=zynq-ax7z020-zcap bitbake packagegroup-boot-artifacts` | `esw-gen-machine-conf`、`esw-yocto-build` |

> `.wic` 烧录后，必须把同一来源的 `BOOT.BIN` 复制到 SD 卡 FAT 分区根目录；通用机器生成的 `.wic` 不含板级 `BOOT.BIN`。CI artifact 里已命名为 `BOOT.BIN`（deploy 目录的原始文件叫 `boot.bin`，手工构建时要改名）。

## 保留策略

- **不保留**：旧本地 `build/release/*.wic`（4.4 GB 未压缩副本）、临时 `build/_*` 日志/脚本、重复下载的 `zcap-edf-*` 目录。
- **发布产物保留位置**：GitHub Release `v1.1.0-board-verified` 与 Actions artifact（14 天）；需要长期保留的 artifact 请下载归档或附到 Release。
- 论文证据保留在 git 跟踪的 `artifacts/`（`verification.md`、`us1/`、`us2/`、`us3/`、`environment.md`）；RTL/综合/时序报告可由 `hardware/` 重建。
- `build/vivado*/`、SDT 导出、`zcap-assembly.tcl`、`test_window.exe` 都可以删除后按上表重建。
