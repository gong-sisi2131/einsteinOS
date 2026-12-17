"""WebSocket frames (RFC 6455) as Fiddler records them: one whole frame per message, mask included."""
from __future__ import annotations

from dataclasses import dataclass

OPCODES = {0x0: "cont", 0x1: "text", 0x2: "binary", 0x8: "close", 0x9: "ping", 0xA: "pong"}


@dataclass
class Frame:
    fin: bool
    rsv: int
    opcode: int
    masked: bool
    payload: bytes   # unmasked
    rest: bytes      # bytes after the frame, if the record held more than one

    @property
    def kind(self) -> str:
        return OPCODES.get(self.opcode, f"op{self.opcode:x}")


def decode_frame(raw: bytes) -> Frame:
    if len(raw) < 2:
        raise ValueError("frame shorter than its 2-byte header")
    b0, b1 = raw[0], raw[1]
    n, i = b1 & 0x7F, 2
    if n == 126:
        n, i = int.from_bytes(raw[2:4], "big"), 4
    elif n == 127:
        n, i = int.from_bytes(raw[2:10], "big"), 10
    masked = bool(b1 & 0x80)
    key = b""
    if masked:
        key, i = raw[i:i + 4], i + 4
    body = raw[i:i + n]
    if len(body) != n:
        raise ValueError(f"frame says {n} payload bytes, holds {len(body)}")
    if masked:
        body = bytes(c ^ key[j & 3] for j, c in enumerate(body))
    return Frame(bool(b0 & 0x80), (b0 >> 4) & 7, b0 & 0x0F, masked, body, raw[i + n:])


class Assembler:
    """Joins a data frame and its continuations into one message, per direction.

    Control frames (close/ping/pong) may arrive between fragments and are messages of their own.
    """

    def __init__(self) -> None:
        self._open: dict[bool, tuple[int, list[bytes]]] = {}

    def feed(self, outbound: bool, f: Frame) -> tuple[int, bytes] | None:
        if f.opcode >= 0x8:
            return f.opcode, f.payload
        if f.opcode != 0x0:
            if outbound in self._open:
                raise ValueError("a new data frame began before the last message was finished")
            self._open[outbound] = (f.opcode, [f.payload])
        else:
            if outbound not in self._open:
                raise ValueError("a continuation frame with no message to continue")
            self._open[outbound][1].append(f.payload)
        if not f.fin:
            return None
        op, parts = self._open.pop(outbound)
        return op, b"".join(parts)
