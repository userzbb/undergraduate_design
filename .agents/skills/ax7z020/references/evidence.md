# 证据与来源

记录本 skill 的权威来源、CSV 校验和与需上板确认项。未实测项目一律标注为静态核对。

## 1. 权威来源

### 1.1 非 B 版（最高权威）

| 资料 | 用途 | 说明 |
|---|---|---|
| `references/pins.csv` | 400 个芯片球位：球位、amd_pin、bank、mio、group、signal、core_pin、base_pin、note | 用户整理并核对，原样保留 |
| `references/connectors.csv` | 330 个连接器管脚（J3/J20/J21/J29/J30） | 用户整理并核对，原样保留 |
| [AX7Z020 非 B 版底板原理图（Rev 1.0，2019-06-12）](https://github.com/alinxalinx/AX7Z020B_2023.1/blob/master/Hardware/01_SCH/ax7z010_ax7z020_SCH.pdf) | LED/KEY、扩展口、电源、SW1、PHY straps（第 8 页）、XADC 等 | 在线 PDF；CSV 据此整理 |
| [AC7Z010/AC7Z020 核心板原理图（Rev 1.0，2022-11-30）](https://github.com/alinxalinx/AX7Z020B_2023.1/blob/master/Hardware/01_SCH/ac7z010_ac7z020_SCH.pdf) | DDR3、QSPI、PS MIO、Bank13/34/35、Bank0、电源 | 在线 PDF |
| [AX7Z020 非 B 版用户手册 REV1.0（2019 款，50 页）](https://www.alinx.com/public/upload/file/AX7Z020_UG.pdf) | 各外设引脚表、电源、接口说明 | 在线 PDF；与原理图/CSV 不一致时以原理图/CSV 为准 |
| [AX7Z010/AX7Z020 非 B 底板 PCB（Allegro）](https://github.com/alinxalinx/AX7Z020B_2023.1/blob/master/Hardware/02_PCB/AX7Z010_AX7Z020_PCB_Allegro.brd)、[AX7Z020B 底板 PCB（Allegro）](https://github.com/alinxalinx/AX7Z020B_2023.1/blob/master/Hardware/02_PCB/AX7Z010B_AX7Z020B_Allegro.brd) | 底板 PCB 布局/网络名 | 官方**不提供可编辑原理图源文件**（仅 PDF）；底板 PCB 为 Allegro `.brd`；核心板 PCB 源文件不提供 |
| [AX7020 OrCAD 原理图库](https://github.com/alinxalinx/AX7020_2023.1/blob/master/Hardware/01_SCH/AX7020_sch_lib_orcad_16_5.OLB)、[AX7020 Allegro 库](https://github.com/alinxalinx/AX7020_2023.1/blob/master/Hardware/02_PCB/AX7020_Allegro_lib.zip) | AX7020 原理图符号库/PCB 库（非原理图工程） | 仅符号库，无完整原理图源文件 |

CSV 校验和（当前值）：

```text
cb7a1b901003c3c68b196ba01c58e222de8bf386045a152b5260da531a86a255  references/pins.csv
c8843f4a632fa24d57ce43d7ba0a493d8b6aa449c3c731ea9fae7a40dd46986c  references/connectors.csv
```

交叉检查：`pins.csv` 的 `core_pin`/`base_pin` 与 `connectors.csv` 同一连接器/脚号的 `ball`、`bank`、`signal` **0 处不一致**；`pins.csv` 覆盖 400 个球位。

### 1.2 官方仓库

- <https://github.com/alinxalinx/AX7Z020B_2023.1>（默认分支 `master`）：AX7Z020B（B 版）仓库；README_CN 同时写“AX7Z020、AX7Z020B”，内含非 B 与 B 两份原理图，按文件名区分。仅参考 2023.1 例程/工程组织，不用于覆盖非 B 版 CSV。
- <https://github.com/alinxalinx/AX7020_2023.1>（默认分支 `master`）：AX7020（另一款底板），仅在明确使用 AX7020 时参考。

板型差异与使用规则见 [boards.md](boards.md)。

### 1.3 官方在线资料

- AC7Z020 User Manual（V1.0，2026.12.16）：<https://docs.alinx.com/wiki/AMD-SOM/Zynq-7000/AC7Z020/AC7Z020-User-Manual.html>
- AX7Z020B User Manual（V1.0，2026.12.16）：<https://docs.alinx.com/wiki/AMD-Dev-Board/Zynq-7000/AX7Z020B/AX7Z020B-User-Manual.html>
- AX7020 User Manual（V1.0，2026.12.16）：<https://docs.alinx.com/wiki/AMD-Dev-Board/Zynq-7000/AX7020/AX7020-User-Manual.html>
- AX7Z020/AX7Z020B 2023.1 ReadTheDocs：<https://ax7z020b-20231-v101.readthedocs.io/zh-cn/latest/>
- B 版底板原理图（在线）：<https://github.com/alinxalinx/AX7Z020B_2023.1/blob/master/Hardware/01_SCH/ax7z010B_ax7z020B_SCH.pdf>
- AX7020 底板原理图与管脚表（在线）：<https://github.com/alinxalinx/AX7020_2023.1/blob/master/Hardware/01_SCH/AX7020%E5%BC%80%E5%8F%91%E6%9D%BF%E5%8E%9F%E7%90%86%E5%9B%BEV2.0.pdf>、<https://github.com/alinxalinx/AX7020_2023.1/blob/master/Hardware/01_SCH/AX7010_AX7020%E7%AE%A1%E8%84%9A.xlsx>
- AX7020 2023.1 ReadTheDocs：<https://ax7020-20231-v101.readthedocs.io/>
- 官方 PDF：<https://www.alinx.com/public/upload/file/AX7Z020_UG.pdf>、<https://www.alinx.com/public/upload/file/AX7Z020B_UG.pdf>、<https://www.alinx.com/public/upload/file/AX7020_UG.pdf>
- AMD UG585 Zynq-7000 TRM（Boot Mode Pin Settings、ACP）：<https://docs.amd.com/r/en-US/ug585-zynq-7000-SoC-TRM>

## 2. 需上板确认 / 未验证项

- **PHY 地址**：按原理图为 0x01；建议上板用 MDIO 读 PHY ID 确认，Linux 设备树 PHY 节点 `reg` 与实测一致。
- **PS7 DDR 时序参数**：ALINX 06 例程用 `MT41J256M16 RE-125`，实物是 `MT41K256M16TW-107`；Vivado 里选对或验证所选 DDR 预设，以实跑校准为准。
- **Linux 下的 GPIO 编号、ttyPS 编号、设备树 compatible**：取决于工程 PS7 配置与内核版本，不能固定假设。
- **电源电流/纹波**：静态核对，未实测；改动 VCCIO35 前断电并测量。
- **B 版与 AX7020 的详细引脚**：本 skill 只记录与默认板的差异，具体设计查对应官方原理图。
