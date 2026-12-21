# Quickstart — 验收入口

命令为实现接口。运行环境和相应程序就绪后执行，按 [实现任务](tasks.md) 记录证据。下面的预期结果属于验收目标。

## 0. 硬件工程重建

在 Vivado 2026.2 中从仓库源码重建工程，输出到 `build/vivado/`。需要带 bitstream 的 XSA 时追加 `-tclargs --bitstream`。

```powershell
vivado -mode batch -source hardware/bd/rebuild.tcl
vivado -mode batch -source hardware/bd/rebuild.tcl -tclargs --bitstream
```

## 1. 环境与启动

用 2026.2 对应工具导出 XSA 并构建同版本 EDF 镜像。登记镜像、内核、XSA、工具版本和 PS7 板级配置来源。板端经 Mini USB 串口观察 Linux，执行 `uname -a`、`ip -br addr`，电脑 `ping <board-ip>`。直连示例使用板 `192.168.7.2/24`、电脑 `192.168.7.1/24`。 [板卡资料](../../.agents/skills/ax7z020/references/board.md)

## 2. 连续采集 SC-001

电脑先执行 `python -m host.zcap_host listen --port 5000 --out artifacts/us1/receiver.json`。板端执行 `zcap run --mode ramp --samples 1048576 --dest 192.168.7.1:5000 --out /tmp/zcap-us1`。结束并取回板端 `status.json` 后，执行 `python -m host.zcap_host compare --receiver artifacts/us1/receiver.json --board-status artifacts/us1/status.json`。

期望 4,096 个块和 1,048,576 个值均匹配的样本，无重复或缺失。用 `zcap stop` 停止一次持续采集并重开，核对会话 ID 和起始索引。

## 3. 跨块事件 SC-002

分别以 2,047 和 2,048 为 `--pulse-index`，板端执行 `zcap run --mode pulse --pulse-index <index> --threshold 0 --pre 1024 --post 1024 --timeout-ms 2000 --out /tmp/zcap-event-<index>`。取回目录后，运行 `python -m host.zcap_host event --dir artifacts/event --expect-pulse-index <index> --plot`。

每个完整事件应包含 2,049 个样本，触发位于零基位置 1,024。继续验证零窗口、历史不足、超时、取消和窗口缺口。异常会话只生成终态统计，无有效事件文件。

## 4. 恢复和性能 SC-003/004

- 电脑制造一次接收缺口并恢复，取回板端统计，确认是传输缺失。然后在板端暂停读者制造过载，确认是采集故障。清除注入并重开后，首个完整块应在 5 秒内到达电脑。
- 在稳定链路运行 `zcap run --mode ramp --duration 61 --dest 192.168.7.1:5000 --out /tmp/zcap-bench`，以板端实际采集时间核对至少 60 秒。用 `compare` 复核接收数和平均有效吞吐应达到 0.99 MS/s，收齐所有成功采集的样本。
- 归档链路状态、命令、板端 CPU 快照、计数、恢复时间及仿真/上板结果。测试过程可从证据中复现。
