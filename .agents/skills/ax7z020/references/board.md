# AX7Z020（非 B 版）接线与硬件事实

适用：**AX7Z020 非 B 版底板 + AC7Z020 核心板**，器件 `xc7z020clg400-2`。
`pins.csv`（400 行球位）和 `connectors.csv`（330 行连接器管脚）由用户整理并核对，是本文件的引脚权威来源。
原理图与手册在线链接见 [evidence.md](evidence.md) §1.1 / §1.3。

底板原理图中的板间连接器丝印是 **J1（对应核心板 J29）**、**J2（对应核心板 J30）**；本 skill 的 CSV 和下文统一使用核心板命名 **J29/J30**。

## 1. 电源与 Bank 电压

- 整板输入 DC 5 V。**I/O 禁止接 5 V**；J20/J21 的 2 脚是 +5 V，只可接电源输出，不可接 FPGA IO。
- 上电顺序（核心板原理图第 10 页）：**1.0 V → 1.8 V → 1.5 V → 3.3 V → VCCIO34/35**。
- 核心板电源芯片：1.0 V 为 TPS62135；1.8 V / 3.3 V / 1.5 V 为 TLV62130RGT；DDR3 的 VTT/VREF 由 TPS51206 产生。

| 电源域 | 电压 | 说明 |
|---|---|---|
| PS/PL 内核 | 1.0 V | — |
| PS/PL 辅助 | 1.8 V | Bank501 IO 1.8 V |
| DDR3 / Bank502 | 1.5 V | 另需 VTT/VREF 0.75 V |
| Bank0 / Bank500 / Bank13 | 3.3 V | MIO0–15 为 Bank500，3.3 V |
| Bank501 | 1.8 V | MIO16–53，1.8 V |
| Bank34 | 3.3 V | 底板通过 `R68 0R` 从 `VCC3V3` 接入 `VCCIO_34`；J20 标注 3.3 V Level。要改只能改硬件 |
| Bank35 | 默认 3.3 V | 底板 `U18 SPX3819M5-ADJ` 可调；J21 标注 ADJ |

### Bank35 (VCCIO35) 跳帽（已用电阻值计算核实）

底板原理图第 14 页：`SPX3819M5-ADJ`，`R108 = 33.6K`（上臂固定），`R109 = 20K`（下臂），输出公式 `VOUT = 1.235 V × (1 + R108/R109)`（图上标 `1.235V`）。

| J28 | J29 | 等效上臂 | 计算 VCCIO35 | 结论 |
|---|---|---|---|---|
| 不短接（默认） | 不短接 | 33.6K | 3.31 V | 3.3 V，默认 |
| 短接（并 52.3K） | 不短接 | 20.46K | 2.50 V | 2.5 V |
| 不短接 | 短接（并 12.7K） | 9.45K | 1.80 V | 1.8 V |
| 短接 | 短接 | 7.81K | 约 1.72 V | **非法/非标准电平，禁止** |

- 改档前断电并核对实板；改后测 VCCIO35，并检查整个 Bank 的 `IOSTANDARD`。
- 核心板同名连接器 **J29** 与底板 **J29 跳帽** 是两回事。

## 2. 时钟与复位

| 信号 | 球位 | 说明 |
|---|---|---|
| `PS_CLK` | E7 | 33.333333 MHz 有源晶振（核心板 X1） |
| `PL_GCLK1` | U18 | 底板 50 MHz 有源晶振，Bank34，周期 20 ns；XDC `create_clock -period 20.000` |
| `PS_POR_B` | C7 | 上电复位（核心板由复位监控芯片产生，底板复位按键） |
| `DONE` | R11 | FPGA 配置完成指示 |
| `BRST_KEY` | — | 底板复位按键 |

- 官方例程的 PS FCLK0 有 50、100、150、153.33 MHz（不同例程不同），**不能当板级固定值**；以实际 BD/PS7 配置为准。
- 本项目（本科毕设 `zcap_bd.tcl`）使用 `FCLK_CLK0 = 100 MHz`。

## 3. SW1 启动模式与 JTAG

底板原理图第 3 页：SW1 两位分别接 `QSPI_D3 / PS_MIO5`（第 1 位）与 `QSPI_D2 / PS_MIO4`（第 2 位），经 10K 上拉，拨到 ON 即短接到地（=0），OFF=1；启动时由 Zynq BootROM 采样。对应 UG585 的 BOOT_MODE 表（MIO5=BOOT_MODE[0]，MIO4=BOOT_MODE[2]，MIO3=BOOT_MODE[1]）：

