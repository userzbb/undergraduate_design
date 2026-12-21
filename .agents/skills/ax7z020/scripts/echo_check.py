"""Verify one binary echo with the AX7Z020 S1 TCP server."""
import argparse
import socket


def check(host, port):
    data = bytes(range(256))
    with socket.create_connection((host, port), timeout=3) as client:
        client.sendall(data)
        reply = bytearray()
        while len(reply) < len(data):
            block = client.recv(len(data) - len(reply))
            if not block:
                raise EOFError(f"only {len(reply)} bytes received")
            reply.extend(block)
        if reply != data:
            raise ValueError("echo mismatch")
    print(f"PASS: {len(data)} bytes")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("host", help="Board IP printed by the UART")
    parser.add_argument("--port", type=int, default=7)
    args = parser.parse_args()
    check(args.host, args.port)
