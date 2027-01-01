# 构建产物与重建入口

`build/` 全部是生成物，不纳入 Git。每个产物都能从仓库源码重建。本文是 [quickstart](../specs/001-zynq-triggered-capture/quickstart.md) 的细节附录。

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
| `build/board_files/` | 从原厂 PS7 工程提取板卡定义 | `vivado-ipi-assembler`（板级预设） |
| `build/sdt-routed/` | `~/.agents/skills/esw-xsa-to-sdt/scripts/gen_sdt.sh build/release/zcap_routed.xsa --outdir build/sdt-routed --custom-dts linux/image/zcap-system.dtsi` | `esw-xsa-to-sdt` |
| `build/xsim/` | `python scripts/simulate.py --vivado-bin <Vivado>/bin --ross <vivado-simulate-rtl技能目录>` | `vivado-simulate-rtl` |
| `build/zcap_core_ooc_utilization.rpt` | `vivado` OOC 综合 `zcap_core`（`xc7z020clg400-2`） | 无专用技能（直接使用 Vivado） |
| `build/test_window.exe` | `gcc -std=c11 -Wall -Wextra -Werror -Ilinux/app tests/test_window.c linux/app/zcap_window.c -o build/test_window.exe` | 无专用技能（直接使用 gcc） |
| `build/arm/zcap.o`（驱动） | `make -C linux/driver KERNEL_SRC=<xilinx_v2026.2 内核树> ARCH=arm CROSS_COMPILE=arm-amd-linux-gnueabi-` | 无专用技能（直接使用交叉工具链） |
| `build/arm/zcap`（应用） | `make -C linux/app CC=arm-amd-linux-gnueabi-gcc` | 无专用技能（直接使用交叉工具链） |
| `build/release/*.wic`、`build/release/boot.bin` | 在 Ubuntu 构建机执行 EDF 构建（见 quickstart“镜像与板端启动”），再 `scp` 取回；烧录 `.wic` 后须把 `boot.bin` 复制为 SD 卡 FAT 分区的 `BOOT.BIN` | `esw-gen-machine-conf`、`esw-yocto-build` |
| `build/edf-tools/` | 从技能目录复制脚本 | `esw-yocto-source-setup`、`esw-yocto-build` |
| `build/revision-baseline/` | Vivado 版本控制基线快照 | `vivado-revision-control` |

## 保留策略

- `build/board_files/`、`build/edf-tools/`、`build/iprepo/` 是重建输入或辅助脚本，保留。
- `build/release/`、`build/xsim/`、`build/arm/` 是论文证据，保留。
- `build/vivado*/`、SDT 导出、`zcap-assembly.tcl`、`test_window.exe` 都可以删除后按上表重建。
