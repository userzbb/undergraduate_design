# 按任务选 AX7Z020 示例

先确认[供电、启动方式和引脚](board.md)，再从下表打开需要的源码。S1–S4 是包内分组。示例面向 Vivado、SDK 和 PetaLinux 2017.4。查阅源码无需安装工具链。构建需要目标工程提供匹配的硬件设计、IP、驱动和 BSP。

## S1 · PL 与 PS 基础

首次上电先独立验灯和串口，再验证 PS 控制 PL 的路径。LED 和按键均低有效。整板 JTAG 模式下，先下载使用的 bitstream，按硬件导出的 PS7 配置初始化时钟和 DDR，再运行对应 ELF。

| 任务 | 打开文件 | 接线与验收 |
|---|---|---|
| PL 时钟、复位和四灯 | [led.v](../assets/course_s1/01_led/led.v) 和 [led.xdc](../assets/course_s1/01_led/led.xdc) | 顶层 `led`。U18 的 50 MHz 输入周期是 20 ns。按住 KEY1 四灯亮，松开每秒翻转一次。仿真可设 `PERIOD=3` |
| 验证 PS 和串口 | [helloworld.c](../assets/course_s1/03_ps_hello/helloworld.c) | UART1 设为 BSP 标准输出，终端 115200 8N1，预期 `Hello World` |
| 私有定时器中断 | [timer.c](../assets/course_s1/04_ps_timer/timer.c) | 预分频为 0，按 A9 时钟的一半装载计数值。`tick` 清中断，主循环每秒打印计数 |
| EMIO 直连 GPIO | [控灯](../assets/course_s1/06_ps_emio/led/helloworld.c)、[按键](../assets/course_s1/06_ps_emio/key/helloworld.c)、[约束](../assets/course_s1/06_ps_emio/emio.xdc) | EMIO 宽 5，GPIO 54–57 对应四灯，58 对应 KEY1。按键上升沿发生在松开时 |
| AXI GPIO 与按键中断 | [写灯寄存器](../assets/course_s1/07_ps_axi_gpio/helloworld.c)、[按键中断](../assets/course_s1/07_ps_axi_gpio/key_irq.c)、[约束](../assets/course_s1/07_ps_axi_gpio/led.xdc) | `axi_gpio_0` 四位输出，`axi_gpio_1` 一位输入，中断接 `IRQ_F2P`。按键稳定 20 ms 后打印电平，按住时 LED1 亮 |
| 以太网 | [初始化与主循环](../assets/course_s1/08_net_test/src/main.c)、[TCP 回调](../assets/course_s1/08_net_test/src/echo.c)、[PC 校验](../scripts/echo_check.py) | GEM0 接板载 PHY，需要网线和主机。按串口给出的地址连接 TCP 7，成功返回 256 字节。定时器和 PHY 文件见 [lwIP 说明](../SKILL.md) |
| AXI 自定义 PWM | [相位累加器](../assets/course_s1/09_custom_pwm_ip/ax_pwm.v) 和 [亮度控制](../assets/course_s1/09_custom_pwm_ip/pwm.c) | 创建 AXI4-Lite 从接口，偏移 0 和 4 的 32 位寄存器分别接 `period` 和 `duty`。`rst` 高有效，`pwm_out` 接 J14。50 MHz 下步进 17180 对应约 200 Hz。亮度从暗到亮再变暗约 2 秒 |

**共享依赖**　串口问候、EMIO 控灯和 HLS 均值主机需要 [platform.c](../assets/sdk_platform/platform.c)、[platform.h](../assets/sdk_platform/platform.h)、[platform_config.h](../assets/sdk_platform/platform_config.h)。定时器、AXI 按键和 BRAM 分别引用 [single_irq.h](../assets/sdk_platform/single_irq.h)，把其目录加入头文件搜索路径。每个应用只初始化一次 GIC。合并多个中断源时共用同一 GIC 实例，用 `XScuGic_Connect` 分别注册。lwIP 使用自己的平台文件。

## S2 · 板载外设、存储和并发

除 FreeRTOS 和双核启动外，选择 CPU0 standalone BSP。硬件导出后检查 `xparameters.h` 中实际存在的设备 ID、基地址和中断号。每次选择一个应用的 `main`。

