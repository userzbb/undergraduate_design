<!--
Sync Impact Report
Version change: unratified → 1.0.0
Adopted: board baseline, interface contracts, data integrity, layered verification, reproducible measurements.
Added: project constraints and development workflow.
Removed: none.
Deferred: none.
-->

# AX7Z020 数字采集系统 Constitution

## Core Principles

### I. 板级基线可复现

系统验收必须能在 AX7Z020 非 B 版和 AC7Z020 核心板上用板内数字信号完成。硬件项目必须注明器件、板级资料来源、PS7 配置和工具版本，并保留可重放的构建入口。

### II. 接口有明确契约

PL 数据帧、控制寄存器、Linux 采集接口和电脑收包格式必须规定长度、版本、字节序和结束语义。接口两端和验收用例必须随契约变更。设备树中的基址与 IRQ 必须来源于当次导出的硬件。

### III. 数据完整性优先

DMA 和软件缓冲区必须有明确的所有权转移与停止顺序。缺口、溢出和取消必须可观察。存在缺口的触发记录不得标为完整，故障之后必须能启动独立会话。

### IV. 软硬件分层验收

RTL 仿真必须覆盖背压、复位和帧边界。软件验证必须覆盖块边界、乱序、终止和触发窗口。板级启动、实际 DMA 传输和上板性能必须保留单独的实测证据。

### V. 指标能回溯到原始证据

吞吐、CPU 占用、错误计数和恢复时间必须注明观测边界与测试条件。正式验收必须留存配置、运行标识和原始统计，供论文和答辩复现。

## 项目约束

目标器件为 `xc7z020clg400-2`。使用板载资源、电脑和常规连接介质完成基础功能。网络实验在隔离链路上使用一个控制者和一个接收端。变更项目时保留既有板级配置及设计原件。

## 开发与验证流程

先形成规格、计划、接口和任务，再实施。每个用户故事必须有独立验收。Vivado、Linux 镜像和验证产物必须能追溯到同一硬件导出。发布前对照功能规格和实测记录复核。

## Governance

本宪章约束仓库的设计、实现和验收。变更必须记录动机、影响、验证方法和迁移影响。删除或不兼容变更升主版本，新增或实质扩展原则升次版本，语义等价的文字修订升补丁版本。评审须核对适用条款及相应证据。

**Version:** 1.0.0 | **Ratified:** 2026-12-22 | **Last Amended:** 2026-12-22
