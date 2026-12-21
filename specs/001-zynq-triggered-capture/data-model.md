# Data Model — 会话、样本和所有权

## 采集会话

| 字段 | 规则 |
|---|---|
| `session_id` | 非零 64 位会话标识，由板端产生，同一次 UDP 和文件记录共享 |
| `mode` | `ramp` 或 `pulse` |
| `frame_limit` | 正数为有限整帧数，零表示持续运行 |
| `sample_rate_hz` | 标称 1,000,000；采样索引换算相对时间时使用 |
| `state` | `idle`、`running`、`stopping`、`terminal` |
| `reason` | 终态字段，`complete`、`timeout`、`cancelled`、`capture_error` 或 `tx_error` |
| `counters` | `source_samples`、`source_frames`、`dma_frames`、`tx_submitted_frames`、`capture_errors`、`tx_errors` |

设备仅允许一个拥有者。预提交 DMA 缓冲后才允许源启动。终止流程先停源、禁止新提交，再同步 DMA 回调并清理未交付帧。终态归档后允许新会话。

## 样本块

`frame_seq` 从零开始，格式见 [接口契约](contracts/capture.md)。每块保留 `first_sample = 256 × frame_seq`，每次采样位置在本会话内唯一。样本值为有符号 16 位，触发标记占一个标志位。电脑仅接收同会话通过格式校验的帧。

| DMA 缓冲状态 | 所有者与交接 |
|---|---|
| `free` | 驱动，允许提交或停机后释放 |
| `in_flight` | DMA；完成发布为 `ready`，同步取消后才可回收 |
| `ready` | 驱动队列，等待读者或终态清理 |
| `reading` | 读者，整帧复制安全结束后归还；复制失败保留失败的未交付帧 |

## 触发记录

`pre`、`post` 均为 `0…4096`。窗口状态为 `waiting → collecting → complete` 或失败终态。在历史就绪后接受第一个上升沿，记录 `trigger_index`。已完成区间为 `[trigger_index−pre, trigger_index+post]`。时间基准为会话起点。`capture_error` 附具体原因，例如 `gap`、`overflow` 或 `dma`。缺口、超时、取消的会话不能提交有效事件文件。

## 测量结果

板端保存起止单调时间、源和 DMA 计数、发送成功前缀及 `/proc/stat` 起止快照。发送首次失败时退出发送路径，成功提交范围为 `[0, tx_submitted_frames)`。电脑独立记录重复、乱序、格式错误和缺失范围。只有在收到结束统计后，才对末尾缺失作最终判定。
