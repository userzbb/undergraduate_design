# 板型区分：AX7Z020（非 B）、AX7Z020B、AX7020

本 skill 只针对 **AX7Z020（非 B 版）+ AC7Z020 核心板**。以下三块板不可混引脚、不可混 XDC、不可混 PHY/RTC 型号。用户提到具体板型时按本节切换资料来源。

## 1. 快速识别

| 说法 | 板型 | 本 skill 的 `pins.csv`/`connectors.csv` 是否可用 |
|---|---|---|
| AX7Z020、AC7Z020、黑金 AX7Z020（未说 B） | **AX7Z020 非 B 版（默认）** | **可用（唯一权威）** |
| AX7Z020B、AX7Z020 B 版 | AX7Z020B | **不可用**，用 B 版原理图/官方仓库 |
| AX7020 | AX7020（另一款底板） | **不可用**，用 AX7020 官方仓库/手册 |

核心板均为 AC7Z010/AC7Z020，器件均为 XC7Z020-2CLG400I，但底板外设和 PL 引脚分配不同。

## 2. 三块板的关键差异

| 项目 | AX7Z020（非 B，本 skill） | AX7Z020B | AX7020 |
|---|---|---|---|
| 官方仓库 | 无单独的 2023.1 非 B 仓库；B 仓库里也放了非 B 原理图 | `alinxalinx/AX7Z020B_2023.1`（分支 `master`） | `alinxalinx/AX7020_2023.1`（分支 `master`） |
| 原理图文件（在线，官方仓库内） | [ax7z010_ax7z020_SCH.pdf](https://github.com/alinxalinx/AX7Z020B_2023.1/blob/master/Hardware/01_SCH/ax7z010_ax7z020_SCH.pdf)、[ac7z010_ac7z020_SCH.pdf](https://github.com/alinxalinx/AX7Z020B_2023.1/blob/master/Hardware/01_SCH/ac7z010_ac7z020_SCH.pdf) | [ax7z010B_ax7z020B_SCH.pdf](https://github.com/alinxalinx/AX7Z020B_2023.1/blob/master/Hardware/01_SCH/ax7z010B_ax7z020B_SCH.pdf)（同仓库也有非 B 版 PDF，注意文件名） | [AX7020开发板原理图V2.0.pdf](https://github.com/alinxalinx/AX7020_2023.1/blob/master/Hardware/01_SCH/AX7020%E5%BC%80%E5%8F%91%E6%9D%BF%E5%8E%9F%E7%90%86%E5%9B%BEV2.0.pdf)、[AX7010_AX7020管脚.xlsx](https://github.com/alinxalinx/AX7020_2023.1/blob/master/Hardware/01_SCH/AX7010_AX7020%E7%AE%A1%E8%84%9A.xlsx) |
| 核心板 DDR3 | 2× **MT41K256M16TW-107**，共 1 GiB，32 位 | 同非 B | 2× **H5TQ4G63AFR-PBC**（兼容 MT41J256M16RE-125），共 1 GiB，32 位 |
| 以太网 PHY | **KSZ9031RNX**（Micrel），PHY 地址原理图为 0x01 | 原理图器件为 **JL2121D**（原理图同时标有兼容型号 RTL8211F；README_CN 写 JL2121），PHY 地址仍为 001 | **RTL8211E-VL**（Realtek），PHY 地址仍为 001 |
| RTC | **DS1338**（I²C，0x68，PS I²C0） | **DS1338Z-33**（同系列 I²C RTC，封装/型号后缀不同） | **DS1302**（三线接口，接 PL Bank34/35：SCLK R19、RESET L15、DATA L14） |
| EEPROM 24LC04 | 接 PS I²C0（MIO50/51），与 DS1338、LM75 共用 | 见 B 版原理图 | 接 PL Bank34：SCL T19、SDA U19（软件模拟 I²C） |
| 温度传感器 LM75 | **LM75**（0x48，PS I²C0，分辨率 0.5 °C） | 见 B 版原理图 | 原理图和手册均无 LM75/温度传感器 |
| 底板 1.8 V/3.3 V 电源芯片 | **TLV62130RGT ×2** | **ETA1471FT2G ×2** | **TLV62130RGT**（原理图出现 4 处） |
| Bank35 供电 | `SPX3819M5-ADJ` + J28/J29（默认 3.3 V / J28=2.5 V / J29=1.8 V） | 同非 B | `SPX3819M5-3-3` 固定 3.3 V（要改需更换 LDO，无跳帽选择）；J28/J29 是 USB Host/Slave 模式跳线 |
| PL 50 MHz 晶振 | 50 MHz（U18） | **SiT8008BI21-33E-50.000000**（U18） | 50 MHz（U18） |
| JTAG 与启动选择 | 外接 JTAG 座 J3；SW1 两位拨码（JTAG ON/ON、QSPI OFF/ON、SD OFF/OFF） | 见 B 版原理图/手册 | 板载 **FT232HL USB JTAG**；启动由 `J13` 跳线选择（左=SD、中=QSPI、右=JTAG） |
| USB | 1× USB2.0 Host Type-A（USB3320C） | 见 B 版原理图 | USB3320C，提供 Host Type-A 与 Micro USB Slave 两个接口，跳线切换模式 |
| 扩展口 | J20（Bank34）、J21（Bank35），2×40 针各 34 IO | 见 B 版原理图 | J10/J11 两个 2×40 针 PL 扩展口 + **J12 12 针 PS PMOD**（MIO7–15） |
| 用户 LED | 4 个，PL Bank35（低有效）：LED1 J14、LED2 K14、LED3 J18、LED4 H18 | 见 B 版原理图（B 版仓库示例 XDC 与上述相同；仍以 B 版原理图为准） | 6 个（低有效）：2×PS + 4×PL。PL LED1=M14、LED2=M15、LED3=K16、LED4=J16（AX7020 官方 `01_led` XDC）；PS LED 为 MIO0/MIO13（AX7020 文档/原理图） |
| 用户按键 | 4 个 PL，按下为低：KEY1 M15、KEY2 M14、KEY3 L17、KEY4 L16 | 见 B 版原理图 | 7 个（按下为低）：1 个复位 + 2×PS + 4×PL。PL KEY1=N15、KEY2=N16、KEY3=T17、KEY4=R17（AX7020 官方 `06_key` XDC）；`N15` 在部分例程中也作为 `rst_n`；PS KEY 为 MIO50/MIO51（AX7020 文档/原理图） |
| 资料形态 | 2019 款用户手册/原理图（非 B）；Vivado 2017.4 旧例程 | 2023.1 官方仓库（含 RST/HTML 文档、自动建工程 Tcl） | 2023.1 官方仓库（含 PYNQ/Linux 课程） |

> 注：`AX7Z020B_2023.1` 仓库的 README_CN 标题同时写“AX7Z020、AX7Z020B”，所以仓库中同时出现两种板型的原理图并不奇怪；判断依据只能是**文件名**和**板型标识**。不要因为目录名含 AX7Z020B 就以为其例程引脚一定与 B 版或非 B 版相同。
>
> 以上 B 版/非 B 版差异来自 ALINX B 仓库内两份原理图逐项比对（`ax7z010_ax7z020_SCH.pdf` 非 B 2019-06-12 Rev1.0；`ax7z010B_ax7z020B_SCH.pdf` B 2022-11-25 Rev1.0）。两版核心板、J28/J29 的 VCCIO35 三档、FAN_PWM=PS_MIO0、LED1–4 与 KEY1–4 球位相同；使用 B 版时仍以 B 版原理图为最终依据。

使用规则见 [SKILL.md](../SKILL.md) §0。

## 3. 官方在线资料

官方手册（AC7Z020 / AX7Z020B / AX7020）、2023.1 ReadTheDocs 与 PDF 直链见 [evidence.md](evidence.md) §1.3。



