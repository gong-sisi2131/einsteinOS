"""A .saz shaped like a real capture, for tests where the real one is not at hand: HTTP sessions
spread over the capture (some long, in flight across many 200 ms ticks) and WebSocket connections
whose binary messages are in the game's envelope (some zlib, some in several fragments), one
closed mid-capture and one still open at the end.  Same file layout and _m.xml / _w.txt syntax as
Fiddler's.

    python3 make_test_saz.py OUT.saz [--seconds 40] [--sessions 300] [--seed 1]
"""
from __future__ import annotations

import argparse
import datetime as dt
import os
import random
import struct
import zipfile
import zlib

from saz import WsMessage, ws_file_bytes

TZ = dt.timezone(dt.timedelta(hours=8))
T0 = dt.datetime(2026, 12, 17, 15, 0, 0, tzinfo=TZ)
NEVER = "0001-01-01T00:00:00"


def stamp(t: float) -> str:
    d = T0 + dt.timedelta(seconds=t)
    return d.strftime("%Y-%m-%dT%H:%M:%S.") + f"{d.microsecond:06d}0" + "+08:00"


def meta(sid: int, begin: float, end: float) -> bytes:
    names = ["ClientConnected", "ClientBeginRequest", "GotRequestHeaders", "ClientDoneRequest",
             "ServerConnected", "FiddlerBeginRequest", "ServerGotRequest", "ServerBeginResponse",
             "GotResponseHeaders", "ServerDoneResponse", "ClientBeginResponse", "ClientDoneResponse"]
    ts = [begin, begin, begin + .001, begin + .002, begin + .01, begin + .011, begin + .012,
          end - .02, end - .019, end - .002, end - .001, end]
    timers = " ".join(f'{n}="{stamp(t)}"' for n, t in zip(names, ts))
    return (f'<?xml version="1.0" encoding="utf-8"?>\r\n<Session SID="{sid}" BitFlags="0">\r\n'
            f'  <SessionTimers {timers} GatewayTime="0" DNSTime="0" TCPConnectTime="0" HTTPSHandshakeTime="0" />\r\n'
            f'  <PipeInfo CltReuse="true" />\r\n  <SessionFlags>\r\n'
            f'    <SessionFlag N="x-clientip" V="127.0.0.1" />\r\n'
            f'    <SessionFlag N="x-processinfo" V="proxifier:4321" />\r\n'
            f'  </SessionFlags>\r\n</Session>').encode()


def envelope(cmd: int, body: bytes, z: bool) -> bytes:
    if z:
        body = zlib.compress(body)
    hdr = struct.pack("<HHBBBB", 8 + len(body), cmd, 0, 0x08 if z else 0, 0, 8)
    return hdr + body


def frames(payload: bytes, outbound: bool, parts: int, rnd: random.Random, opcode: int = 2) -> list[bytes]:
    cuts = sorted(rnd.sample(range(1, len(payload)), parts - 1)) if parts > 1 and len(payload) > parts else []
    pieces = [payload[a:b] for a, b in zip([0] + cuts, cuts + [len(payload)])]
    out = []
    for i, p in enumerate(pieces):
        b0 = (0x80 if i == len(pieces) - 1 else 0) | (opcode if i == 0 else 0)
        n = len(p)
        h = bytes([b0])
        mbit = 0x80 if outbound else 0
        if n < 126:
            h += bytes([mbit | n])
        elif n < 65536:
            h += bytes([mbit | 126]) + struct.pack(">H", n)
        else:
            h += bytes([mbit | 127]) + struct.pack(">Q", n)
        if outbound:
            key = bytes(rnd.randrange(256) for _ in range(4))
            p = key + bytes(c ^ key[j & 3] for j, c in enumerate(p))
        out.append(h + p)
    return out


