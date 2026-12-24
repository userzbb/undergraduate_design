---
name: ax7z020
description: >-
  ALINX/黑金 AX7Z020 (non-B) development board and AC7Z020 core board facts for
  Zynq-7000 xc7z020clg400-2: pin/ball/Bank lookup, XDC constraints, PS7 MIO and
  peripherals, power, clocks, SW1 boot, and how to combine with AMD Ross Skills.
  Use when the request mentions AX7Z020, AC7Z020, 黑金 Zynq-7000, PL pins, MIO,
  LEDs/KEYs, DDR3, QSPI, UART1, Ethernet, I2C, CAN, RS485, HDMI, MIPI, XADC, or
  Vivado block-design work on this board. Confirm the board variant first:
  non-B AX7Z020 is the default; AX7Z020B and AX7020 have different pinouts.
license: MIT
metadata:
  version: "2.0.0"
  stage: stable
---

# AX7Z020 板级知识

## 0. 先确认板型（硬规则）

- 未特别说明时，本 skill 只描述：**AX7Z020（非 B 版）底板 + AC7Z020 核心板**，器件 `xc7z020clg400-2`（`XC7Z020-2CLG400I`）。
- 只要用户说 **AX7Z020B / B 版 / AX7020**，不要使用本 skill 的 `pins.csv`、`connectors.csv` 或下文引脚结论。先读 [boards.md](references/boards.md)，改用对应板型的官方原理图和管脚表。
  - 例：AX7020 的 `led[0..3]` 是 `M14/M15/K16/J16`、`rst_n` 是 `N15`；在 AX7Z020 上 `M14/M15` 是 `KEY2/KEY1`。串板会直接把按键脚当灯脚。
- `references/pins.csv` 与 `references/connectors.csv` 是用户整理并核对的 **AX7Z020 非 B 版** 引脚表，是本板引脚的最高权威。**不要用 B 版或 AX7020 仓库的 XDC 覆盖它们；也不要把官方示例 XDC 整份复制到非 B 版工程。**
- 板型不明且引脚会随板型变化时先问用户；按非 B 版假设时必须标出风险。明确 B 版或 AX7020 时，在回答开头声明“板型不同，本 skill 引脚表不适用”。

## 1. 证据优先级

1. **用户核对过的非 B 版引脚 CSV**（`pins.csv` / `connectors.csv`，校验和见 [evidence.md](references/evidence.md)）——引脚/球位/连接器事实的最高权威。
2. **AX7Z020 非 B 版原理图与用户手册**（在线 PDF 链接见 [evidence.md](references/evidence.md) §1.1）。手册/原理图文字冲突时以原理图和 CSV 为准，并在回答中标出冲突。
3. **官方在线文档**：AC7Z020 / AX7Z020B / AX7020 User Manual（`docs.alinx.com`）与 2023.1 ReadTheDocs / 官方 PDF（见 [boards.md](references/boards.md)）。
4. `alinxalinx/AX7Z020B_2023.1`：**B 版仓库**（默认分支 `master`，Vivado 2023.1 例程；仓库内同时放了非 B 版与 B 版原理图，务必看文件名）。
5. `alinxalinx/AX7020_2023.1`：**另一块板**，仅在用户明确使用 AX7020 时参考。
6. 网上答案 / 模型记忆：每条都必须能回溯到上述来源，否则不要作为结论。

矛盾时：用户核对的非 B 版 CSV/原理图 > 手册文字 > 官方在线文档 > 官方例程 > 网上说法；并在回答中明确说出冲突与依据。

## 2. 关键约束速查（完整引脚/外设表在 [board.md](references/board.md)）

- 器件：`xc7z020clg400-2`（XC7Z020-2CLG400I），AC7Z020 核心板；PS 时钟 `PS_CLK` E7 = 33.333333 MHz；PL 晶振 `PL_GCLK1` U18 = 50 MHz（20 ns）；`PS_POR_B` C7、`DONE` R11。
- DDR3 1 GiB（2× `MT41K256M16TW-107`，32 位，PS Bank 502，533 MHz）；QSPI `W25Q256FVEI` 32 MiB（MIO1–6）。
- 电源：**任何 I/O 禁止接 5 V**；Bank500(MIO0–15)=3.3 V，Bank501(MIO16–53)=1.8 V，Bank13/34=3.3 V，Bank35 默认 3.3 V（J28=2.5 V，J29=1.8 V，**禁止同时短接**）。
- 启动 SW1：**JTAG = ON/ON；QSPI = OFF/ON；SD = OFF/OFF**（断电改，重新上电）。
- UART1（MIO48/49）115200、GEM0（MIO16–27 + MDIO 52/53，PHY KSZ9031RNX 地址 0x01）、I²C0（MIO50/51：24LC04/DS1338 0x68/LM75 0x48）、USB0、SD0、CAN0/1、RS485、FAN_PWM（PS_MIO0）、LED/KEY（PL Bank35）、JTAG J3、扩展口 J20/J21、HDMI/MIPI/XADC 的球位与分配全部见 [board.md](references/board.md)。
- 机理、外设地址/驱动/缓存一致性、PS7 检查清单见 [mechanisms.md](references/mechanisms.md)。

