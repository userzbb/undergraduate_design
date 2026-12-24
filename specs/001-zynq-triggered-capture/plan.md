# Implementation Plan — AX7Z020 数字采集与触发记录

**Branch** `main`  
**Feature** `001-zynq-triggered-capture`  
**Input** [功能规格](spec.md)

## Summary

PL 在 100 MHz 时钟域产生数字测试样本、标记阈值上升沿并对齐分块。AXI DMA S2MM 将数据写入 DDR。Linux DMAengine 客户端提供字符设备，板端 C 程序处理会话、触发窗口和 UDP 直播。电脑校验直播数据，从板端获取事件文件和终态统计，并展示波形。

## Technical Context

| 项目 | 计划 |
|---|---|
| 硬件 | AX7Z020 非 B 版、AC7Z020、`xc7z020clg400-2`，板载 DDR3、GEM0、UART1、MicroSD |
| 工具 | Windows x64 运行 Vivado、XSim 和 SDTGen 2026.2，工程命令用 PowerShell 7，电脑软件用 Python 3.11+。Ubuntu 24.04 LTS 虚拟机原生运行 AMD EDF 2026.2 和 BitBake。 |
| 语言 | SystemVerilog、可重放 Vivado 工程脚本、Linux 内核 C、板端 C11、电脑 Python 3.11+ |
| 采集 | PS FCLK 100 MHz，按 100 分频采样使能，标称 1 MS/s。每 256 个样本组成一个固定块。 |
| 性能目标 | 连续至少 60 秒，平均有效吞吐 ≥0.99 MS/s，收齐所有成功采集的样本；故障清除后恢复 ≤5 秒。 |
| 路径 | 32 位 AXI4-Stream → S2MM Scatter-Gather → PS HP → DDR → 字符设备，用以太网 UDP 直播、SSH/SCP 获取终态文件。 |
| 资源 | PL 有界组帧缓存、DDR DMA 缓冲池、应用触发窗口；实测证据在 `artifacts/` 中按会话保存。 |

## Constitution Check

- 板内输入与 `xc7z020clg400-2` 满足板级复现原则，T001/T005 保留安装版本、工程设置和板级来源。
- [采集接口](contracts/capture.md) 明确流、控制、会话和文件边界；T005/T008 从当前导出核对设备树资源。
- [数据模型](data-model.md) 定义采集缓冲区所有权、终止和重开顺序，T007/T016 验证故障。
- RTL 仿真、主机测试、板端 DMA 和性能测量分别保留结果，只有相应层的测试能提供该层验收证据。
- [验证指南](quickstart.md) 说明 Ubuntu 构建预检、数据比对和实验环境的归档要求。T022 完成后再执行 Linux 模块和镜像构建。

## Design

1. **控制与数据。** Linux APU 通过 PS GP 访问采集核和 DMA 寄存器。DMA 从采集核接收 AXI4-Stream，状态、描述符和数据经 PS HP 访问 DDR，S2MM IRQ 递交给 PS GIC。流负载为 4.125 MB/s，DDR 写入设计预算为至少 5 MB/s，描述符另计。PS FCLK 和同步复位直接约束 PL 域，捕获核没有外部 I/O。
2. **板级启动。** GEM0 走 MIO16–27，MDC/MDIO 走 MIO52/53，PHY 为 KSZ9031RNX，地址 1（原理图 straps 为 `001`；手册所写 `011` 为笔误，上板用 MDIO 复核）。板载 Mini USB 串口为 UART1，MIO48/49、B12/C12、Bank 501、115200 8N1。核对 AX7Z020 专用 PS7 DDR 设置；MicroSD 启动档为 SW1 1/2 OFF/OFF，断电拨档。 [板级资料](../../.agents/skills/ax7z020/references/board.md)
3. **驱动。** 通过设备树按名请求 DMAengine `rx` 通道。DMA 映射使用通道对应的设备，HP 视为非硬件一致性路径。驱动以有界队列交接完成的整帧，使用一个在途描述符让任意整帧结束可以得到完成中断，PL 按帧缓冲中断响应期间的数据。同步终止完成后才释放缓冲区。
4. **用户态。** PL 保留采样时域的事件标记，板端程序以样本索引控制单事件前后窗口。UDP 直播帧包含会话标识，电脑获取持久终态统计后才结算缺失。完整记录采用原子提交，经文件传输获取。
5. **验证。** 验证路径按板内序列、数据运输、触发运行、恢复和持续性能递进。断收实验用电脑临时丢弃或停止读取数据，驱动过载实验暂停板端读者。每个观测边界独立计数。

## Ross implementation path

| 阶段 | 技能与产物 |
|---|---|
| 硬件契约 | `vivado-spec-generator` → [design_spec.json](hardware/design_spec.json) 与审计 |
| Vivado | `vivado-ipi-assembler` 走新设计完整流程，`vivado-ip-configurator` 参与 IP 合法值和读回，`vivado-revision-control` 保留能重放的设计输入和 XSA 来源 |
| RTL 验证 | `vivado-simulate-rtl` → XSim 自检输出 |
| Linux | `esw-yocto-source-setup` 在 Ubuntu 上完成主机预检，`esw-xsa-to-sdt` 在 Windows 上生成 SDT。将 SDT 传到 Ubuntu，用 `esw-gen-machine-conf` 生成机器配置，再用 `esw-yocto-build` 构建。 |
| 上板 | 记录 SD 启动串口证据和板端验收；有兼容 JTAG 条件时用 `esw-jtag-boot` 做一次性诊断 |

## Project Structure

### Documentation (this feature)

[选型依据](research.md) · [数据模型](data-model.md) · [接口契约](contracts/capture.md) · [验证指南](quickstart.md) · [实现任务](tasks.md)

### Source Code (repository root)

```text
hardware/rtl/    采集控制、信号源、触发和 AXI 打包
hardware/sim/    RTL 自检
hardware/bd/     块设计重放输入
linux/driver/    DMAengine 客户端、平台驱动和 UAPI
linux/app/       板端采集和触发窗口
linux/image/     EDF 构建及设备树集成
host/            UDP 接收、记录校验和绘图
scripts/         验收入口
artifacts/       每次实验的配置、日志和计数
```

**Structure Decision** 按部署和验证边界划分目录，核心二进制契约固定，软件和 RTL 可以各自进行独立验证。