def main() -> None:
    ap = argparse.ArgumentParser()
    ap.add_argument("out")
    ap.add_argument("--seconds", type=float, default=40)
    ap.add_argument("--sessions", type=int, default=300)
    ap.add_argument("--seed", type=int, default=1)
    a = ap.parse_args()
    rnd = random.Random(a.seed)
    T = a.seconds
    items = []   # (begin, kind, data)
    for _ in range(a.sessions):
        b = rnd.uniform(0, T - 1)
        d = rnd.choice([rnd.uniform(.03, .4)] * 8 + [rnd.uniform(1, 4), rnd.uniform(4, min(12, T - b - .1))])
        items.append((b, "http", min(d, T - b - .05)))
    ws_plan = [(2.0, T * .85, True), (T * .25, T - .05, False)]   # (begin, end, closes)
    for b, e, closes in ws_plan:
        items.append((b, "ws", (e, closes)))
    items.sort(key=lambda x: x[0])
    with zipfile.ZipFile(a.out, "w", zipfile.ZIP_DEFLATED) as z:
        z.writestr("[Content_Types].xml", '<?xml version="1.0" encoding="utf-8" ?><Types/>')
        for sid, (b, kind, d) in enumerate(items, 1):
            if kind == "http":
                path = rnd.choice(["/api/user", "/cgi-bin/report", "/static/app.js", "/mp/getmsg", "/img/a.png"])
                body = os.urandom(rnd.choice([0, 200, 3000, 40000]))
                req = (f"GET https://example.test{path}?n={sid} HTTP/1.1\r\nHost: example.test\r\n"
                       f"User-Agent: test\r\n\r\n").encode()
                resp = (f"HTTP/1.1 200 OK\r\nContent-Length: {len(body)}\r\n"
                        f"Content-Type: application/octet-stream\r\n\r\n").encode() + body
                z.writestr(f"raw/{sid:03d}_c.txt", req)
                z.writestr(f"raw/{sid:03d}_s.txt", resp)
                z.writestr(f"raw/{sid:03d}_m.xml", meta(sid, b, b + d))
            else:
                e, closes = d
                req = (b"GET https://game.test/ws HTTP/1.1\r\nHost: game.test\r\nUpgrade: websocket\r\n"
                       b"Connection: Upgrade\r\nSec-WebSocket-Version: 13\r\nSec-WebSocket-Key: dGVzdA==\r\n\r\n")
                resp = (b"HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n"
                        b"Sec-WebSocket-Accept: s3pPLMBiTxaQ9kYGzzhZRbK+xOo=\r\n\r\n")
                z.writestr(f"raw/{sid:03d}_c.txt", req)
                z.writestr(f"raw/{sid:03d}_s.txt", resp)
                z.writestr(f"raw/{sid:03d}_m.xml", meta(sid, b, b + .08))   # done at the handshake
                msgs, t, mid = [], b + .1, 0
                while t < e - .2:
                    out = rnd.random() < .35
                    payload = envelope(rnd.randrange(1000, 1100), os.urandom(rnd.choice([20, 300, 3000])),
                                       rnd.random() < .5)
                    parts = rnd.choice([1, 1, 1, 1, 2, 3])
                    for raw in frames(payload, out, parts, rnd):
                        mid += 1
                        msgs.append(WsMessage(mid, out, [("ID", str(mid)), ("BitFlags", "0"),
                                                         ("DoneRead", stamp(t)), ("BeginSend", stamp(t + .0005)),
                                                         ("DoneSend", stamp(t + .001))], raw))
                        t += .0002
                    t += rnd.expovariate(1 / .08)
                if closes:
                    for out in (True, False):
                        mid += 1
                        raw = frames(struct.pack(">H", 1000), out, 1, rnd, opcode=8)[0]
                        msgs.append(WsMessage(mid, out, [("ID", str(mid)), ("BitFlags", "0"),
                                                         ("DoneRead", stamp(e - .1 + .01 * out)),
                                                         ("BeginSend", stamp(e - .1)), ("DoneSend", stamp(e - .1))], raw))
                z.writestr(f"raw/{sid:03d}_w.txt", ws_file_bytes(msgs))
    print(f"{a.out}: {len(items)} sessions over {T:.0f} s")


if __name__ == "__main__":
    main()
