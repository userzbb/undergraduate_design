"""Receive and verify AX7Z020 acquisition data on Windows or Linux."""

import argparse
import json
import socket
import struct
import sys
import time
from pathlib import Path

FRAME_HEADER = struct.Struct("<4sHHQQHHI")
ENVELOPE = struct.Struct("<4sHHQ")
ENTRY = struct.Struct("<hH")
SAMPLES = 256
FRAME_BYTES = FRAME_HEADER.size + SAMPLES * ENTRY.size
UDP_BYTES = FRAME_BYTES + ENVELOPE.size
STATUS_SCHEMA = "zcap-status-v1"


def decode_datagram(packet):
    if len(packet) != UDP_BYTES:
        raise ValueError("invalid datagram size")
    magic, version, size, session = ENVELOPE.unpack_from(packet)
    if (magic, version, size) != (b"ZUDP", 1, ENVELOPE.size) or session == 0:
        raise ValueError("invalid UDP envelope")
    magic, version, size, sequence, first, count, width, reserved = FRAME_HEADER.unpack_from(
        packet, ENVELOPE.size
    )
    if (magic, version, size, count, width, reserved) != (b"ZCAP", 1, FRAME_HEADER.size, SAMPLES, ENTRY.size, 0):
        raise ValueError("invalid frame header")
    if first != SAMPLES * sequence:
        raise ValueError("frame index does not match sequence")
    samples = tuple(ENTRY.iter_unpack(memoryview(packet)[ENVELOPE.size + FRAME_HEADER.size:]))
    if any(flags & ~1 for _, flags in samples):
        raise ValueError("reserved sample flags are set")
    return session, sequence, first, samples


def ramp_value(index):
    value = index & 0xFFFF
    return value - 0x10000 if value >= 0x8000 else value


class Receiver:
    def __init__(self, session=None):
        self.session = session
        self.seen = set()
        self.highest = -1
        self.repeated = 0
        self.reordered = 0
        self.invalid = 0
        self.foreign = 0
        self.ramp_errors = 0
        self.preview = None

    def accept(self, packet):
        try:
            session, sequence, first, samples = decode_datagram(packet)
        except ValueError:
            self.invalid += 1
            return
        if self.session is None:
            self.session = session
        if session != self.session:
            self.foreign += 1
            return
        if sequence in self.seen:
            self.repeated += 1
            return
        self.seen.add(sequence)
        self.reordered += sequence < self.highest
        self.highest = max(self.highest, sequence)
        self.ramp_errors += sum(value != ramp_value(first + i) for i, (value, _) in enumerate(samples))
        if self.preview is None:
            self.preview = [value for value, _ in samples]

    def summary(self):
        ranges = []
        for sequence in sorted(self.seen):
            if ranges and ranges[-1][1] == sequence:
                ranges[-1][1] += 1
            else:
                ranges.append([sequence, sequence + 1])
        return {
            "schema": "zcap-receiver-v1",
            "session_id": None if self.session is None else str(self.session),
            "received_ranges": ranges,
            "unique_frames": len(self.seen),
            "repeated_frames": self.repeated,
            "reordered_frames": self.reordered,
            "invalid_frames": self.invalid,
            "foreign_frames": self.foreign,
            "ramp_sample_errors": self.ramp_errors,
            "preview": self.preview,
        }


def load_json(path):
    with path.open(encoding="utf-8") as handle:
        return json.load(handle)


def save_json(path, data):
    path.parent.mkdir(parents=True, exist_ok=True)
    temp = path.with_name(path.name + ".tmp")
    temp.write_text(json.dumps(data, indent=2) + "\n", encoding="utf-8")
    temp.replace(path)


def listen(args):
    receiver = Receiver(args.session)
    last_received = time.monotonic()
    with socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as listener:
        listener.setsockopt(socket.SOL_SOCKET, socket.SO_RCVBUF, 4 * 1024 * 1024)
        listener.bind((args.bind, args.port))
        listener.settimeout(0.25)
        address, port = listener.getsockname()
        print(f"listening on {address}:{port}", file=sys.stderr, flush=True)
        try:
            while time.monotonic() - last_received < args.idle_seconds:
                try:
                    packet, _ = listener.recvfrom(65535)
                except socket.timeout:
                    continue
                receiver.accept(packet)
                last_received = time.monotonic()
        except KeyboardInterrupt:
            pass
    report = receiver.summary()
    save_json(args.out, report)
    print(json.dumps({key: value for key, value in report.items() if key not in ("preview", "received_ranges")}))
    if args.plot and receiver.preview is not None:
        plot(receiver.preview, title="Acquisition preview")
    return 0 if receiver.seen else 1


def board_status(path):
    status = load_json(path)
    if status.get("schema") != STATUS_SCHEMA or status.get("state") != "terminal":
        raise ValueError("board status is not a final capture summary")
    return status