| 模式 | MIO[5:4] | SW1（1/2） |
|---|---|---|
| JTAG | 0/0 | **ON / ON** |
| QSPI Flash | 1/0 | **OFF / ON** |
| SD 卡 | 1/1 | **OFF / OFF** |
| NAND（无此启动介质） | 0/1 | ON / OFF（不使用） |

- 改拨码必须**断电设置、重新上电**。
- MicroSD 常用 **FAT32**，根目录放 `BOOT.bin`。
- QSPI 芯片：`W25Q256FVEI`，32 MiB，MIO1–6（CS MIO1/A7、D0 MIO2/B8、D1 MIO3/D6、D2 MIO4/B7、D3 MIO5/A6、SCK MIO6/A5）；MIO8/D5 可作 QSPI FBCLK。

### JTAG 接口 J3（底板 10 针）

| 针 | 信号 | 球位 | 针 | 信号 | 球位 |
|---|---|---|---|---|---|
| 1 | FPGA_TCK | F9 | 2 | GND | — |
| 3 | FPGA_TDO | F6 | 4 | VCC3V3 | — |
| 5 | FPGA_TMS | J6 | 6 | VCC3V3 | — |
| 7 | NC | — | 8 | NC | — |
| 9 | FPGA_TDI | G6 | 10 | GND | — |

## 4. LED、KEY 与 EMIO

| 信号 | 球位 | Bank | 有效电平 | 备注 |
|---|---|---|---|---|
| LED1 / LED2 / LED3 / LED4 | J14 / K14 / J18 / H18 | 35 | **低电平点亮**（高=灭） | 330R 电阻接 VCCIO_35；对应核心板 J30-48/46/44/42 |
| KEY1 / KEY2 / KEY3 / KEY4 | M15 / M14 / L17 / L16 | 35 | **按下为低** | 10K 上拉到 VCCIO_35；对应 J30-58/56/54/52 |

- 官方 `course_s1/06_ps_emio` 只是把 EMIO GPIO 经 PL 顶层路由到这些 LED/KEY 球；EMIO 在软件中的 GPIO 编号取决于 PS7 配置和内核 gpiochip，**不是板级固定编号**。

## 5. PS MIO 总表（54 个，顺序对应，在 PS7 配置）

MIO0–15 属 Bank500（3.3 V），MIO16–53 属 Bank501（1.8 V）。**不要给这些专用 MIO 写 PL XDC。**

| MIO | 功能 | 球位 | 备注 |
|---|---|---|---|
| 0 | FAN_PWM | E6 | 核心板 J30-88；驱动风扇 MOSFET Q5（原理图第 2/14 页），不是空闲 |
| 1 | QSPI_CS | A7 | W25Q256FVEI |
| 2–5 | QSPI_D0–D3 | B8 D6 B7 A6 | — |
| 6 | QSPI_SCK | A5 | — |
| 7 | RTC_SQW | D8 | DS1338 方波输出，J30-72 |
| 8 | QSPI_FBCLK | D5 | 可选，J30-86；`08_net_test` 中配置为 qspi_fbclk |
| 9 | 485_DE1 | B5 | RS485 第 1 路方向控制 |
| 10–11 | CAN0 RX/TX | E9 C6 | SN65HVD232 |
| 12–13 | CAN1 TX/RX | D9 E8 | SN65HVD232 |
| 14–15 | 485_RXD1 / 485_TXD1 | C5 C8 | PS UART0，MAX3485 |
| 16–21 | ETH TXCK、TXD0–3、TXCTL | A19 E14 B18 D10 A17 F14 | GEM0 RGMII |
| 22–27 | ETH RXCK、RXD0–3、RXCTL | B17 D11 A16 F15 A15 D13 | GEM0 RGMII |
| 28–31 | USB0 D4、DIR、STP、NXT | C16 C13 C15 E16 | USB3320C |
| 32–39 | USB0 D0–3、CLK、D5–7 | A14 D15 A12 F12 A11 A10 E13 C18 | USB3320C |
| 40–45 | SD0 CLK、CMD、D0–3 | D14 C17 E12 A9 F13 B15 | Micro SD（电平转换到 3.3 V） |
| 46 | USB0 RESETN | D16 | — |
| 47 | SD0 CD | B14 | 卡检测 |
| 48–49 | UART1 TX/RX | B12 C12 | CP2102GM 调试串口，115200 |
| 50–51 | I2C0 SCL/SDA | B13 B9 | 1.8 V；24LC04 / DS1338 / LM75 共用 |
| 52–53 | GEM0 MDC/MDIO | C10 C11 | KSZ9031RNX，PHY 地址见下 |

