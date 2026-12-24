# AX7Z020（非 B 版）外设与机制细节

适用：AX7Z020 非 B 版 + AC7Z020 核心板，XC7Z020-2CLG400I（`xc7z020clg400-2`）。
引脚/球位以 [board.md](board.md)、[pins.csv](pins.csv)、[connectors.csv](connectors.csv) 为准；本文件只写电气/软件/驱动约定。

## 1. 器件与总体资源

- 器件：Xilinx Zynq-7000 `XC7Z020-2CLG400I`，速度等级 -2，工业级，BGA400，间距 0.8 mm。
- PS：2× ARM Cortex-A9（ARMv7），每核 32 KB L1 I/D，共享 512 KB L2，256 KB OCM，片上 BootROM。
- PL：85K logic cells，53,200 LUT，106,400 触发器，220 个 18×25 DSP，4.9 Mb Block RAM，双 XADC（1 MSPS）。
- 存储：1 GiB DDR3（PS Bank 502）+ 32 MiB QSPI Flash。
- 外设：2× CAN、2× RS485、1× 千兆以太网、1× USB2.0 Host、1× USB-UART、1× MicroSD、1× HDMI 输出、1× MIPI 摄像头、2× XADC SMA 输入、EEPROM、RTC、温度传感器、风扇。

## 2. 时钟、复位、PS7 与 DDR3

### 2.1 时钟与复位

- PS_CLK 33.333333 MHz（E7）、PL 输入 50 MHz（U18，XDC 写 `create_clock -period 20.000`）、PS_POR_B C7、DONE R11；球位见 [board.md](board.md) §2。
- PS FCLK 由 PS7 配置决定（官方例程见过 50/100/150/153.33 MHz），不是板级固定值。

### 2.2 DDR3

- 2 片 Micron `MT41K256M16TW-107`，每片 512 MB，共 **1 GiB**；32 位总线（每片 16 位）；接 PS **Bank 502**；数据速率最高 1066 Mbps（533 MHz）；VTT/VREF 由 TPS51206 产生。
- 全部球位见 `pins.csv` 的 `group=DDR3`（71 行；DQS3_P W5 / DQS3_N W4）。
- **PS7 DDR 配置注意**：ALINX `06_pl_read_write_ps_ddr` 例程里 PS7 的 DDR 型号写的是 `MT41J256M16 RE-125`，与实物 `MT41K256M16TW-107` 不同；Vivado PS7 下拉列表中若有实物型号优先选实物型号，否则选兼容的 Micron 256M16 DDR3 预设，并以板卡 DDR 校准/实跑为准。
- 官方例程常见值：32 Bit 位宽、DDR3、533.333 MHz（`PCW_UIPARAM_DDR_FREQ_MHZ 533.333333` / `ACT_DDR_FREQ_MHZ 533.333374`）、`PCW_DDR_RAM_BASEADDR` 可能为 `0x00100000`、`HIGHADDR 0x3FFFFFFF`（低端可能被 FSBL/保留；**实际可用 DDR 地址范围以最终工程和链接脚本/设备树为准**，不要硬编码）。

### 2.3 PS7 配置检查清单

在 Vivado PS7 IP 中至少核对：

- Part：`xc7z020clg400-2`；`PS_CLK` = 33.333333 MHz。
- MIO 分配按 [board.md](board.md) §5；Bank500（MIO0–15）3.3 V，Bank501（MIO16–53）1.8 V；**不要给 MIO 写 PL XDC**。
- 按需使能 UART1、GEM0、I2C0、QSPI（可选 FBCLK MIO8）、SD0、USB0、CAN0/1、UART0；引脚映射见 board.md §5。
- **不要整份复制某个 ALINX 例程的 `ps_config.tcl`**：
  - `03_ps_hello` 只开了 UART1、ENET0、I2C0、QSPI、SD0、USB0，CAN0/CAN1/UART0 关闭；
  - `11_linux_base` 也关闭了 CAN0/CAN1、UART0；
  - 每个例程只开当前实验需要的 MIO，照抄会缺外设。
- 常见外设基址（来自 `06_pl_read_write_ps_ddr` 的 `system_bd.tcl`，最终以工程 `xparameters.h` 为准）：GPIO `0xE000A000`、UART0 `0xE0000000`、UART1 `0xE0001000`、I2C0 `0xE0004000`、CAN0 `0xE0008000`、GEM0 `0xE000B000`、SDIO0 `0xE0100000`、USB0 `0xE0102000`。