## 3. 每次回答/设计前怎么做

1. **先确认板型**（见第 0 节）。
2. **查引脚**：
   - 先查 [connectors.csv](references/connectors.csv)：按 `connector` + `pin` 得到 `net` / `ball` / `bank`。
   - 再用 `ball` 查 [pins.csv](references/pins.csv)：得到 `amd_pin` / `bank` / `mio` / `group` / `signal` / `core_pin` / `base_pin` / `note`。
   - 检查冲突：Bank 电压与 `IOSTANDARD` 是否匹配；是否被 HDMI/以太网/PS 等板载外设占用；是 PS MIO 还是 PL IO；是否需要 EMIO 顶层端口。
3. **涉及 Vivado / PS7 / BD / 仿真 / 调试**：按 [ross-workflow.md](references/ross-workflow.md) 使用 Ross Skills 和 MCP 工具，不要手写 Tcl 绕过。
4. **需要机理、电平、驱动或软件约定**：读 [mechanisms.md](references/mechanisms.md)。
5. **回答时写清**：信号、球位、Bank、MIO/外设、有效电平、证据来源（文件 + 页/章节）；并区分静态核对、仿真、综合、上板实测。

## 4. 最容易犯的错（必须检查）

- **不要把 PS MIO 写进 PL XDC**：MIO0–53 在 PS7 里配置；只有经 EMIO 路由到 PL 顶层后，才在 PL XDC 约束对应端口。
- **LED/KEY 是 PL Bank35 的物理 IO，不是固定编号的 EMIO**：官方 `06_ps_emio` 只是把 EMIO 路由到这些 PL 脚；GPIO 编号随工程/内核变化，不能当板级事实。
- **不要把 `hdmi_oen`（V16）和 J20-21 同时使用**：它们是同一个球。
- **J20/J21 的 `clk` 丝印不等于时钟脚**：J20-15/16（R17/R16）不是时钟专用脚；可用的时钟脚见 [board.md](references/board.md)（J20 11/12、13/14、29/30；J21 25/26、29/30）。
- **排针网名与芯片 P/N 可能相反**（如 J20-9 网名 `IO1_4N`，球位 T11 实为 `IO_L1P_T0_34`）：以 `pins.csv` 的 `amd_pin` 为准。
- **J28 与 J29 不能同时短接**；Bank35 改了电压后，XDC 的 `IOSTANDARD` 必须同步改为 `LVCMOS25`/`LVCMOS18`，并核对整 Bank 的 VCCIO35。
- **PHY 地址为 `0x01`**；上板用 MDIO 读取 PHY ID 确认，设备树 PHY 节点 `reg` 与实测一致。
- **核心板连接器 J29/J30 ≠ 底板丝印 J1/J2**；本 skill 的 CSV 用核心板命名 `J29/J30`。
- **不要拿 `AX7Z020B_2023.1` 的 B 版原理图/引脚，也不要用 `AX7020_2023.1` 的 XDC。**

## 5. 参考资料

- [board.md](references/board.md)：电源/Bank 电压、启动与 JTAG、LED/KEY/EMIO、连接器与 MIO 总表、其他 PL 外设引脚。
- [mechanisms.md](references/mechanisms.md)：DDR3/PS7、时钟复位、QSPI/SD、GEM0、I2C0 传感器、USB、CAN、RS485、HDMI、MIPI、XADC、风扇等细节与软件约定。
- [boards.md](references/boards.md)：AX7Z020（非 B）/ AX7Z020B / AX7020 三种板型的区别与各自官方资料。
- [ross-workflow.md](references/ross-workflow.md)：与 Ross Skills（Vivado/IPI/HLS/调试/嵌入式）配合的流程、版本门槛、XDC/PS7 检查清单。
- [evidence.md](references/evidence.md)：来源、CSV 哈希与需上板确认项。
- [pins.csv](references/pins.csv)、[connectors.csv](references/connectors.csv)：400 个芯片球位与 330 个连接器管脚。
