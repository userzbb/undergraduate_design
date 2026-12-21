import json
import socket
import struct
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

from host.zcap_host import ENVELOPE, ENTRY, FRAME_HEADER, Receiver, compare, decode_datagram, ramp_value, verify_event


def datagram(sequence, session=42):
    first = sequence * 256
    return (
        ENVELOPE.pack(b"ZUDP", 1, 16, session)
        + FRAME_HEADER.pack(b"ZCAP", 1, 32, sequence, first, 256, 4, 0)
        + b"".join(ENTRY.pack(ramp_value(first + i), 0) for i in range(256))
    )


def status(**fields):
    return {
        "schema": "zcap-status-v1", "state": "terminal", "session_id": "42", "mode": "ramp",
        "source_frames": "5", "dma_frames": "5", "tx_submitted_frames": "5", "capture_errors": "0",
        "tx_errors": "0", "start_ns": "1000000000", "end_ns": "2000000000", "reason": "complete", **fields,
    }


class ProtocolTest(unittest.TestCase):
    def test_ramp_signed_and_length(self):
        _, seq, first, samples = decode_datagram(datagram(128))
        self.assertEqual((seq, first, samples[0], samples[-1]), (128, 32768, (-32768, 0), (-32513, 0)))
        with self.assertRaises(ValueError):
            decode_datagram(datagram(128)[:-1])
        broken = bytearray(datagram(128))
        struct.pack_into("<H", broken, 16 + 32 + 2, 2)
        with self.assertRaises(ValueError):
            decode_datagram(broken)

    def test_aggregate_out_of_order_with_trailing_and_middle_loss(self):
        receiver = Receiver()
        for frame in (datagram(3), datagram(0), datagram(1), datagram(1), datagram(2, 43)):
            receiver.accept(frame)
        result = compare(receiver.summary(), status())
        self.assertEqual(result["missing_ranges"], [[2, 3], [4, 5]])
        self.assertEqual(result["missing_frames"], 2)
        self.assertEqual(result["ramp_sample_errors"], 0)
        self.assertEqual(receiver.summary()["reordered_frames"], 2)
        self.assertEqual(receiver.summary()["foreign_frames"], 1)
        self.assertEqual(result["repeated_frames"], 1)
        with self.assertRaises(ValueError):
            compare(receiver.summary(), status(session_id="12"))

    def test_event_file_requires_complete_evidence_and_correct_trigger(self):
        with tempfile.TemporaryDirectory() as temp:
            directory = Path(temp)
            evidence = status(mode="pulse", event={"first_sample": "255", "trigger_index": "256", "pre": 1, "post": 1})
            (directory / "status.json").write_text(json.dumps(evidence), encoding="utf-8")
            (directory / "capture.bin").write_bytes(ENTRY.pack(-1024, 0) + ENTRY.pack(1024, 1) + ENTRY.pack(-1024, 0))
            self.assertEqual(verify_event(directory, 256), (256, 1, [-1024, 1024, -1024]))
            (directory / "capture.bin").write_bytes(ENTRY.pack(-1024, 0) + ENTRY.pack(1024, 0) + ENTRY.pack(-1024, 0))
            with self.assertRaisesRegex(ValueError, "trigger"):
                verify_event(directory, 256)
            evidence["reason"] = "capture_error"
            (directory / "status.json").write_text(json.dumps(evidence), encoding="utf-8")
            with self.assertRaisesRegex(ValueError, "complete"):
                verify_event(directory, 256)

    def test_windows_or_linux_loopback_cli(self):
        with tempfile.TemporaryDirectory() as temp, socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as sender:
            path = Path(temp) / "receiver.json"
            process = subprocess.Popen(
                [sys.executable, "-m", "host.zcap_host", "listen", "--bind", "127.0.0.1", "--port", "0",
                 "--idle-seconds", "0.4", "--out", str(path)], stdout=subprocess.PIPE, stderr=subprocess.PIPE,
                text=True,
            )
            try:
                listening = process.stderr.readline()
                port = int(listening.rsplit(":", 1)[1])
                for sequence in range(3):
                    sender.sendto(datagram(sequence), ("127.0.0.1", port))
                stdout, stderr = process.communicate(timeout=5)
            finally:
                if process.poll() is None:
                    process.kill()
                    process.communicate(timeout=5)
            self.assertEqual(process.returncode, 0, stdout + stderr)
            result = compare(json.loads(path.read_text(encoding="utf-8")), status(tx_submitted_frames="3"))
            self.assertEqual((result["received_frames"], result["missing_frames"], result["ramp_sample_errors"]), (3, 0, 0))


if __name__ == "__main__":
    unittest.main()