### 2.4 PL 访问 DDR 与缓存一致性（与本项目相关）

- Zynq-7000 的 PL→PS 端口：**HP0–HP3** 高带宽但**非缓存一致**，**ACP** 一致（经 SCU，仅一个端口）。本项目用 HP0 + AXI DMA。
- 裸机：PL 写 DDR 后、CPU 读取前，需按 32 字节缓存行对齐调用 `Xil_DCacheInvalidateRange(addr, len)`；若缓冲区 CPU 也改过，先 flush 再让 PL 写。CPU 与 PL 共享缓冲时务必注意。
- Linux：用 `dma_alloc_coherent()` 分配的内存是非缓存的，CPU 读不需要额外 cache 操作；用 `dma_map_single()` 的 streaming 映射才需要 `dma_sync_single_for_cpu/device()`。不要直接抄写 cache 维护寄存器。
- 这些是 Zynq-7000 架构通用规则（UG585），不是本板专有；具体路径选择仍需结合当前 Vivado BD。

## 3. 启动：QSPI 与 SD 卡

- 启动介质与 SW1 拨码见 [board.md](board.md) §3；SW1 在 `PS_POR_B` 释放时采样，改完需断电重启。
- QSPI：`W25Q256FVEI` 32 MiB，可用作 BootROM 启动，存放 FSBL + bitstream + 应用；D2/D3（MIO4/5）同时是启动拨码输入，上电瞬间由 SW1/上拉决定电平（球位见 board.md §5）。
- MicroSD：FAT32 根目录 `BOOT.bin`；官方提供 `ax7z020_img.bin` 恢复镜像。
- 官方例程/教程历史版本基于 Vivado 2017.4 + SDK；当前工程不要照搬旧 SDK 工程。

## 4. 调试串口 UART1

- PS UART1（MIO48 TX / MIO49 RX，球位见 [board.md](board.md) §5）。
- USB 转串口芯片：Silicon Labs `CP2102GM`，Mini USB 接口，经电平转换连接到 1.8 V MIO Bank。
- 参数：**115200，8N1**，无硬件流控（原理图只引出 TX/RX）。
- Linux 控制台常见 `console=ttyPS0,115200`（具体 ttyPS 编号取决于 PS7 里启用 UART 的顺序），需确认 PS7 把 UART1 设为 stdio。

## 5. 千兆以太网（PS GEM0）

- 控制器：PS **GEM0**，基址 `0xE000B000`（§2.3）。
- 接口：RGMII（MIO16–27；MDC/MDIO MIO52/53，球位见 [board.md](board.md) §5）；10/100/1000 Mbps 均为 RGMII（百兆时时钟 25 MHz）。
- PHY：Micrel `KSZ9031RNX`，25 MHz 晶振（Y3）；地址 **0x01**（原理图 straps）；Linux 设备树 PHY 节点 `reg` 与 MDIO 实测一致。
- 这是 PS 的 GEM0，**不是 PL 的 RGMII**，不要套用网上 PL RGMII 的引脚约束。

## 6. I²C0：EEPROM、RTC、温度传感器

- PS I2C0（MIO50 SCL / MIO51 SDA，球位见 [board.md](board.md) §5），Bank501 **1.8 V**；经 `TXS0102` 电平转换到 3.3 V 外设侧。
- 共用同一总线：
  - `24LC04` EEPROM：4 Kbit（2 × 256 × 8 bit），A0/A1/A2 决定设备地址（典型 0x50–0x57，原理图具体地址以板卡为准）。
  - `DS1338` RTC：7 位地址 **0x68**，32.768 kHz 晶振，可接 CR1220 电池；`RTC_SQW` 接 PS_MIO7（D8）。
  - `LM75` 温度传感器：7 位地址 **0x48**，分辨率 0.5 °C，温度寄存器为有符号数（按 0.5 °C 单位 / 9 位读取，注意负温符号扩展）。
- Linux 可用对应驱动（i2c-mux/rtc-ds1338/lm75），设备树里挂在 I2C0 下；地址需与实测一致。

## 7. USB0

- PHY/收发器：`USB3320C`，ULPI 接口，24 MHz 晶振。
- ULPI 信号为 MIO28–39，`OTG_RESETN` = MIO46（球位见 [board.md](board.md) §5）。
- 底板提供 USB 2.0 Host（Type-A）接口，VBUS 由 TPS2051B 限流开关控制。