| 任务 | 源码 | 如何判断结果 |
|---|---|---|
| UART1 原样回送 | [echo.c](../assets/course_s2_sdk/01_ps_uart/echo.c) | 用 PS7 初始化 UART1，关闭终端本地回显。每发一字节应只收到同一字节一次 |
| 片内温度、电压 | [XADC](../assets/course_s2_sdk/02_ps_xadc/main.c) | 打印芯片温度、VCCINT、VCCAUX。单位为毫摄氏度和毫伏。无需给 SMA 加信号 |
| I²C 板温与时钟 | [LM75](../assets/course_s2_sdk/03_i2c_test/lm75.c)、[DS1338](../assets/course_s2_sdk/03_i2c_test/rtc_read.c) | I2C0 走 MIO50/51，100 kHz。7 位地址分别为 `0x48`、`0x68`。板温按有符号半度读取。RTC 只读时分秒，未启动振荡器时报告停止，避免覆盖原时间 |
| CAN0 内部回环 | [loopback.c](../assets/course_s2_sdk/04_ps_can/loopback.c) | 用独占 CAN0 的 BSP 执行 `XCanPs_SelfTest`。`PASS` 只说明控制器内部收发成功。验证收发器、终端和物理总线还需外部连接 |
| RS485 两路互发 | [main.c](../assets/course_s2_sdk/05_rs485_test/main.c)、[约束](../assets/course_s2_sdk/05_rs485_test/rs485.xdc) | 正确连接两路差分线。第一路由 UART0 和 MIO9 控制，第二路由 UART16550 和 AXI GPIO 控制。检查两个方向的收发结果 |
| PS 与 PL 共享 BRAM | [bram_irq.c](../assets/course_s2_sdk/07_bram_test/bram_irq.c) | 需独占双口 BRAM 和下述 PL 控制器。测试从字节偏移 16 开始的 64 字节，读回应为 5–20，预期 `BRAM PASS` |
| FreeRTOS 队列 | [led_queue.c](../assets/course_s2_sdk/09_freeos_test/led_queue.c) | FreeRTOS BSP，100 Hz tick。AXI GPIO 0 通道 1 的最低位接 K14。生产任务每 500 ms 发送一个电平，消费任务独占 LED2 |
| 简单 DMA 回环 | [dma_intr.c](../assets/course_s2_sdk/10_dma_loopback/dma_intr.c) | 禁用 SG，MM2S 经保留 TLAST 的 AXI4-Stream FIFO 接回 S2MM。两个 32 位内存通道经 HP 访问 DDR。先启动接收，完成后失效接收缓存，预期 `PASS: 2 x 320 bytes` |
| 只读 SD | [sd_read.c](../assets/course_s2_sdk/20_sd_hdmi_out/sd_read.c) | BSP 启用 xilffs 和 SD0。用已存在 `BOOT.BIN` 的 FAT 卡，比较文件前 16 字节。应用只读文件，无需 HDMI |

### BRAM 寄存器约定

PS 访问 AXI BRAM Controller 的端口 A，PL 控制器访问端口 B。示例 BRAM 窗口为 `0x40000000` 起的 4 KiB，控制器基址为 `0x43C00000`。控制寄存器偏移 0 的 bit 0 启动，硬件接受后清零，bit 1 清完成中断。偏移 4、8、12 分别为初值、字节长度和字节起点。长度须大于零，起点和长度按 4 字节对齐，范围不得越过窗口。PL 按地址递增写入 `初值 + 字序号`，结束后拉高中断。缺少这套 PL 逻辑时无法运行该应用。

### 双核 AMP 启动

分别构建 [CPU0](../assets/course_s2_sdk/08_dualcore_amp/cpu0.c) 和 [CPU1](../assets/course_s2_sdk/08_dualcore_amp/cpu1.c)，两边都加入 [mailbox.h](../assets/course_s2_sdk/08_dualcore_amp/mailbox.h)。仅用于独占双核、1 GiB DDR 的裸机环境。CPU1 BSP 启用 `USE_AMP`，避免第二次初始化共享硬件。

- CPU0 的 DDR 起点 `0x00100000`，长度 `0x1FF00000`。CPU1 的 DDR 起点及入口 `0x20000000`，长度 `0x1FFFFF00`。核对各 ELF 的入口、堆栈和加载区间。
- 保留 `0x3FFFFF00` 起的 256 字节。两核将包含邮箱的整个 1 MiB 段映射为普通非缓存内存。此段不要放依赖缓存性能的缓冲区。
- 先装入两个 ELF，保持 CPU1 处于 Zynq 启动等待循环，只启动 CPU0。CPU0 将 CPU1 入口写入高端 OCM 的 `0xFFFFFFF0`，同步后发 `SEV`。CPU1 回写就绪值。5 秒内应打印 `CPU1 ready`。超时先查启动状态、向量、共享区属性和 CPU1 链接地址。

## S3 · HLS

先执行 C 仿真，再综合 IP，最后在 Vivado 接入并为 SDK 重新生成驱动。灯控 IP 需要核对综合报告中的启动间隔 `II=1`，时钟和周期值必须配套。布尔输出 `led` 接低有效 LED1，约束使用综合后导出的实际端口名。

- [自由运行灯控](../assets/course_s3_hls/01_led_control/led_control.cpp) 的顶层为 `led_control`。50 MHz 下每 2500 万周期翻转一次。
- [寄存器灯控](../assets/course_s3_hls/02_led_register/led_register.cpp) 的顶层为 `led_register`。[SDK 控制程序](../assets/course_s3_hls/02_led_register/main.c) 经 AXI-Lite 设置总周期和高电平周期。100 MHz 下亮灭各 0.5 秒。总周期为零时保持灭灯。
- [均值计算](../assets/course_s3_hls/average_float/average_float.cpp) 的顶层为 `average_float`。`m_axi` 访问 DDR，AXI-Lite 设置指针和数量，完成中断接 PS。[SDK 主机](../assets/course_s3_hls/average_float/helloworld.c) 写回数据缓存后启动计算。输入 1–1024 个数，超界返回零。主机测试向量预期均值约 1.7。

## S4 · Linux

- [内核 SG DMA 回环](petalinux.md#05_sg_dma_test) 包含设备树、内核选项、测试客户端和日志判据。不要混用简单模式和 SG 硬件导出。
- [SD 卡启动任务](petalinux.md#08_startup) 包含 SysV init 配方和挂载脚本。只允许可信开发卡提供开机任务。
