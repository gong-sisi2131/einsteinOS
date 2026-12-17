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
import io
import os
import re
import socket
import struct
import sys
import time
import zipfile

from saz import WS_FILE_START, parse_ws, ws_bytes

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


SID = re.compile(rb'<Session SID="(\d+)"')
ENTRY = re.compile(r"^raw/0*(\d+)_([csmw])\.(txt|xml)$")


def merge(paths: list[str], last_sent: dict[int, int]) -> tuple[bytes, dict[int, int]]:
    """The pending segments as one: each session as it stands in the newest of them, and of a
    WebSocket only the messages after the last one the bridge has acked (last_sent): Fiddler's
    segments each carry an open WebSocket whole, so a tunnel that is slower than they come would
    carry the same frames again and again.  Returns the archive and, per session, the last message
    id in it."""
    sess: dict[int, dict[str, bytes]] = {}
    msgs: dict[int, dict[int, object]] = {}
    for p in paths:
        with zipfile.ZipFile(p) as z:
            byfile: dict[str, dict[str, bytes]] = {}
            for n in z.namelist():
                m = ENTRY.match(n)
                if m:
                    byfile.setdefault(m.group(1), {})[m.group(2)] = z.read(n)
            for parts in byfile.values():
                m = SID.search(parts.get("m", b""))
                if not m:
                    continue
                sid = int(m.group(1))
                cur = sess.setdefault(sid, {})
                cur.update({k: v for k, v in parts.items() if k != "w"})
                if "w" in parts:
                    for wm in parse_ws(parts["w"]):
                        if wm.id > last_sent.get(sid, 0):
                            msgs.setdefault(sid, {})[wm.id] = wm
    out = io.BytesIO()
    upto = dict(last_sent)
    with zipfile.ZipFile(out, "w", zipfile.ZIP_DEFLATED) as z:
        z.writestr("[Content_Types].xml", '<?xml version="1.0" encoding="utf-8" ?><Types/>')
        for k, (sid, parts) in enumerate(sorted(sess.items()), 1):
            for kind, ext in (("c", "txt"), ("s", "txt"), ("m", "xml")):
                if kind in parts:
                    z.writestr(f"raw/{k:03d}_{kind}.{ext}", parts[kind])
            new = [msgs[sid][i] for i in sorted(msgs.get(sid, {}))]
            if new:
                z.writestr(f"raw/{k:03d}_w.txt", WS_FILE_START + b"".join(ws_bytes(m) for m in new))
                upto[sid] = new[-1].id
    return out.getvalue(), upto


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
            last = todo[-1][0]
            data, upto = merge([os.path.join(capdir, n) for _, n in todo], stats["last_sent"].setdefault(cap, {}))
            name = f"seg{todo[0][0]:06d}-{last:06d}.saz"
            s.sendall(record(b"Z", struct.pack("<Q", last) + _b(cap.encode()) + _b(name.encode()) + _b(data)))
            stats["bytes"] += len(data)
            s.settimeout(30 + len(data) / a.min_rate)
            t0 = time.monotonic()
            while acked < last:
                acked = recv_u64(s)
            stats["last_sent"][cap] = upto            # the bridge has these: the next merge starts after them
            for _, n in todo:
                os.replace(os.path.join(capdir, n), os.path.join(sent, n))
                stats["segments"] += 1
            took = time.monotonic() - t0
            if took >= 5 or len(data) >= 1 << 20:
                print(f"send_segments: {len(todo)} segments up to seq {last} as one of {len(data) / 1e3:.1f} kB, "
                      f"acked in {took:.1f} s", flush=True)


def main() -> None:
    ap = argparse.ArgumentParser()
    ap.add_argument("root")
    ap.add_argument("--host", default="127.0.0.1")
    ap.add_argument("--port", type=int, default=8855)
    ap.add_argument("--window", type=int, default=500, help="segments merged into one at most")
    ap.add_argument("--min-rate", type=float, default=20000, help="bytes/s the tunnel carries at worst")
    ap.add_argument("--hold", type=float, default=30, help="seconds an idle connection stays open")
    ap.add_argument("--until-idle", type=float, default=0, help="exit after this many seconds with nothing to send")
    a = ap.parse_args()
    stats = {"segments": 0, "bytes": 0, "reconnects": 0, "last_busy": time.monotonic(), "last_sent": {}}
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
