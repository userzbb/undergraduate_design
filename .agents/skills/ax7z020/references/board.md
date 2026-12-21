## 接线与启动

适用于 AX7Z020 非 B 版、AC7Z020 核心板和 `xc7z020clg400-2`。按 [连接器表](connectors.csv) 的 `connector` 与 `pin` 定位，再用 `ball` 关联 [芯片球位表](pins.csv) 的 Bank、MIO、差分极性和封装功能。`J21-22` 接名为 `J20` 的芯片球位。

- 整板 DC 5 V，I/O 禁止接 5 V。Bank 13、34 默认 3.3 V。Bank 35 默认 3.3 V，底板 J28/J29 都断开。J28、J29 对应的 2.5 V 与 1.8 V 档位存在相反标注。改档前断电核对实板，改后测 VCCIO35 并核对整个 Bank，勿同时短接。核心板同名 J29 是板间连接器。
- SW1 按 1/2 顺序，JTAG 为 ON/ON，QSPI 为 OFF/ON，SD 为 OFF/OFF。断电设置，重新上电。MicroSD 常用 FAT32 根目录 `BOOT.bin`。调试串口走 Mini USB CP2102GM、UART1、115200 波特。J3 下载口 1/3/5/9 为 TCK/TDO/TMS/TDI，对应 F9/F6/J6/G6，2/10 接地，4/6 接 3.3 V，7/8 悬空。
- PS_CLK E7 为 33.333333 MHz。PS Bank 502 接 1 GiB DDR3，2×16 位 MT41K256M16TW-107，约 533 MHz。PS7 时序看实际工程。W4 对应 DQS3_N，避免误标为 DQS4_N。QSPI W25Q256FVEI 为 32 MiB。PS_POR_B 在 C7，DONE 在 R11。

### PL 与 XADC

| 用途 | 球位（差分按 P/N） | 注意 |
|---|---|---|
| PL_GCLK1 | U18 | Bank 34，50 MHz，20 ns。PS FCLK 另查 BD |
| LED1–4 | J14 K14 J18 H18 | Bank 35，低亮 |
| KEY1–4 | M15 M14 L17 L16 | Bank 35，按下低。同步后消抖，KEY1 可在设计中用作复位 |
| RS485 第二路 TX/RX/DE | W13 V12 U19 | Bank 34，半双工 |
| HDMI CLK、D0、D1、D2 | U13/V13 W14/Y14 Y18/Y19 Y16/Y17 | Bank 34，输出用 TMDS_33。DDC SCL/SDA 在 V18/V17。若设计另将 `hdmi_oen` 约束到 V16，会占用 J20-21 |
| MIPI CLK、LAN0、LAN1 | Y7/Y6 W11/Y11 U9/U8 | Bank 13。低功耗对 V8/W8 T9/U10 Y12/Y13，CAM_GPIO/CLK/SCL/SDA 为 U7 V7 T5 U5 |
| SMA AD1、AD2 | E17/D18 E18/E19 | VAUX1、VAUX9，先核实模拟前端量程 |
| 板上电压、电流 | F19/F20 K9/L10 | VAUX12、VP/VN，不能按外部 5 V 直连 |

J20 为 Bank 34，J21 为 Bank 35。均为 2×20，1/37/38 接地，2 为 +5 V，39/40 为 +3.3 V。以下每行从 3 到 36 脚依次排列，每组两脚，按丝印定位。

- J20 `R14/P14 U12/T12 T15/T14 T11/T10 U15/U14 P19/N18 R17/R16 P15/P16 N17/P18 V16/W16 R18/T17 W19/W18 W20/V20 P20/N20 U17/T16 U20/T20 V15/W15`
- J21 `M18/M17 K19/J19 B19/A20 B20/C20 G19/G20 M19/M20 D20/D19 L20/L19 F16/F17 H20/J20 G18/G17 H17/H16 G15/H15 K18/K17 J16/K16 N16/N15 L15/L14`

两组扩展口的 15/16 脚没有专用时钟能力。查 J20 的 11/12、13/14、29/30 或 J21 的 25/26、29/30。排针网名与芯片极性有差异，如 J20-9 是 IO1_4N，T11 却是 L1P。差分设计按封装和板上实际接线核实。

### PS MIO（顺序对应，PS7 内配置）

MIO0–15 为 Bank 500 / 3.3 V，16–53 为 Bank 501 / 1.8 V。不要给这些专用 MIO 写 PL XDC。EMIO 路由至 PL 顶层后需要 XDC。

| MIO | 信号 | 球位 |
|---|---|---|
| 0 | J30-88，底板用途未列 | E6 |
| 1–6 | QSPI CS、D0–3、SCK | A7 B8 D6 B7 A6 A5 |
| 7–9 | RTC SQW、QSPI FBCLK（按 PS7 使能情况）、RS485-1 DE | D8 D5 B5 |
| 10–13 | CAN0 RX/TX、CAN1 TX/RX | E9 C6 D9 E8 |
| 14–15 | RS485-1 UART0 RX/TX | C5 C8 |
| 16–21 | GEM0 TXCK、TXD0–3、TXCTL | A19 E14 B18 D10 A17 F14 |
| 22–27 | GEM0 RXCK、RXD0–3、RXCTL | B17 D11 A16 F15 A15 D13 |
| 28–31 | USB0 D4、DIR、STP、NXT | C16 C13 C15 E16 |
| 32–39 | USB0 D0–3、CLK、D5–7 | A14 D15 A12 F12 A11 A10 E13 C18 |
| 40–45 | SD0 CLK、CMD、D0–3 | D14 C17 E12 A9 F13 B15 |
| 46–47 | USB RESETN、SD CD | D16 B14 |
| 48–49 | UART1 TX/RX | B12 C12 |
| 50–51 | I2C0 SCL/SDA，24LC04、DS1338 (0x68)、LM75 (0x48) 共用，地址为 7 位 | B13 B9 |
| 52–53 | GEM0 MDC、MDIO | C10 C11 |
