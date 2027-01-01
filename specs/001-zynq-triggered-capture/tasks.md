# Tasks — AX7Z020 数字采集与触发记录

**Input** [spec.md](spec.md) · [plan.md](plan.md) · [research.md](research.md) · [data-model.md](data-model.md) · [contracts/capture.md](contracts/capture.md)

## Phase 1 — Setup

- [x] T001 登记 2026.2 原生 Windows 构建入口、AX7Z020 PS7 DDR 来源、可用的 Linux 构建主机及板卡连接条件，记录在 `artifacts/environment.md`。
- [x] T002 建立根目录 `.gitignore`，排除生成的 Vivado 工程、构建产物和 Python 缓存，保留源、使用证据和 Spec Kit 文件。
- [x] T022 在 Ubuntu 24.04 LTS 虚拟机安装 EDF 主机依赖，初始化 `rel-v2026.2`，验证实际 `TMPDIR` 和磁盘空间、`bitbake -p`、EDF layers 与 `gen-machine-conf`，结果见 [环境记录](../../artifacts/environment.md)。T007 的内核模块验证及 T008/T020 的镜像构建依赖此项。

## Phase 2 — Foundational

- [x] T003 [P] 建立共用 UAPI 和块格式常量 `linux/driver/zcap_uapi.h`，对应 `data-model.md` 的 `采集会话.mode`、`采集会话.frame_limit` 与 `样本块.frame_seq`、`样本块.first_sample`。
- [x] T004 [P] 在 `hardware/rtl/zcap_core.sv` 实现可重放信号、阈值标记、MMIO 和握手，明确时钟和停止逻辑。对应 `data-model.md` 的 `采集会话.sample_rate_hz`、`样本块.first_sample`。FR-001/004。
- [x] T005 在 `hardware/bd/` 以板卡专用 PS7 设置和已审计 DesignSpec 创建并保存块设计，核对 S2MM SG、PS HP、IRQ、UART/SD/GEM，导出匹配的 XSA。依赖 T004。

## Phase 3 — US1 持续采集（P1）

**Independent test** 对 1,048,576 个样本逐样比对，再验证会话能独立重开。

- [x] T006 [P] 用 `hardware/sim/zcap_core_tb.sv` 验证两种确定性源、MMIO 和握手、帧尾、背压、复位与停止语义。FR-001/003。
- [x] T007 实现 `linux/driver/zcap.c` 的 DMA 接收、缓冲所有权、停止和阻塞读，覆盖 `data-model.md` 的 `采集会话.state`、`采集会话.reason`、`采集会话.counters` 与 DMA 缓冲状态。FR-002/003。
- [x] T008 在 `linux/image/` 按 2026.2 XSA/SDT 生成 EDF 设备树与机器配置，加入 DMA 客户端，交付可启动镜像及版本记录。依赖 T005/T007/T010。
- [x] T009 [P] 实现 `host/zcap_host.py` 的编解码、直播预览、索引核对、重复/乱序/缺失统计和终态结算。对应 `data-model.md` 的 `采集会话.session_id`、`样本块.frame_seq` 和 `样本块.first_sample`。FR-002/003。
- [x] T010 实现 `linux/app/zcap.c` 的会话控制、起停、UDP 和终态统计。对应 `data-model.md` 的 `采集会话.session_id`、`采集会话.state`、`采集会话.reason`、`采集会话.counters`。FR-002/003。ARM 交叉编译和主机侧校验通过，实板 UDP 实测待执行。
- [x] T011 运行 `scripts/acceptance.ps1` 的基础采集和停止重开，归档 `artifacts/us1/`。依赖 T006/T008/T009/T010。SC-001。实板 PASS：4096 帧/1,048,576 样本、0 缺失重复；`zcap stop` 后重开会话 ID 不同、重新从 0 开始。

## Phase 4 — US2 前后触发窗口（P2）

**Independent test** 用确定性脉冲验证块首、末及零窗口边界，完整记录逐样一致。

- [x] T012 [P] 在 `linux/app/zcap_window.c` 实现单事件窗口与提前停止、取消和缺口判定。对应 `data-model.md` 的 `触发记录.pre`、`触发记录.post`、`触发记录.trigger_index`。FR-004/005/006。
- [x] T013 在 `linux/app/zcap.c` 集成阈值参数、超时和原子事件提交，更新板端终态原因及文件。依赖 T010/T012。FR-004/005/006。ARM 交叉编译和窗口单元测试通过，实板事件实测待执行。
- [x] T014 在 `host/zcap_host.py` 增加事件文件校验及绘制，运行 `scripts/acceptance.ps1` 的默认窗口和异常边界，保存 `artifacts/us2/`。依赖 T009/T013。SC-002。实板 2047/2048 跨块触发 PASS（各 2049 样本、偏移 1024）；窗口单测覆盖零窗口/历史不足/缺口。

