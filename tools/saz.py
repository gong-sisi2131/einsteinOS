"""Fiddler's session archive (.saz), read and written.

A .saz is a zip.  Per session NNN it holds raw/NNN_c.txt (the request as sent), raw/NNN_s.txt
(the response), raw/NNN_m.xml (Fiddler's metadata: timers, flags) and, for a WebSocket,
raw/NNN_w.txt: \\r\\n, then every message of the connection, each

    {Request|Response}-Length: N\\r\\n{Name: value\\r\\n}...\\r\\n<N bytes: the raw frame>\\r\\n

so a file that messages are appended to is whole after each one.

Request- is client to server (outbound).  The N bytes are the frame as on the wire, header and
mask included.  Writing what was read gives the same bytes back (test_saz_roundtrip).
"""
from __future__ import annotations

import re
import zipfile
from dataclasses import dataclass, field

_SESSION_FILE = re.compile(r"^raw/(\d+)_([csmw])\.(txt|xml)$")
_TIMER = re.compile(rb'(\w+)="([^"]*)"')


@dataclass
class WsMessage:
    id: int
    outbound: bool                 # client -> server ("Request-Length")
    headers: list[tuple[str, str]]  # in Fiddler's order: ID, BitFlags, DoneRead, BeginSend, DoneSend
    raw: bytes                     # the frame as on the wire

    def header(self, name: str) -> str | None:
        for k, v in self.headers:
            if k == name:
                return v
        return None

    @property
    def done_read(self) -> str:
        return self.header("DoneRead") or ""


@dataclass
class Session:
    number: str                    # the file number as written ("675"), width kept
    request: bytes = b""
    response: bytes = b""
    meta: bytes = b""
    ws: list[WsMessage] = field(default_factory=list)
    has_ws: bool = False

    @property
    def sid(self) -> int:
        m = re.search(rb'<Session SID="(\d+)"', self.meta)
        return int(m.group(1)) if m else int(self.number)

    def timer(self, name: str) -> str:
        m = re.search(rb"<SessionTimers ([^>]*)/>", self.meta)
        if m:
            for k, v in _TIMER.findall(m.group(1)):
                if k.decode() == name:
                    return v.decode()
        return ""


def parse_ws(data: bytes) -> list[WsMessage]:
    out: list[WsMessage] = []
    if not data:
        return out
    if data[:2] != b"\r\n":
        raise ValueError("_w.txt: does not start with CRLF")
    i, n = 2, len(data)
    while i < n:
        end = data.index(b"\r\n\r\n", i)
        lines = data[i:end].split(b"\r\n")
        first, rest = lines[0].decode(), lines[1:]
        kind, length = first.split(": ", 1)
        if kind not in ("Request-Length", "Response-Length"):
            raise ValueError(f"_w.txt: unknown message kind {kind!r} at byte {i}")
        headers = [tuple(l.decode().split(": ", 1)) for l in rest]
        i = end + 4
        raw = data[i:i + int(length)]
        if len(raw) != int(length):
            raise ValueError(f"_w.txt: message at byte {i} is cut short")
        i += int(length)
        if data[i:i + 2] != b"\r\n":
            raise ValueError(f"_w.txt: no CRLF after the message ending at byte {i}")
        i += 2
        hid = dict(headers).get("ID")
        out.append(WsMessage(int(hid) if hid else len(out) + 1, kind == "Request-Length", headers, raw))
    return out


WS_FILE_START = b"\r\n"


def ws_bytes(m: WsMessage) -> bytes:
    """One message as appended to a _w.txt (after WS_FILE_START)."""
    kind = "Request-Length" if m.outbound else "Response-Length"
    head = [f"{kind}: {len(m.raw)}"] + [f"{k}: {v}" for k, v in m.headers]
    return "\r\n".join(head).encode() + b"\r\n\r\n" + m.raw + b"\r\n"


def ws_file_bytes(msgs: list[WsMessage]) -> bytes:
    return WS_FILE_START + b"".join(ws_bytes(m) for m in msgs)


def read_saz(path: str) -> list[Session]:
    sessions: dict[str, Session] = {}
    with zipfile.ZipFile(path) as z:
        for name in z.namelist():
            m = _SESSION_FILE.match(name)
            if not m:
                continue
            num, kind = m.group(1), m.group(2)
            s = sessions.setdefault(num, Session(num))
            data = z.read(name)
            if kind == "c":
                s.request = data
            elif kind == "s":
                s.response = data
            elif kind == "m":
                s.meta = data
            else:
                s.has_ws = True
                s.ws = parse_ws(data)
    return [sessions[k] for k in sorted(sessions, key=int)]