def compare(receiver, status):
    if receiver.get("schema") != "zcap-receiver-v1":
        raise ValueError("invalid receiver report")
    if str(status["session_id"]) != receiver["session_id"]:
        raise ValueError("receiver and board sessions differ")
    sent = int(status["tx_submitted_frames"])
    expected_start = 0
    seen = 0
    missing = []
    for start, end in receiver["received_ranges"]:
        if not expected_start <= start < end <= sent:
            raise ValueError("receiver range cannot belong to the submitted sequence")
        if start > expected_start:
            missing.append([expected_start, start])
        seen += end - start
        expected_start = end
    if expected_start < sent:
        missing.append([expected_start, sent])
    if seen != receiver["unique_frames"]:
        raise ValueError("receiver count does not match its sequence ranges")
    source = int(status["source_frames"])
    dma = int(status["dma_frames"])
    elapsed = (int(status["end_ns"]) - int(status["start_ns"])) / 1_000_000_000
    if not 0 <= sent <= dma <= source or elapsed <= 0:
        raise ValueError("inconsistent board counts or timestamps")
    cpu_usage = None
    if status.get("cpu_start") and status.get("cpu_end"):
        before, after = status["cpu_start"], status["cpu_end"]
        total = int(after["total"]) - int(before["total"])
        idle = int(after["idle"]) - int(before["idle"])
        if 0 <= idle <= total and total:
            cpu_usage = (total - idle) * 100 / total
    return {
        "capture_errors": int(status["capture_errors"]),
        "tx_errors": int(status["tx_errors"]),
        "source_frames": source,
        "dma_frames": dma,
        "submitted_frames": sent,
        "received_frames": seen,
        "missing_frames": sent - seen,
        "missing_ranges": missing,
        "repeated_frames": receiver["repeated_frames"],
        "invalid_frames": receiver["invalid_frames"],
        "ramp_sample_errors": receiver["ramp_sample_errors"] if status["mode"] == "ramp" else None,
        "duration_seconds": elapsed,
        "samples_per_second": seen * SAMPLES / elapsed,
        "board_cpu_busy_pct": cpu_usage,
        "reason": status["reason"],
    }


def command_compare(args):
    result = compare(load_json(args.receiver), board_status(args.board_status))
    if args.out:
        save_json(args.out, result)
    print(json.dumps(result, indent=2))
    errors = ("capture_errors", "tx_errors", "missing_frames", "repeated_frames", "invalid_frames", "ramp_sample_errors")
    return int(result["reason"] != "complete" or any(result[name] for name in errors))


def verify_event(directory, pulse_index=None):
    status = board_status(directory / "status.json")
    event = status.get("event")
    if not event or status["reason"] != "complete":
        raise ValueError("session has no complete event")
    first, trigger, pre, post = (int(event[key]) for key in ("first_sample", "trigger_index", "pre", "post"))
    if not (0 <= pre <= 4096 and 0 <= post <= 4096 and 0 <= first == trigger - pre):
        raise ValueError("invalid event window")
    payload = (directory / "capture.bin").read_bytes()
    if len(payload) != (pre + post + 1) * ENTRY.size:
        raise ValueError("event payload length does not match its window")
    samples = tuple(ENTRY.iter_unpack(payload))
    if any(flags & ~1 for _, flags in samples) or not samples[pre][1]:
        raise ValueError("invalid flags or missing event trigger")
    if pulse_index is not None:
        if trigger != pulse_index or any(
            value != (1024 if first + i == pulse_index else -1024) for i, (value, _) in enumerate(samples)
        ):
            raise ValueError("event waveform does not match the reference pulse")
    return trigger, pre, [value for value, _ in samples]


def plot(values, title, trigger_pos=None):
    import matplotlib.pyplot as plt

    plt.plot(values)
    if trigger_pos is not None:
        plt.axvline(trigger_pos, color="red", linestyle="--", label="Trigger")
        plt.legend()
    plt.title(title)
    plt.xlabel("Sample index within record")
    plt.ylabel("Digital sample value")
    plt.show()


def command_event(args):
    trigger, pre, samples = verify_event(args.dir, args.expect_pulse_index)
    print(json.dumps({"trigger_index": trigger, "trigger_offset": pre, "samples": len(samples)}))
    if args.plot:
        plot(samples, "Triggered capture", pre)
    return 0


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__)
    commands = parser.add_subparsers(required=True)
    live = commands.add_parser("listen", help="receive and summarize live UDP frames")
    live.add_argument("--bind", default="0.0.0.0")
    live.add_argument("--port", type=int, default=5000)
    live.add_argument("--session", type=int)
    live.add_argument("--idle-seconds", type=float, default=10)
    live.add_argument("--out", type=Path, required=True)
    live.add_argument("--plot", action="store_true")
    live.set_defaults(run=listen)
    summary = commands.add_parser("compare", help="reconcile the receiver with the board's final status")
    summary.add_argument("--receiver", type=Path, required=True)
    summary.add_argument("--board-status", type=Path, required=True)
    summary.add_argument("--out", type=Path)
    summary.set_defaults(run=command_compare)
    event = commands.add_parser("event", help="verify and optionally plot a complete triggered record")
    event.add_argument("--dir", type=Path, required=True)
    event.add_argument("--expect-pulse-index", type=int)
    event.add_argument("--plot", action="store_true")
    event.set_defaults(run=command_event)
    args = parser.parse_args(argv)
    try:
        return args.run(args)
    except (OSError, ValueError, KeyError, TypeError, ImportError) as error:
        print(error, file=sys.stderr)
        return 1


if __name__ == "__main__":
    sys.exit(main())
