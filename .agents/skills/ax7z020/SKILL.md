---
name: ax7z020
description: 为 ALINX 黑金 AX7Z020 非 B 版开发和调试 Zynq-7000 工程。用户提到 AX7Z020、AC7Z020，或在此板上查引脚、写 Vivado XDC、RTL、PS7、SDK 裸机、lwIP、DMA、AMP、FreeRTOS、HLS、PetaLinux 时使用。根据任务读取随包 Markdown、引脚表和源码。
metadata:
  version: "1.2.0"
---

# AX7Z020 开发与调试

确认型号为 AX7Z020 + AC7Z020，器件 `xc7z020clg400-2`。AX7Z020B、AX7020、AX7Z010 的接线须各自确认。所有链接相对所在文档。查 [S1–S4 示例与验收条件](references/courses.md)，只打开相关源码及依赖。构建前核对用户工程的工具版本、IP 和硬件导出。

## 查板卡

- [接线、SW1 启动、供电、MIO、JTAG 和 PL](references/board.md)。默认没有配套模块，优先使用板载资源。Bank 35 默认 3.3 V，改档标注有冲突，核实实板后再改。I/O 禁接 5 V。
- [球位表](references/pins.csv) 按 `signal`、`mio`（如 MIO48）或 `ball` 查询。[连接器表](references/connectors.csv) 用 `connector` 加 `pin` 查，再按 `ball` 关联。`J21-22` 的球位叫 J20。J29-119/120 未知，`PACKAGE_ONLY`、`UNSPECIFIED` 不表示空闲。
- MIO 在 PS7 配置，EMIO 引到顶层才写 XDC。按工程端口、实测 Bank 电压和已有约束检查引脚冲突。答复给出端口、球位、Bank、有效电平及查证来源。

## 按任务打开源码

示例使用 Vivado / SDK / PetaLinux 2017.4。裸机示例中的每个 `main` 是独立应用。用对应硬件导出生成 standalone BSP，设备 ID、IRQ、地址和 IP 驱动以当前 `xparameters.h` 为准。“原例”保留厂商源码，“精简实现”是独立编写的同用途源码。

- [S1 基础](references/courses.md) 包括串口问候、私有定时器、AXI 按键中断和 PWM 寄存器接线。
- [S2 板载外设和并发](references/courses.md) 包括 UART、RTC、CAN 回环、BRAM、双核 AMP、FreeRTOS 和只读 SD。
- [S3 HLS](references/courses.md) 包括自由运行、AXI-Lite 灯控和 DDR 均值计算。

### 千兆以太网、lwIP、08_net_test

1. 读原例 [main.c](assets/course_s1/08_net_test/src/main.c) 的 `main`，再读 [echo.c](assets/course_s1/08_net_test/src/echo.c) 的 `start_application`、`accept_callback`、`recv_callback`。启动横幅写 6001，实际 `tcp_bind` 端口为 **7**。DHCP 超时回退 192.168.1.10/24，按串口打印的地址测试。同网段多板须分配唯一 MAC。
2. ARM 工程还需 [platform_zynq.c](assets/course_s1/08_net_test/src/platform_zynq.c)、[platform.h](assets/course_s1/08_net_test/src/platform.h)、[platform_config.h](assets/course_s1/08_net_test/src/platform_config.h)。检查 `init_platform`、私有定时器中断、`TcpFastTmrFlag`、`TcpSlowTmrFlag` 和循环里的 `xemacif_input`。不要混入其他应用的 `sdk_platform`。原 BSP 为 lwIP 1.4.1 RAW，`NO_SYS=1`、`LWIP_DHCP=1`、`TCP_WND=2048`、`TCP_SND_BUF=8192`。
3. 原例 PS GEM0 基地址 `0xE000B000`，RGMII 走 MIO16–27，MDC/MDIO 走 52/53，KSZ9031RNX 默认 PHY 地址 3。网卡不协商时查 [xemacpsif_physpeed.c](assets/course_s1/08_net_test/bsp/xemacpsif_physpeed.c) 的 `get_phy_speed_ksz9031` 和 PHY ID 分支。随包驱动基于 `2017_4` 补丁，修正了 KSZ9031 和 JL2121 协商超时分支的空返回，按 `phy_setup` 约定返回 `XST_FAILURE`。仅用于同版 BSP，不能作为应用源重复链接。原工程 `net_test.xdc` 的 Y9 与 PL RGMII 约束不适用本板 PS 网口，已排除。
4. PC 连接板卡后从 Skill 目录运行 `python scripts/echo_check.py 板卡IP`，见 [校验脚本](scripts/echo_check.py)。预期 `PASS: 256 bytes`。原回调仅处理 `p->len`，发送空间不足仍释放缓冲，关闭后还访问 PCB。移植时处理整条 pbuf 链、发送背压和关闭返回值，别把小包成功当作持续吞吐验证。

