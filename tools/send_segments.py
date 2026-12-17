"""Sends the sealed segments FiddlerScript writes (ROOT/<capture>/segNNNNNN.saz) to fiddler_bridge
as 'Z' records, in order, and moves each to ROOT/<capture>/sent/ once the bridge acks it.  The
reference for fiddler/send_segments.ps1, which does the same on Windows.

The connection breaking (an ssh tunnel dropping) loses nothing: a segment stays in place until it
is acked; connecting again, the sender says who it is (the capture), is told the last seq the
bridge wrote, and goes on after it.

    python3 send_segments.py ROOT [--host 127.0.0.1] [--port 8855] [--window 20] [--hold 30] [--until-idle S]
"""
from __future__ import annotations

import argparse
import os
import re
import socket
import struct
import sys
import time

SEG = re.compile(r"^seg(\d+)\.saz$")


def _b(x: bytes) -> bytes:
    return struct.pack("<I", len(x)) + x


def record(kind: bytes, body: bytes) -> bytes:
    return struct.pack("<I", 1 + len(body)) + kind + body


def pending(capdir: str) -> list[tuple[int, str]]:
    out = []
    for n in os.listdir(capdir):
        m = SEG.match(n)
        if m:
            out.append((int(m.group(1)), n))
    return sorted(out)


def recv_u64(s: socket.socket) -> int:
    b = b""
    while len(b) < 8:
        k = s.recv(8 - len(b))
        if not k:
            raise ConnectionError("bridge closed the connection")
        b += k
    return struct.unpack("<Q", b)[0]


def run_capture(root: str, cap: str, a, stats: dict) -> None:
    capdir = os.path.join(root, cap)
    sent = os.path.join(capdir, "sent")
    os.makedirs(sent, exist_ok=True)
    with socket.create_connection((a.host, a.port), timeout=30) as s:
        s.sendall(record(b"H", _b(cap.encode())))
        acked = recv_u64(s)
        while True:
            todo = pending(capdir)
            for seq, n in todo:                     # written before the tunnel broke, its ack lost
                if seq <= acked:
                    os.replace(os.path.join(capdir, n), os.path.join(sent, n))
            todo = [(q, n) for q, n in todo if q > acked][: a.window]
            if not todo:                            # keep the connection: Fiddler seals the next soon
                if time.monotonic() - stats["last_busy"] > a.hold:
                    return
                time.sleep(0.02)
                continue
            stats["last_busy"] = time.monotonic()
            for seq, n in todo:
                data = open(os.path.join(capdir, n), "rb").read()
                s.sendall(record(b"Z", struct.pack("<Q", seq) + _b(cap.encode()) + _b(n.encode()) + _b(data)))
                stats["bytes"] += len(data)
            last = todo[-1][0]
            while acked < last:
                acked = recv_u64(s)
                for seq, n in todo:
                    if seq <= acked and os.path.exists(os.path.join(capdir, n)):
                        os.replace(os.path.join(capdir, n), os.path.join(sent, n))
                        stats["segments"] += 1


def main() -> None:
    ap = argparse.ArgumentParser()
    ap.add_argument("root")
    ap.add_argument("--host", default="127.0.0.1")
    ap.add_argument("--port", type=int, default=8855)
    ap.add_argument("--window", type=int, default=20)
    ap.add_argument("--hold", type=float, default=30, help="seconds an idle connection stays open")
    ap.add_argument("--until-idle", type=float, default=0, help="exit after this many seconds with nothing to send")
    a = ap.parse_args()
    stats = {"segments": 0, "bytes": 0, "reconnects": 0, "last_busy": time.monotonic()}
    idle_since = time.monotonic()
    while True:
        busy = False
        caps = sorted(d for d in os.listdir(a.root) if os.path.isdir(os.path.join(a.root, d)))
        for cap in caps:
            if not pending(os.path.join(a.root, cap)):
                continue
            busy = True
            stats["last_busy"] = time.monotonic()
            try:
                run_capture(a.root, cap, a, stats)
            except (OSError, ConnectionError) as e:
                stats["reconnects"] += 1
                print(f"send_segments: {cap}: {e}; connecting again", file=sys.stderr, flush=True)
                time.sleep(1)
        if busy:
            idle_since = time.monotonic()
        elif a.until_idle and time.monotonic() - idle_since > a.until_idle:
            break
        time.sleep(0.05)
    print(f"send_segments: {stats['segments']} segments acked, {stats['bytes'] / 1e6:.1f} MB, "
          f"{stats['reconnects']} reconnects", flush=True)


if __name__ == "__main__":
    main()