### 以太网 PHY 地址

- 原理图 straps 为 **0x01**（`PHY_AD0=1`、`PHY_AD1=0`，图上 `PHY Address is 001`）；上板用 MDIO 读 PHY ID 确认，Linux 设备树 PHY 节点 `reg` 与实测一致。

## 6. 扩展口 J20 / J21

均为 2×20 2.54 mm 排针：1/37/38 = GND，2 = +5 V，39/40 = +3.3 V。完整连接器表见 [connectors.csv](connectors.csv)。

| 接口 | Bank | 电平 | 3–36 脚球位（按脚号 3/4、5/6……成对） |
|---|---|---|---|
| J20 | 34 | 3.3 V（底板 R68 0R 固定） | `R14/P14 U12/T12 T15/T14 T11/T10 U15/U14 P19/N18 R17/R16 P15/P16 N17/P18 V16/W16 R18/T17 W19/W18 W20/V20 P20/N20 U17/T16 U20/T20 V15/W15` |
| J21 | 35 | 默认 3.3 V，可调 2.5/1.8 V | `M18/M17 K19/J19 B19/A20 B20/C20 G19/G20 M19/M20 D20/D19 L20/L19 F16/F17 H20/J20 G18/G17 H17/H16 G15/H15 K18/K17 J16/K16 N16/N15 L15/L14` |

- **时钟专用（MRCC/SRCC）引脚**：
  - J20：11/12 = U15/U14（SRCC），13/14 = P19/N18（MRCC），29/30 = P20/N20（SRCC）。
  - J21：25/26 = H17/H16（MRCC），29/30 = K18/K17（MRCC）。
- J20/J21 的 **15/16 脚虽在原理图上标 `clk`，不是时钟专用脚**。
- J20-9/10（T11/T10）、17/18（P15/P16）、19/20（N17/P18）、21/22（V16/W16）、35/36（V15/W15）等排针网名与芯片 P/N 相反；J21 也有类似情况，以 `pins.csv` 的 `amd_pin` 为准。
- **J20-21 的球是 V16**，与 HDMI 例程的 `hdmi_oen` 共用；二者不能同时当普通 IO。
- J21-22 的 BGA 球坐标是 **J20**（与扩展口 J20 同名但无关，别混淆）。

## 7. 其他 PL 外设引脚（RS485-2、HDMI、MIPI、XADC）

| 用途 | 球位 | 说明 |
|---|---|---|
| RS485 第 2 路 TXD/RXD/DE | W13 / V12 / U19 | Bank34，MAX3485，半双工 |
| HDMI CLK P/N | U13 / V13 | Bank34，输出用 `TMDS_33` |
| HDMI D0 P/N | W14 / Y14 | Bank34，`TMDS_33` |
| HDMI D1 P/N | Y18 / Y19 | Bank34，`TMDS_33` |
| HDMI D2 P/N | Y16 / Y17 | Bank34，`TMDS_33` |
| HDMI DDC SCL / SDA | V18 / V17 | 经 GTL2002 电平转换到 +5V 侧 |
| HDMI 使能 `hdmi_oen` | V16 | 与 J20-21 共用；例程里为输出使能 |
| MIPI CLK P/N（高速） | Y7 / Y6 | Bank13，仅 AC7Z020 有 Bank13 |
| MIPI LAN0 P/N（高速） | W11 / Y11 | Bank13 |
| MIPI LAN1 P/N（高速） | U9 / U8 | Bank13 |
| MIPI 低功耗 LP_CLK/LP_LANE0/LP_LANE1 | V8/W8、T9/U10、Y12/Y13 | Bank13 |
| CAM_GPIO / CAM_CLK / SCL / SDA | U7 / V7 / T5 / U5 | Bank13，OV5640 |
| XADC AD1 P/N | E17 / D18 | 对应 VAUX1 差分输入，SMA，量程见 XADC 说明 |
| XADC AD9 P/N | E18 / E19 | 对应 VAUX9 差分输入，SMA |
| XADC 内部 AD12 P/N | F19 / F20 | 板上电压/电流检测 |
| XADC VP / VN | K9 / L10 | 板上 5 V 电压检测（不要按外部 5 V 直连） |

