---
name: ax7z020
description: 为 ALINX 黑金 AX7Z020 非 B 版开发和调试 Zynq-7000 工程提供板级事实。用户提到 AX7Z020、AC7Z020，或需要查该板引脚、MIO、连接器、启动、供电、Bank 电压、PS7 配置、板载外设接线时使用。通用 Vivado、Vitis、HLS、PetaLinux 工作流交给 Ross Skills 和当前工程。
metadata:
  version: "1.3.0"
---

# AX7Z020 板级知识

确认型号为 AX7Z020 + AC7Z020，器件 `xc7z020clg400-2`。AX7Z020B、AX7020、AX7Z010 的接线须各自确认。本 Skill 只提供板卡事实与硬件约束，不携带教学例程源码。

## 查板卡

- [接线、SW1 启动、供电、MIO、JTAG 和 PL](references/board.md)。默认没有配套模块，优先使用板载资源。I/O 禁接 5 V。
- [球位表](references/pins.csv) 按 `signal`、`mio`（如 MIO48）或 `ball` 查询。
- [连接器表](references/connectors.csv) 用 `connector` 加 `pin` 查，再按 `ball` 关联。`J21-22` 的球位叫 J20。J29-119/120 未知；`PACKAGE_ONLY`、`UNSPECIFIED` 不表示空闲。
- Bank 35 默认 3.3 V，底板 J28/J29 都断开；2.5 V 与 1.8 V 档位存在相反标注。改档前断电核对实板，改后测 VCCIO35 并核对整个 Bank，勿同时短接。
- 核心板同名 J29 是板间连接器，和底板供电选择 J29 不是同一个东西。

## 板级固定事实

- **时钟与复位**：PL 50 MHz 输入在 U18（Bank 34，周期 20 ns）；PS_CLK 在 E7，33.333333 MHz；PS_POR_B 在 C7；DONE 在 R11。PS FCLK 和 PS7 时序以当前硬件工程为准。
- **存储和启动**：1 GiB DDR3（PS Bank 502，2×16 位 MT41K256M16TW-107）；QSPI 为 W25Q256FVEI，32 MiB。SW1 的 JTAG/QSPI/SD 档位见 [board.md](references/board.md)。
- **调试串口**：Mini USB CP2102GM 接 UART1，MIO48/49，115200 8N1。
- **以太网**：PS GEM0 基地址 `0xE000B000`，RGMII 走 MIO16–27，MDC/MDIO 走 MIO52/53，板载 PHY 为 KSZ9031RNX，默认 PHY 地址 3。该网口是 PS GEM，不是 PL RGMII；不要套用网上 PL RGMII 引脚约束。
- **I²C0**：MIO50/51，100 kHz 级别。板上 24LC04、DS1338（7 位地址 `0x68`）和 LM75（`0x48`）共用该总线。LM75 温度按有符号半度值读取。
- **EMIO 映射**：GPIO 54–57 对应 LED1–4，GPIO 58 对应 KEY1。LED 低亮，KEY1 按下为低；EMIO 只有路由到 PL 顶层后才需要写 XDC。
- **RS485**：第一路由 PS UART0（MIO14/15）和 MIO9 方向控制；第二路由 PL UART16550 和 AXI GPIO 控制。两路都需要正确的外部差分连接。
- **HDMI**：TMDS 输出在 Bank 34，输出标准用 `TMDS_33`，DDC SCL/SDA 在 V18/V17。若把 `hdmi_oen` 约束到 V16，会占用 J20-21。
- **XADC**：PS XADC 可读芯片温度、VCCINT、VCCAUX；SMA AD1/AD2 在 VAUX1/VAUX9，先核实模拟前端量程，不能按外部 5 V 直连。
- **扩展口**：J20 为 Bank 34，J21 为 Bank 35，两组均为 2×20；具体脚位和差分极性按 [board.md](references/board.md)、[connectors.csv](references/connectors.csv) 和 [pins.csv](references/pins.csv) 核对。

## 开发约定

- 通用 Vivado、Vitis、SDK 裸机、HLS、PetaLinux 流程优先使用当前可用的 Ross Skills 和实际工程配置；本 Skill 不提供旧版 SDK 例程源码。
- MIO 在 PS7 中配置；EMIO 路由到 PL 顶层后再写 XDC。按工程端口、实测 Bank 电压和已有约束检查引脚冲突；答复给出端口、球位、Bank、有效电平及查证来源。
- 构建前核对工具版本、IP 版本、硬件导出、BSP 和当前 `xparameters.h`。不要假设地址、IRQ 或设备 ID 与旧例程一致。
- 没有用户工程时，先依据板级事实给出接线和约束，再让用户提供目标器件、工具版本和外设设计。

## 交付边界

改工程前保留原件。报告具体文件与符号、版本差异、可观察的通过条件和已完成的检查。区分静态检查、仿真、综合和上板证据。烧写 Flash、覆盖 SD 或替换全局库前确认用户授权。