## 8. SD0（MicroSD）

- PS SD0：MIO40–45（CLK/CMD/D0–D3），卡检测 `SD_CD` = MIO47（球位见 [board.md](board.md) §5）。
- MIO Bank501 为 1.8 V，底板用 `TXS02612RTW` 把 SD 卡侧转换到 3.3 V；SD 卡本身为 3.3 V 信号。
- 常用于存放 Linux 镜像和 `BOOT.bin`。

## 9. CAN0 / CAN1

- 收发器：TI `SN65HVD232`（3.3 V CAN 收发器）。
- CAN0/CAN1 的 MIO 见 [board.md](board.md) §5；PS7 使能对应 MIO，Linux 设备树使能 can0/can1（位速率按系统设计）。外部 CAN 总线需 120 Ω 终端电阻等常规接线。

## 10. RS485（两路）

- 第 1 路：PS UART0（MIO14/15）+ DE（MIO9），见 [board.md](board.md) §5。
- 第 2 路：PL Bank34，球位见 [board.md](board.md) §7。
- 收发器均为 MAX3485；两路都需要外部 A/B 差分连接（及终端电阻），仅接单端 TX/RX 无法通信。第 1 路需在 PS7 使能 UART0 并用 MIO9 控制方向；第 2 路在 PL 内实现 UART 并写 PL XDC（Bank34 3.3 V → `LVCMOS33`）。

## 11. HDMI 输出

- 结构：Zynq PL 直接输出 TMDS 差分到 HDMI Type-A，最高 1080p60。
- CLK/D0–D2 为 Bank34 差分对（球位见 [board.md](board.md) §7），输出必须用 `TMDS_33`；DDC 经 GTL2002 转换到 HDMI 侧 5 V。
- 例程的 `hdmi_oen` 使用 V16（LVCMOS33）；**V16 与 J20-21 是同一个球**，不能同时用作扩展口 IO。
- Bank34 的 `VCCIO34` 由 `R68 0R` 固定接 3.3 V，与 `TMDS_33` 匹配。

## 12. MIPI 摄像头接口

- 仅 AC7Z020 有 Bank13 可用（AX7Z010 核心板没有这些 IO）；可接 ALINX MIPI OV5640 摄像头模块。
- 高速时钟/数据、低功耗 LP 及 CAM 控制引脚见 [board.md](board.md) §7；Bank13 由 +3.3 V 供电。

## 13. XADC

- PS XADC 可读芯片温度、VCCINT、VCCAUX 等片内通道。
- 板载外部模拟输入（SMA）：AD1（VAUX1 差分）、AD9（VAUX9 差分），球位见 [board.md](board.md) §7。
  - 手册标称输入范围 **0–10 V**；不可把 5 V 直接接到 FPGA IO。前端有分压/滤波/保护电路，使用前核实量程与输入阻抗。
- AD12（VAUX12，INA199 电流检测）和 VP/VN 是板内电源检测，不是外部任意信号输入口。

## 14. 风扇

- `FAN_PWM` 接 PS_MIO0（E6，J30-88，见 [board.md](board.md) §5）；经 R181 100R 驱动 N-MOS `Q5`（NDS331N），栅极 R109 20K 下拉（默认关断）。
- MIO0 不是空闲 GPIO；若改作其他用途将失去风扇 PWM 控制。软件可用 PS GPIO/定时器产生 PWM，或开关控制。

## 15. PL LED/KEY 与 EMIO 的软件约定

- 物理引脚见 [board.md](board.md) §4：Bank35，默认 VCCIO35=3.3 V；LED 低电平点亮，KEY 按下为低（10K 上拉到 VCCIO35）。
- 使用方式：
  1. **PL 直接控制**：RTL 顶层端口在 XDC 绑定到这些球。
  2. **PS 通过 EMIO 或 AXI GPIO 控制**：EMIO 在 PS7 中引出 GPIO，再经 PL 顶层路由到这些物理球，**必须在 PL 顶层声明端口并在 XDC 绑定物理引脚**；官方 `06_ps_emio` 即如此。
- **不要假设 Linux GPIO 编号**：EMIO GPIO 在 Linux 中的 gpiochip 编号取决于 PS7 配置、内核与设备树，必须查当前系统；只有 PL 顶层端口到球位的关系是板级固定事实。

