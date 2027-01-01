# 验证记录

| 范围 | 结果 | 证据 |
|---|---|---|
| Spec Kit | 原生 `omp` 集成健康，活动 feature 可解析。8 项功能需求和 4 项成功标准都有任务，内置质量清单 16 项通过。 | [功能规格](../specs/001-zynq-triggered-capture/spec.md) · [任务](../specs/001-zynq-triggered-capture/tasks.md) |
| Ubuntu EDF 迁移 | 新主机同步 `rel-v2026.2`，BitBake 解析 6,380 个配方文件，0 个错误。Spec Kit 工作流 1.2.0 包含 9 个步骤，Ubuntu 预检门的批准与拒绝分支均已验证。 | [环境记录](environment.md) · [工作流](../.specify/workflows/speckit/workflow.yml) |
| Ross DesignSpec | 校验通过，3 个功能块、15 项契约，审计无失败、未知或阻塞项。 | `specs/001-zynq-triggered-capture/hardware/audit/report.txt`（本地生成） |
| 工程重建 | 仅使用仓库内的 `hardware/bd/`、板卡定义和 RTL，在干净输出目录重建工程；`verify_rebuild: PASS`，重建的 `zcap.bd` 与基线逐字节一致。 | [重建入口](../hardware/bd/rebuild.tcl) · [块设计 Tcl](../hardware/bd/zcap_bd.tcl) |
| RTL 仿真 | Windows 原生 XSim 2026.2 输出 `TEST_PASS`。覆盖 8 槽轮转、MMIO、AXI 背压、脉冲跨块、停止、溢出和重开。 | `build/xsim/zcap_core.summary.json`（本地生成） |
| 独立综合 | Vivado 2026.2 对 `zcap_core` 用 `xc7z020clg400-2` 成功完成 OOC 综合，1,420 LUT、421 寄存器、0 BRAM、0 DSP。 | `build/zcap_core_ooc_utilization.rpt`（本地生成） |
| 主机程序 | Windows 上的 4 项测试通过，含本地 UDP 回环、乱序/尾部缺失、事件文件验证。C 窗口测试覆盖 2047/2048 触发点、历史不足、零窗口和缺口。 | [验收脚本](../scripts/acceptance.ps1) |
| 验收脚本分支 | `acceptance.ps1 -Mode offline` 内置合成证据覆盖 `trigger` 和 `recovery` 判定分支，事件校验和 SC-003 归因判定通过；只验证脚本逻辑，不是板端实测。 | [验收脚本](../scripts/acceptance.ps1) |
| Linux 编译（迁移前） | 旧环境原生编译板端程序通过，错误样本数返回 2。Ubuntu 24.04 容器用 `xilinx_v2026.2` 内核树构建出 ELF32 ARM 驱动对象和用户程序。 | `build/arm/zcap.o`、`build/arm/zcap`（本地生成） · [当前 Ubuntu 环境](environment.md) |
| 板级集成 | 原厂 PS7 预设 108 项读回一致。Ross 七阶段回放及独立交付工程通过，最终契约检查为 `PASS`。 | [板卡定义](../hardware/bd/boards/ax7z020_non_b/1.0/board.xml) · [预设](../hardware/bd/boards/ax7z020_non_b/1.0/preset.xml) |
| 整机实现 | `xc7z020clg400-2` 布局布线、bitstream 和带 bitstream 的 XSA 导出通过。100 MHz 下 WNS +2.014 ns、WHS +0.036 ns，未约束的内部端点为 0。DRC 报告 AXI DMA 内部 BRAM 的一条 `REQP-181` advisory。XSA 中的 `.bit` 与实现产物逐字节一致。 | `build/release/zcap_routed.xsa`、`build/vivado_zcap/zcap.runs/impl_1/`（本地生成） |
| SDT | SDTGen 2026.2 从带 bitstream 的 XSA 生成系统树，`dtc` 编译通过。核对了 UART1 `115200n8`、GEM0 的 `rgmii-id` 和 PHY 3，以及 `capture_core` 引用 S2MM 通道 1。`dtc` 报告生成树中的节点命名和地址属性警告。 | [设备树片段](../linux/image/zcap-system.dtsi) |
| EDF 机器配置 | 原生 Ubuntu 上从同一份 SDT 生成板卡配置，`DEFAULT_HW_BOOT_MODE = "5"`，封装输入的 bitstream 与 XSA 内的 bitstream 逐字节一致。用 `dtc` 编译 Linux 域设备树，再用 `fdtget` 核对采集寄存器 `0x40000000/4 KiB`、DMA 寄存器 `0x40400000/64 KiB`、S2MM 通道 1 与 IRQ 29、UART1 和 GEM0 PHY 地址 3。 | `gen-machine-retry.log`、`cortexa9-linux-validated.dtb`（Ubuntu EDF 根目录） |
| EDF 镜像依赖 | `packagegroup-boot-artifacts` 和 `edf-linux-disk-image` 的 `--no-setscene -n` 预检通过。启动依赖包含 FSBL、U-Boot、设备树和 `xilinx-bootbin`。将 `zcap-module` 声明为 `zcap` 的运行时依赖后，重新生成的根文件系统依赖图包含两个配方。 | `board-plan.log`、`rootfs-plan.log`、`edf-linux-disk-image.pn-buildlist`（Ubuntu EDF 根目录） |
| EDF 镜像构建 | 在 `miku@192.168.159.150` 上完成。`packagegroup-boot-artifacts`（板卡机器）部署了 `boot.bin`，清单含 FSBL、bitstream、U-Boot 和设备树。`edf-linux-disk-image`（`amd-cortexa9thf-neon-common`）部署了 4.1 GiB `.wic`、136 MiB `.wic.xz` 与 `.wic.qemu-sd`，版本文件为 EDF `26.11+release-63046773`。根文件系统含 `/usr/bin/zcap`、`zcap.ko` 和 `modules-load.d/zcap.conf`，部署目录有 `zcap` 与 `zcap-module` RPM。两次构建的所有任务均成功，但 BitBake 因 sstate 镜像缺少个别 `.siginfo` 文件而以非零码退出（启动产物 1 条、根文件系统 2 条），属镜像源缺文件，非配方失败。 | `board-build.log`、`rootfs-build.log`（Ubuntu EDF 根目录） |

