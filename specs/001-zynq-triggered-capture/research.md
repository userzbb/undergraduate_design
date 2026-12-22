# Research — 技术选型

## 板卡、工具和启动

**决定** 以 AMD 2026.2 为硬件和 EDF Linux 工具基线。优先验证板卡专用 DDR、UART1 和 GEM0，再并入 PL DMA。SD 用于常规启动。Windows 运行 Vivado，Ubuntu 24.04 LTS 虚拟机原生构建 EDF。 [板卡资料](../../.agents/skills/ax7z020/references/board.md) · [AMD Yocto manifests](https://github.com/Xilinx/yocto-manifests)

**理由** 让硬件导出、内核设备树和镜像共享同一套硬件描述。厂商署名的 2023.1 以太网例程明确选 `xc7z020clg400-2`，FCLK0 100 MHz、UART1 MIO48/49、GEM0 MIO16–27、MDIO MIO52/53、SDIO0 MIO40–45。它使用 PS7 DDR 模板 `MT41J256M16 RE-125`，板级资料记录的实物为 `MT41K256M16TW-107`。这份 Tcl 是下一步核对 PS7 参数的依据，目标板的载板版本和 PHY 仍按非 B 版资料核对。 [厂商署名例程镜像](https://github.com/dkargus/AX7Z020_2023.1/blob/5d388db3e47664bd90e8c4eac1a564affa33fd2b/course_s1_fpga/08_net_test/Vivado/auto_create_project/ps_config.tcl)

**比较** 不同代工具可单独验证 HDL，但项目导出和系统镜像需要锁定实际兼容组合。裸机便于初测，但毕业设计的交付需要 Linux 驱动和用户态常规入口。

## AXI DMA 与缓冲池

**决定** 选 S2MM、SG、多个可回收 DMA 缓冲和用户态阻塞 `read`/`poll`，任一时刻只有一个在途描述符。2026.2 的 Xilinx DMA 驱动按提交批次设置中断合并阈值，单描述符保证任意整帧终止都能收到完成中断。PL 短缓存覆盖完成回调重提交流水。DMA 映射使用对应设备，按描述符完成或取消管理所有权。AMD 检索结果命中的是通用 DMA、ZC702 CDMA/HP 与频谱分析案例。 [AMD 2026.2 AXI DMA 驱动](https://github.com/Xilinx/linux-xlnx/blob/2359d0510eff9cee18cfe9577ce81704611e8d72/drivers/dma/xilinx/xilinx_dma.c)

**理由** 能区分硬件、DMA 完成和用户态交付，避免循环 DMA 覆盖未消费的数据。验收所需数据带宽约 4.125 MB/s，后续通过实测确认。

**比较** 循环 DMA 和 `mmap` 可以减少部分开销，同时引入用户归还、覆盖和映射寿命问题。初版接口先测实际复制成本。 [AMD AXI DMA PG021](https://docs.amd.com/r/en-US/pg021_axi_dma) · [Linux DMAengine client guide](https://docs.kernel.org/driver-api/dmaengine/client.html)

## 一次性触发与直播/归档

**决定** PL 标记事件索引，应用保存前后窗口。直播用固定长度 UDP 数据报，事件文件和最终计数走 SSH/SCP。接收统计由同一会话的终态发送前缀结算。

**理由** PL 标记从采样域产生，软件调度不改变触发位置。连续直播与完整事件保存各有可验证的交付边界。需要证明的是端到端的数据一致性和故障定位。

**比较** 在 PL 实现完整记录会把窗长、状态和文件交付带入硬件设计。TCP 直播会把电脑停止接收表现为板端阻塞。当前方案能单独观察接收缺失。
