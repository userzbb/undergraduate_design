# Capture interface v1

## Stream frame and live datagram

All integers in binary records are little-endian. A capture frame has 264 words and 1,056 bytes. The stream is AXI4-Stream with 32-bit data, `TKEEP=0xf` and `TLAST` only on word 263. An offered beat remains unchanged until accepted. A partial fault-aborted frame is discarded.

| Offset | Field | Contract |
|---|---|---|
| 0 | 4 bytes | ASCII `ZCAP` |
| 4 | `u16` | Format version 1 |
| 6 | `u16` | Header length 32 |
| 8 | `u64` | Frame sequence, zero-based |
| 16 | `u64` | First sample index, `256 × frame_seq` |
| 24 | `u16` | Count 256 |
| 26 | `u16` | Sample entry bytes 4 |
| 28 | `u32` | Reserved zero |
| 32 | 256 × 4 bytes | Each sample is `s16 value`, `u16 flags` |

Flag bit 0 indicates `previous_value < threshold && current_value >= threshold`. The first sample has no previous value. Other bits are zero. Ramp values equal the low 16 bits of the sample index interpreted as a signed value. Pulse mode yields `−1024` except at `pulse_index`, where it yields `+1024`.

One UDP datagram on the selected IPv4 port (default 5000) consists of 16 bytes of envelope and one unchanged frame. The envelope is ASCII `ZUDP`, `u16 version=1`, `u16 envelope_bytes=16`, `u64 session_id` in that order. Datagrams with illegal dimensions, invalid headers/flags, or a session ID of zero are rejected. The receiver accounts independently for unique, repeated, out-of-order and missing frames.

## AXI4-Lite MMIO

All offsets are device-relative 32-bit accesses. Configuration words are written while quiescent and latched atomically by `START`. Read 64-bit counters while quiescent or use high-low-high retry. Base address and IRQ come from XSA/DT.

| Offset | Access | Purpose |
|---|---|---|
| `0x00` | RO | ABI version 1 |
| `0x04` | WO | One-hot `START` bit 0, `STOP` bit 1, `CLEAR` bit 2 |
| `0x08` | RO | `ACTIVE` bit 0, `OVERFLOW` bit 1, `QUIESCENT` bit 2 |
| `0x0c` | RW | Mode, 0 ramp and 1 pulse |
| `0x10` | RW | Signed 16-bit threshold, upper bits zero |
| `0x14` / `0x18` | RW | Pulse index, low/high |
| `0x1c` / `0x20` | RW | Frame limit, low/high; zero means unbounded |
| `0x24` / `0x28` | RO | Samples generated, low/high |
| `0x2c` / `0x30` | RO | Frames whose TLAST was accepted, low/high |

`START` requires quiescence and cleared errors. `STOP` does not start another frame, finishes a started frame and allows complete frames to drain. `QUIESCENT` reports no capture in progress or pending beat. The finite frame limit invokes the same draining behavior. On overflow latch `OVERFLOW`, stop producing samples and discard the incomplete input frame. Invalid operations cause no state change; reserved fields are zero on read.

On abort, disable new DMA submissions, request `STOP` and wait for the source to become inactive. Snapshot the source counters before issuing `CLEAR` to drop queued data and reset the hardware counters. Then terminate and synchronize DMA. Terminal `STATUS` reads return the saved counters until the next start. These are the last observed values, not an atomic snapshot of the stream. A pending transfer can still drain between the reads and `CLEAR`. On a stop timeout the source may still be active and reject `CLEAR`.

## Linux device and application

- `/dev/zcap0` permits a single open owner. The fixed-width UAPI defines `GET_ABI`, `START`, `STATUS`, `STOP` and `ABORT`. A configuration carries mode, threshold, pulse index and frame limit. The capture node uses `dmas` with `dma-names = "rx"` and the hardware-defined register resource.
- After successful DMA completion, the driver queues only aligned complete frames. `read` returns integral frames, with short reads allowed. A nonzero buffer smaller than a frame returns `EINVAL`. Nonblocking empty active queues return `EAGAIN`. After a graceful stop and drain the device returns EOF; `poll` exposes data and terminal state. A terminal acquisition fault is observable in status and as a read error. A restart clears old queues and counters.
- The board app exposes `zcap run`, `zcap status`, `zcap stop` and `zcap cancel`. Query and control use the application's local Unix socket during a run. A finite `--samples` count is a positive multiple of 256. `--duration` uses a rounded-up whole-frame budget. Trigger mode takes `--threshold`, `--pre`, `--post` and `--timeout-ms`; each window side is `0…4096`, timeout is `1…60000` ms.

## Session evidence

A valid `status.json` uses schema string `zcap-status-v1`, includes `session_id`, mode, state, reason, counter fields from the [data model](../data-model.md), nominal rate, CPU tick snapshots and monotonic start/end timestamps in nanoseconds. Publish status atomically at run termination. Encode unsigned 64-bit values as decimal strings. Once the first send fails, the session ends its live submission path, leaving `tx_submitted_frames` equal to the sequence-exclusive upper bound of successfully submitted frames. A `sendto` success is submission to the network stack and may still be missing at the receiver.

`capture.bin` contains raw four-byte sample entries. The `event` object in the status records `first_sample`, `trigger_index`, `pre`, `post`, and `threshold`. Write into temporary files and rename after successful write. The completed status is the commit marker. A reader rejects an event with missing or inconsistent evidence, an incorrect byte count, or missing trigger flag at the declared position. No complete `event` is written if the acquisition stops early or has a gap in the window.