> 2026-12-24 修订：非 B 版原理图 PHY straps 被记录为 `001`（MDIO 地址 1），并据此把设备树从 3 改为 1；**此修订已被 2027-01-01 上板实测推翻**（见下）。

> 2027-01-01 上板修订：实板运行 `ethernet-phy@1` 设备树时内核报 `mdio_bus e000b000.ethernet-ffffffff: MDIO device at address 1 is missing.`、`macb ... Could not attach PHY (-19)`；在 U-Boot 中把 PHY 节点 `reg` 改为 3 后启动，内核报 `PHY [e000b000.ethernet-ffffffff:03] driver [Generic PHY]`、`Link is Up - 1Gbps/Full`，网口直连 ping 通。结论：板载 KSZ9031 的 MDIO 地址为 **3**，源文件 `linux/image/zcap-system.dtsi`、SDD、README 均改回 3，需要按此重新生成 SDT/机器配置并重建 `.wic`/`boot.bin`。
>
> 启动与镜像事实：`edf-linux-disk-image`（通用机器）不含板级 `BOOT.BIN`，烧录 `.wic` 后必须把 `build/release/boot.bin` 复制到 SD 卡 FAT 分区根目录并命名 `BOOT.BIN`；补上后串口完整输出 FSBL/U-Boot/Linux（`6.18.40-xilinx`），`zcap` 模块和 `/dev/zcap0` 正常。另发现驱动在帧数上限结束后仍提交空转 DMA 描述符导致 `zcap run` 结束时阻塞，已在 `linux/driver/zcap.c` 中跳过硬件已静止时的提交，待重建镜像复测 SC-001~004。

> 2027-01-02 实板验收（AX7Z020 非 B，内核 `6.18.40-xilinx-g85261a88dc95`，SD 启动新镜像）：
>
> | 项目 | 实测结果 | 证据 |
> |---|---|---|
> | SC-001 连续采集 | `reason=complete`，4096 帧 / 1,048,576 样本，缺失 0、重复 0、ramp 值错误 0，1.055 s 内约 993,579 samples/s；`acceptance.ps1 -Mode continuous` PASS | `artifacts/us1/` |
> | SC-002 跨块触发 | `--pulse-index 2047`、`2048` 各 13 帧/3328 源样本，事件均 2049 样本、触发偏移 1024；`acceptance.ps1 -Mode trigger` PASS | `artifacts/us2/event-2047/`、`event-2048/` |
> | SC-003 故障恢复 | 板端暂停读者 → `reason=capture_error`、`detail=overflow`、`capture_errors=1`；主机丢 1 帧 → `missing_frames=1`（缺 [99,100)）、`capture_errors=0`、`tx_errors=0`；清除后重启首个有效块 `0.9812 s` 到达；`acceptance.ps1 -Mode recovery` PASS | `artifacts/us3/overrun/`、`network/`、`recovery.json`、`restart/` |
> | SC-004 60 秒性能 | 61.0048 s、238,282 帧、999,924 samples/s、缺失 0、重复 0、板端 CPU busy 21.36%；`acceptance.ps1 -Mode performance` PASS | `artifacts/us3/bench/` |
> | 驱动恢复修复 | overflow 后 `zcap_finish(abort)` 先向 PL 写 `CMD_CLEAR` 清掉残留 full FIFO，再 `dmaengine_terminate_sync`；原实现中止 DMA 时 PL 仍驱动 AXI-Stream，下一会话立即 overflow。修复后同一板上“正常→注入 overflow→再次采集”恢复 `complete` | `linux/driver/zcap.c`、`build/arm/zcap.ko` |
> | 网络与登录 | 镜像内置 `eth0 192.168.7.2/24`（systemd-networkd）；Windows `192.168.7.1/24` ping 2 ms；SSH 公钥免密登录成功；`/dev/zcap0` 正常 | 串口/SSH 实测 |

构建产物和日志由本地构建生成，未纳入 Git。Linux 驱动已获得 ARM 对象编译证据，内核模块已链接进 `.wic` 根文件系统；SC-001~004 实板验收已通过（见上），最终包含恢复修复的镜像需重建并复烧确认。

SDD 流程在实现前检查原生 Ubuntu EDF 环境。最后的 `speckit.thesis` 阶段要求实现任务、镜像和板端实测证据齐全后才允许写入 `thesis/`。
