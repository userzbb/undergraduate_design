# AX7Z020 非 B 版 · PetaLinux 2017.4

## 05_sg_dma_test

目标是让 Linux 内核在 DDR 和 PL 之间完成五轮数据回环。无需外接 ADC 或 DAC。构建需要 Vivado、PetaLinux 2017.4 和当前工程的硬件导出（HDF）。先按下列连接检查自己的 Block Design，再生成 bitstream 并导出硬件。地址和实例名以该次导出为准。

- `axi_dma_0` v7.1 开启 SG，基地址 `0x40400000`，描述符长度字段 23 位。MM2S 和 S2MM 内存口均为 32 位。SG 描述符和数据经 AXI 互连访问 PS HP0。
- `M_AXIS_MM2S` → `axis_data_fifo_0`（保留 TLAST）→ `S_AXIS_S2MM`。`mm2s_introut`、`s2mm_introut` 分别连 `xlconcat_0` 的 In0、In1，输出接 `IRQ_F2P`。使用 PS 的 GP0 主口访问 DMA 控制寄存器。示例 FCLK0 为 100 MHz，检查各接口时钟和复位。
- 如果目标是裸机简单模式，改用 [dma_intr.c](../assets/course_s2_sdk/10_dma_loopback/dma_intr.c) 和关闭 SG 的硬件配置。

在已导入对应 HDF 的 PetaLinux 工程中操作。下列 `meta-user` 路径相对 `project-spec`。

1. 确认生成的 `pl.dtsi` 中控制器标签为 `axi_dma_0`。将 [system-user.dtsi](../assets/course_s4_linux/05_sg_dma_test/meta-user/recipes-bsp/device-tree/files/system-user.dtsi) 的 `axidmatest` 节点合并到 `meta-user/recipes-bsp/device-tree/files/system-user.dtsi` 的根节点。保留工程已有 include、其他设备和生成配方。不要直接改 `pl.dtsi`。
2. 按随包相对路径合并 [linux-xlnx_%.bbappend](../assets/course_s4_linux/05_sg_dma_test/meta-user/recipes-kernel/linux/linux-xlnx_%.bbappend) 和 [axidmatest.cfg](../assets/course_s4_linux/05_sg_dma_test/meta-user/recipes-kernel/linux/linux-xlnx/axidmatest.cfg)。原例只增加 `CONFIG_XILINX_DMATEST=y`，随包配置显式列出依赖。用 `petalinux-config -c kernel` 核对 DMA Engine support 下的 Xilinx DMA 与 DMA Test client for AXI DMA。
3. 在 [axidmatest.c](../assets/course_s4_linux/05_sg_dma_test/linux-xlnx/axidmatest.c) 查 `xilinx_axidmatest_probe`。`axidma0` 申请发送通道 0，`axidma1` 申请接收通道 1。随包代码来自 Xilinx `linux-xlnx` 的 `xilinx-v2017.4` 标签，附 [GPLv2](../assets/course_s4_linux/05_sg_dma_test/linux-xlnx/COPYING)。内核已含该测试客户端，避免重复编译或同时绑定业务驱动。
4. 运行 `petalinux-build`，配合同一硬件设计的 `BOOT.BIN` 和 `image.ub` 启动。用 `dmesg | grep -Ei 'dma|terminating after'` 检查实际结果。默认通过条件为 `terminating after 5 tests, 0 failures (status 0)`。没有测试行先查内核配置和设备树匹配，申请通道失败查控制器与占用，超时查中断、FIFO、TLAST 和时钟复位。

## 08_startup

适用于使用 SysV init、BusyBox 和 FAT 文件系统的 PetaLinux 系统。启动服务从可信开发卡读取任务，适合重启后根文件系统会恢复原状的 initramfs。卡上的任务具有 root 权限，生产环境避免自动执行可更换介质上的脚本。

1. 把 [startup.bb](../assets/course_s4_linux/08_startup/startup/startup.bb) 与 [files/startup.sh](../assets/course_s4_linux/08_startup/startup/files/startup.sh) 按原相对路径放入 `project-spec/meta-user/recipes-apps/startup/`。配方通过 `update-rc.d` 将后者安装成 `/etc/init.d/startup`。
2. 在 `project-spec/meta-user/recipes-core/images/petalinux-image.bbappend` 中加入 `IMAGE_INSTALL_append = " startup"`。运行 `petalinux-config -c rootfs`，检查 apps 下的 startup，保存后运行 `petalinux-build`。此处使用 2017.4 的 BitBake 语法。
3. 仅在可信开发卡上启用。启动服务以 root 身份将 `/dev/mmcblk0p1` 的 FAT 分区挂载到 `/sd`，用独立的 `/bin/sh` 执行卡根目录的 `startup.sh`。卡上的脚本是用户任务，不能复制 init 脚本充当用户任务。使用 LF 换行。可用 `echo 'AX7Z020 startup OK' > /tmp/startup-result` 作为卡端脚本内容，重启后用 `cat /tmp/startup-result` 检查。
4. `start` 和 `restart` 都会执行卡端任务，任务应允许重复调用。`stop` 保留共享挂载。没有卡端脚本时跳过，挂载失败或 `/sd` 已被其他设备占用时返回失败。验收前检查 `cat /proc/mounts`，避免读到旧挂载。