## Phase 5 — US3 性能与恢复（P3）

**Independent test** 测链路和采集两条故障路径，并完成一次至少 60 秒的连续测量。

- [x] T015 在 `scripts/acceptance.ps1` 加入采集过载、接收缺失和重开计时，并核对终态计数归因。FR-007/SC-003。
- [x] T016 检查 `linux/driver/zcap.c` 的溢出终止与下一会话恢复，在板端用 `artifacts/us3/recovery.json` 保存实测。依赖 T007/T011/T015。FR-007/SC-003。修复 abort 时先 `CMD_CLEAR` 再终止 DMA；overrun/network/recovery 实板 PASS（0.981 s）。
- [x] T017 在 `host/zcap_host.py` 和 `scripts/acceptance.ps1` 保存延时、CPU 占用、吞吐、接收结果及 60 秒实测配置，在 `artifacts/us3/` 验证是否达标。FR-008/SC-004。实板 61.0048 s、999,924 samples/s、CPU 21.36%、238,282/238,282 帧，PASS。

## Phase 6 — Integration

- [x] T018 从 Windows 主机重放已经完成的静态、XSim 和软件验收，逐项关联 `artifacts/` 记录和 [quickstart.md](quickstart.md)，分别记录 XSA、Linux 启动和实板结论。覆盖 SC-001/002/003/004。Windows 重放 `acceptance.ps1 -Mode offline` PASS（4 项单测 + C 窗口测试）；XSim `zcap_core_tb` PASS（`build/xsim/zcap_core.summary.json`）；实板 SC-001~SC-004 PASS。

## Dependencies & Execution Order

- 基础任务在命令和接口锁定后开始。T003 和 T004 可分开实现，T006 根据同一契约准备独立的仿真激励。
- T009 的电脑解码与主实现路径可并行。T005、T007、T010 和 Ubuntu 主机预检 T022 均完成后交给 T008。T011 需要板卡与实际镜像。
- US2、US3 可先分别完成纯窗口、解码和验收脚本，再依赖已启动的 US1 链路完成上板测试。T018 汇总全部结果。

## Implementation Strategy

先跑通连续采集，再加入触发记录和可重复测量。Windows 主机承担设计、SDT 导出和原生测试，Ubuntu 虚拟机承担镜像和驱动构建，板卡承担启动和性能验收。

## Requirement Traceability

| Requirement | Tasks |
|---|---|
| FR-001 | T004, T006, T011 |
| FR-002 | T007, T009, T010, T011 |
| FR-003 | T004, T006, T007, T009, T010, T011 |
| FR-004 | T004, T012, T013, T014 |
| FR-005 | T012, T013, T014 |
| FR-006 | T012, T013, T014 |
| FR-007 | T015, T016 |
| FR-008 | T017, T018 |
| SC-001 | T011, T018 |
| SC-002 | T014, T018 |
| SC-003 | T015, T016, T018 |
| SC-004 | T017, T018 |

## Phase 7: Convergence

- [x] T019 由非 B 版 AX7Z020 原厂工程生成专用 board files，关闭 Ross `ASK(board)`。块设计七个阶段及 XSA 导出检查通过，关联 T005、FR-001/002。
- [x] T020 基于 T019 的 XSA 完成 SDT、EDF 机器、DT 标签核对、驱动模块链接和启动镜像验证，关联 T008、FR-002/003。已在 `miku@192.168.159.150` 上完成：`packagegroup-boot-artifacts` 产出 `boot.bin`，`edf-linux-disk-image` 产出 `.wic`/`.wic.xz` 及 `zcap`、`zcap-module` 包，根文件系统内含 `/usr/bin/zcap` 与 `zcap.ko`。实板启动验证仍归 T021。
- [x] T021 用实板跑完连续采集、跨块触发、故障注入和至少 60 秒性能验收，保存 `artifacts/us1/`、`artifacts/us2/`、`artifacts/us3/`，关联 SC-001/002/003/004。四项实板验收均 PASS（2027-01-02）。
