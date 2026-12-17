"""A capture's game sockets as fiddler_tap writes them, with nothing personal left: for a reader's
tests (einsteinOS net/nnmj).  Kept: the frames of the commands a hand is decoded from and the
heartbeat, as on the wire (mask included); taken out: every other message (login, hall, profiles),
the user id in each 24-byte header and in 4105/4104, the socket's path and headers.

    python3 make_tap_fixture.py CAPTURE.saz OUT.bin
"""
import struct
import sys

from saz import read_saz
from wsproto import decode_frame

KEEP = {33, 4250, 34, 36, 38, 40, 62, 6, 8, 35, 4104, 31, 37, 39, 7, 32, 500, 4105, 0xFFFF}
CAP = "capture-1215"


def b(x): return struct.pack("<I", len(x)) + x
def s(x): return b(x.encode())
def rec(kind, f): return struct.pack("<I", 1 + len(f)) + kind + f


def frame(fin_op, payload, key):
    n = len(payload)
    mbit = 0x80 if key else 0
    h = bytes([fin_op]) + (bytes([mbit | n]) if n < 126 else bytes([mbit | 126]) + struct.pack(">H", n) if n < 65536
                           else bytes([mbit | 127]) + struct.pack(">Q", n))
    if key:
        payload = key + bytes(c ^ key[j & 3] for j, c in enumerate(payload))
    return h + payload


out = bytearray()
kept = dropped = 0
for sess in read_saz(sys.argv[1]):
    if not sess.has_ws or b"jiaxiangxm.com" not in sess.request.split(b"\r\n", 1)[0]:
        continue
    req = b"GET https://dif2009.jiaxiangxm.com/ws HTTP/1.1\r\nHost: dif2009.jiaxiangxm.com\r\nUpgrade: websocket\r\n\r\n"
    resp = b"HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\n\r\n"
    meta = f'<?xml version="1.0" encoding="utf-8"?>\r\n<Session SID="{sess.sid}" BitFlags="0" />'.encode()
    out += rec(b"S", struct.pack("<Q", 0) + s(CAP) + struct.pack("<iB", sess.sid, 1) + b(req) + b(resp) + b(meta))
    for m in sess.ws:
        f = decode_frame(m.raw)
        p = bytearray(f.payload)
        if f.opcode == 2:
            if len(p) < 8 or struct.unpack_from("<H", p, 2)[0] not in KEEP:
                dropped += 1
                continue
            cmd, hl = struct.unpack_from("<H", p, 2)[0], p[7]
            if hl == 24:
                p[16:20] = b"\0\0\0\0"
            if cmd in (4105, 4104):
                p[hl:hl + 4] = b"\0\0\0\0"
        raw = frame(m.raw[0], bytes(p), m.raw[2 + (2 if (m.raw[1] & 0x7f) == 126 else 0):][:4] if m.outbound else b"")
        heads = [(k, v) for k, v in m.headers if k in ("ID", "BitFlags", "DoneRead")]
        f2 = struct.pack("<Q", 0) + s(CAP) + struct.pack("<iiBI", sess.sid, m.id, int(m.outbound), len(heads))
        f2 += b"".join(s(k) + s(v) for k, v in heads) + b(raw)
        out += rec(b"W", f2)
        kept += 1
open(sys.argv[2], "wb").write(out)
print(f"{sys.argv[2]}: {kept} messages kept, {dropped} taken out, {len(out)} bytes")
