"""Stand-in for Fiddler in a test, and the reference for FiddlerScript's sender: sends a .saz to
fiddler_bridge as Fiddler would have sent it live -- each session when it finished
(ClientDoneResponse), each WebSocket message when Fiddler read it (DoneRead), at that pace
(divided by --speed) -- in the bridge's records (include/fiddler_dds/wire.hpp).

Capturing and sending are apart: the capture side only appends to a queue and never waits on the
network.  The sending side keeps each record until the bridge acks it; when the connection breaks
(an ssh tunnel dropping), it connects again, says who it is, is told the last seq written, and
sends again what came after.

    python3 replay_saz.py capture.saz [--host 127.0.0.1] [--port 8855] [--speed 10] [--cap NAME] [--sender ID]
"""
from __future__ import annotations

import argparse
import datetime as dt
import os
import socket
import struct
import sys
import threading
import time
from collections import deque

from saz import read_saz


def when(s: str) -> float:
    if "." in s:  # Fiddler writes 7 fractional digits; Python reads 6
        head, rest = s.split(".", 1)
        frac = "".join(c for c in rest if c.isdigit())
        s = f"{head}.{frac[:6]}{rest[len(frac):]}"
    return dt.datetime.fromisoformat(s).timestamp()


def _b(x: bytes) -> bytes:
    return struct.pack("<I", len(x)) + x


def _s(x: str) -> bytes:
    return _b(x.encode("utf-8"))


def record(kind: bytes, body: bytes) -> bytes:
    return struct.pack("<I", 1 + len(body)) + kind + body


def hello(sender: str) -> bytes:
    return record(b"H", _s(sender))


def session_body(cap, s) -> tuple[bytes, bytes]:
    return b"S", _s(cap) + struct.pack("<iB", s.sid, int(s.has_ws)) + _b(s.request) + _b(s.response) + _b(s.meta)


def ws_body(cap, sid, m) -> tuple[bytes, bytes]:
    h = b"".join(_s(k) + _s(v) for k, v in m.headers)
    return b"W", _s(cap) + struct.pack("<iiBI", sid, m.id, int(m.outbound), len(m.headers)) + h + _b(m.raw)


class Sender:
    """Keeps every record until the bridge acks it; connects again and resumes when the link breaks."""

    def __init__(self, host: str, port: int, sender: str) -> None:
        self.addr, self.sender = (host, port), sender
        self.cv = threading.Condition()
        self.unacked: deque[tuple[int, bytes]] = deque()
        self.seq = 0
        self.closed = False
        self.connects = self.resent = self.max_unacked = 0
        self.t = threading.Thread(target=self._run, daemon=True)
        self.t.start()

    def put(self, kind: bytes, body: bytes) -> None:          # the capture side: never waits
        with self.cv:
            self.seq += 1
            self.unacked.append((self.seq, record(kind, struct.pack("<Q", self.seq) + body)))
            self.max_unacked = max(self.max_unacked, len(self.unacked))
            self.cv.notify_all()

    def finish(self) -> None:
        with self.cv:
            self.closed = True
            self.cv.notify_all()
            while self.unacked:
                self.cv.wait(0.5)
        self.t.join(5)

    def _acks(self, sock: socket.socket) -> None:
        buf = b""
        try:
            while True:
                chunk = sock.recv(4096)
                if not chunk:
                    break
                buf += chunk
                while len(buf) >= 8:
                    (a,), buf = struct.unpack("<Q", buf[:8]), buf[8:]
                    with self.cv:
                        while self.unacked and self.unacked[0][0] <= a:
                            self.unacked.popleft()
                        self.cv.notify_all()
        except OSError:
            pass
        with self.cv:
            self.cv.notify_all()

    def _run(self) -> None:
        while True:
            with self.cv:
                if self.closed and not self.unacked:
                    return
            try:
                sock = socket.create_connection(self.addr, timeout=5)
                sock.settimeout(None)
                sock.sendall(hello(self.sender))
                got = b""
                while len(got) < 8:
                    c = sock.recv(8 - len(got))
                    if not c:
                        raise OSError("closed before the resume point")
                    got += c
                resume = struct.unpack("<Q", got)[0]
            except OSError:
                time.sleep(0.3)
                continue
            self.connects += 1
            reader = threading.Thread(target=self._acks, args=(sock,), daemon=True)
            reader.start()
            with self.cv:
                while self.unacked and self.unacked[0][0] <= resume:
                    self.unacked.popleft()
                sent_upto = resume
                if self.connects > 1:
                    self.resent += sum(1 for q, _ in self.unacked if q <= self.seq)
            try:
                while True:
                    with self.cv:
                        todo = [r for q, r in self.unacked if q > sent_upto]
                        last = self.unacked[-1][0] if self.unacked else sent_upto
                        if not todo:
                            if self.closed and not self.unacked:
                                break
                            if not reader.is_alive():
                                raise OSError("link closed")
                            self.cv.wait(0.2)
                            continue
                    sock.sendall(b"".join(todo))
                    sent_upto = max(sent_upto, last)
            except OSError:
                pass
            try:
                sock.close()
            except OSError:
                pass
            with self.cv:
                if self.closed and not self.unacked:
                    return


def main() -> None:
    ap = argparse.ArgumentParser()
    ap.add_argument("saz")
    ap.add_argument("--host", default="127.0.0.1")
    ap.add_argument("--port", type=int, default=8855)
    ap.add_argument("--speed", type=float, default=1.0, help="0: as fast as it can")
    ap.add_argument("--cap", default=None)
    ap.add_argument("--sender", default=None)
    a = ap.parse_args()
    cap = a.cap or os.path.splitext(os.path.basename(a.saz))[0]
    ev = []
    for s in read_saz(a.saz):
        ev.append((when(s.timer("ClientDoneResponse") or s.timer("ClientBeginRequest")), 1, session_body(cap, s)))
        for m in s.ws:
            ev.append((when(m.done_read), 0, ws_body(cap, s.sid, m)))
    ev.sort(key=lambda e: (e[0], e[1]))
    snd = Sender(a.host, a.port, a.sender or f"{socket.gethostname()}:{cap}")
    t0, start, late = ev[0][0], time.monotonic(), 0.0
    for t, _, (kind, body) in ev:
        if a.speed > 0:
            due = start + (t - t0) / a.speed
            now = time.monotonic()
            if due > now:
                time.sleep(due - now)
            else:
                late = max(late, now - due)
        snd.put(kind, body)
    captured = time.monotonic() - start
    snd.finish()
    n_s = sum(1 for e in ev if e[1] == 1)
    print(f"replay: {cap}: {n_s} sessions, {len(ev) - n_s} ws messages captured in {captured:.1f}s "
          f"(capture {ev[-1][0] - t0:.1f}s, speed {a.speed}), all acked after {time.monotonic() - start:.1f}s; "
          f"capture side most behind schedule {late * 1000:.0f} ms; connections {snd.connects}, "
          f"records sent again {snd.resent}, most unacked at once {snd.max_unacked}", file=sys.stderr)


if __name__ == "__main__":
    main()
