# 与 AMD Ross Skills / Vivado / Vitis 工具链配合

本 skill 只提供 **AX7Z020（非 B 版）+ AC7Z020 板级事实**；具体工具操作交给当前可用的 Ross Skills 和 MCP 服务。Ross 按 `SKILL.md` 的 `description` 选择技能，再由技能调用脚本/MCP；本 skill 的 `description` 与触发词需覆盖 AX7Z020/AC7Z020/黑金相关请求。

## 1. 推荐工作流分层

### 1.1 系统 / Block Design（Vivado IP Integrator）

1. **`vivado-spec-generator`**：自然语言需求 → 与实现无关的 `design_spec.json`，由 `audit_spec.py` 输出 `SPEC: OK`。不要手写 Tcl 代替它。
2. **`vivado-ipi-assembler`**：从 DesignSpec/CED 组装多 IP Block Design、分配地址、验证并导出 XSA。路径选择：已有 plan → 改 plan；新设计先搜 CED（`EXACT`/`CONFIG_ONLY` 直接交付）；满足 Lite 条件走 Lite；否则完整 DesignSpec → 试参 → plan → 分阶段组装。需要 Vivado MCP 与 `amd-doc-search`。
3. **`vivado-ip-configurator`**：只配置/修改单个 IP（PS7、AXI DMA、SmartConnect、Clocking Wizard、AXI GPIO 等）。要求 Vivado 2026.1+，通过 `ipcfg_op` JSON 操作；参数合法值来自 `describe` 的实时返回，不要猜；`finish` 只按 `as_configured` 原生回读汇报。
4. **`vivado-ced-configurator`**：官方 Configurable Example Design 能覆盖需求时，按该技能流程交付。
5. 已有工程：先检查实际 `.xpr`、`.bd`、PS7 配置与 XDC，不要把示例参数当板卡默认值。

**提供给 Ross 的板级输入**（细节见 [board.md](board.md) / [mechanisms.md](mechanisms.md)）：

- 器件 `xc7z020clg400-2`；板卡 ALINX AX7Z020 非 B + AC7Z020。
- PS_CLK 33.333333 MHz；PL 晶振 U18 50 MHz；DDR3 1 GiB、32 位、PS Bank502、533 MHz；外设 MIO 分配见 board.md §5。
- 若设计 PL 写 DDR：优先 HP 端口 + AXI DMA；HP 非缓存一致，缓存规则见 mechanisms.md §2.4。

### 1.2 自定义 PL RTL（SystemVerilog / Verilog）

Ross 的 MCP 可在 Vivado 会话里改工程（加 IP、改约束等），但不会自动编辑 HDL 源文件；`vivado-ipi-assembler` 的 Out of scope 包含 “custom RTL not supplied as an input”。正常流程：

1. 编辑器写/改 RTL（按本 skill 的引脚/电平/时钟约定）。
2. **`vivado-simulate-rtl`** 跑仿真，先证明功能。
3. **`vivado-rtl-lint`** 做 RTL lint。
4. **`vivado-rtl-elaboration-analysis`** 分析综合 elaboration 错误/警告。
5. 综合/实现后按需用 **`vivado-timing-methodology-checks`** 处理时序方法论违例。
6. 封装成 IP 后交给 `vivado-spec-generator` / `vivado-ipi-assembler` 集成到 BD（或 module reference 引用）。

**不适用于 Zynq-7000 的 Ross Skills**：`vivado-timing-closure`（Versal）、`vivado-versal-rtl-coding-guidelines`（Versal only）。

### 1.3 上板调试

- **`hw-ila-debug`**：Vivado/ILA 抓 PL 内部波形（Vivado MCP 或 ChipScope MCP）。
- **`hw-vio-debug`**：读/驱动 VIO 探针。
- **`hw-xsdb-debug`**：经 JTAG/XSDB 下载裸机 ELF、断点、读写寄存器（XSDB MCP）。
- **`hw-sysmon`**：读温度/供电/告警（Vivado Hardware Manager）。
- 复位/完成信号与 SW1 启动模式见 [board.md](board.md) §2–3。

### 1.4 嵌入式 Linux / 启动镜像

Ross 的 EDF/Yocto 技能链：

1. **`esw-yocto-source-setup`**：拉取并初始化 Yocto/EDF 环境。
2. **`esw-xsa-to-sdt`**：从 Vivado XSA 生成 System Device Tree。
3. **`esw-gen-machine-conf`**：由 SDT 生成机器配置（`gen-machine-conf parse-sdt`）。
4. **`esw-yocto-build`**：构建 `boot.bin` / WIC 镜像。
5. **`esw-runqemu`**、**`esw-jtag-boot`**、**`esw-program-flash`**：QEMU 验证、JTAG 启动、烧写 Flash（烧写前确认授权）。

设备树必须匹配本板 MIO/PHY 地址（见 [board.md](board.md) §5、[mechanisms.md](mechanisms.md) §5–6）；官方 2019 SDK 例程不是 EDF 2023.1 流程。

### 1.5 HLS（若做 PL 算法）

- 入口：`hls-matlab-to-cpp`、`hls-architect`、`hls-optimize`；构建用 `hls-run-flow`。
- 辅助检查：`hls-synthesizable`、`hls-dataflow`、`hls-dataflow-infos`、`hls-pipeline`、`hls-pragma-scope`、`hls-perf-pragma`、`hls-array-to-stream`、`hls-burst-inference`、`hls-flattenable`、`hls-stencil-pattern`、`hls-line-buffer`、`hls-pipe-decomp`、`hls-ii-diagnose` 等。
- 本项目的小采集核（计数/比较/AXI-Stream）更适合 SystemVerilog；只有算法密集的计算核才考虑 HLS。

## 2. XDC / PS7 检查

- 引脚、IOSTANDARD、Bank 电压、J28/J29、`hdmi_oen`/J20-21 冲突：见 [board.md](board.md)。
- PS7/MIO/启动/DDR 配置清单：见 [mechanisms.md](mechanisms.md) §2.3。
- 三条硬约束：不要给 PS MIO 写 PL XDC；Bank35 改压后同步改该 Bank 的 `IOSTANDARD`；HDMI 差分对用 `TMDS_33`。

## 3. 与 MCP 服务/版本的关系

- Ross 技能依赖的 MCP 服务需单独安装/配置：Vivado MCP Server、ChipScope MCP Server、PDM MCP Server、XSDB MCP Server、`amd-doc-search`（以及可选的本地知识库）。可用 `ross-setup` 检查/修复。
- `vivado-ip-configurator` 与 `vivado-ipi-assembler` 要求 **Vivado 2026.1+**。
- 没有真实 Vivado 会话时，只能做静态检查/代码生成/文档核对；必须明确说明尚未综合/上板验证。

## 4. 验证层级必须分清

| 层级 | 方式/证据 |
|---|---|
| 静态核对 | 本 skill 的 CSV、手册、原理图；检查端口/球位/电平/冲突 |
| 仿真 | `vivado-simulate-rtl`（XSim 等） |
| 综合/实现 | Vivado 综合、实现、时序报告；`vivado-rtl-elaboration-analysis` / `vivado-timing-methodology-checks` |
| 上板 | 下载 bitstream/Boot.bin、ILA/VIO/XSDB 实测、串口输出、外设通信 |