### PL、GPIO 和串口

- **独立 PL 点灯**　精简实现 [led.v](assets/course_s1/01_led/led.v) + [led.xdc](assets/course_s1/01_led/led.xdc)，顶层 `led`。U18 输入 50 MHz，KEY1 低有效复位。默认四灯每秒翻转一次，仿真可将 `PERIOD` 设为 3。
- **PS 经 EMIO**　原例 [控灯](assets/course_s1/06_ps_emio/led/helloworld.c) 或 [按键中断](assets/course_s1/06_ps_emio/key/helloworld.c) 配合 [emio.xdc](assets/course_s1/06_ps_emio/emio.xdc)。EMIO 宽 5，GPIO 54–57 驱动 LED1–4，58 对应 KEY1。原例上升沿表示松开，移植时让中断共享标志具备可见性并消抖。
- **AXI GPIO**　原例 [寄存器写灯](assets/course_s1/07_ps_axi_gpio/helloworld.c) 和 [led.xdc](assets/course_s1/07_ps_axi_gpio/led.xdc)。原地址 `0x41200000`，DATA/TRI 偏移 0/4。移植优先用 `Xil_Out32` 并核对当前地址表。
- **RS485**　原例 [双路互发](assets/course_s2_sdk/05_rs485_test/main.c) 和 [rs485.xdc](assets/course_s2_sdk/05_rs485_test/rs485.xdc)。PS UART0 + MIO9 控制第一路，PL UART16550 + AXI GPIO 控制第二路。需要正确连接两路差分总线。PC 调试串口另走 UART1，115200 波特。

### 数据传输、传感器和 HLS

- **AXI DMA**　精简实现 [dma_intr.c](assets/course_s2_sdk/10_dma_loopback/dma_intr.c)。关闭 SG，两个 32 位内存通道经 HP 访问 DDR，MM2S → AXI Stream FIFO → S2MM，传递 TLAST。S2MM 中断接 PS GIC，原 BSP 为 IRQ 62。先接收后发送，完成后失效接收缓存，比较两组不同数据。预期 `PASS: 2 x 320 bytes`。失败查两通道状态、IRQ 和 TLAST。SG 的 BD 环不能直接套用此代码。
- **片内与板温**　精简实现 [PS XADC](assets/course_s2_sdk/02_ps_xadc/main.c) 读取芯片温度和两路电压，[LM75](assets/course_s2_sdk/03_i2c_test/lm75.c) 经 I2C0 读板上温度。LM75 地址 0x48，结果是有符号半度值。两者温度均以毫摄氏度打印。
- **HLS**　精简核心 [average_float.cpp](assets/course_s3_hls/average_float/average_float.cpp) 配原例 [SDK 主机](assets/course_s3_hls/average_float/helloworld.c)。顶层 `average_float`，1–1024 个浮点数，m_axi 访问 DDR，AXI-Lite 控制，完成中断接 PS。重新生成 `xaverage_float.h`。主机用 1024 点，预期均值约 1.7。先用 C 仿真校验再集成。
- EMIO 控灯与 HLS 主机共用一份原例 [platform.c](assets/sdk_platform/platform.c)、[platform.h](assets/sdk_platform/platform.h)、[platform_config.h](assets/sdk_platform/platform_config.h)。只在这些应用中加入该目录的源文件及头文件搜索路径。

### PetaLinux（S4）

- **SG DMA 环回**　从 [S4 PetaLinux 说明](references/petalinux.md#05_sg_dma_test) 进入原版内核测试客户端 `axidmatest.c`、设备树和内核配置。MM2S → AXI4-Stream FIFO → S2MM 在板内闭环。核对 HDF 和当前 `pl.dtsi` 后构建，串口日志预期 `5 tests, 0 failures`。
- **SD 卡开机自启**　从 [启动配方和脚本](references/petalinux.md#08_startup) 进入 `startup.bb` 和 `startup.sh`。PetaLinux 2017.4 的 SysV init 挂载第一张 SD 卡的第一分区到 `/sd`，再执行该分区上的 `startup.sh`。

## 构建边界和交付

示例提供应用逻辑与接口约定。Vivado 硬件工程、自动生成的 BSP 和启动镜像由目标工程提供。Xilinx SDK 文件受原授权中的设备使用条件约束，Linux 测试客户端使用 GPLv2。

改工程前保留原件。报告具体文件与符号、版本差异、可观察的通过条件和已完成的检查。区分语法检查、仿真、综合、上板四种证据。烧写 Flash、覆盖 SD 或替换全局库前确认用户授权。
