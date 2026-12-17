"""南宁麻将 (nnmj) over the jiaxiangxm game WebSocket: the envelope and the in-game messages, as
read from 1215_majiang.saz (docs/nnmj_protocol.md).  Reference decoder; one event per message.

    python3 nnmj.py CAPTURE.saz            one JSON event per line on stdout (seats, never user ids)
    python3 nnmj.py CAPTURE.saz --check    replays the hand and checks it against the settlement
"""
from __future__ import annotations

import collections
import json
import struct
import sys
import zlib

# ---- tiles: 0x01-0x09, 0x11-0x19, 0x21-0x29 three suits, 0x31-0x37 honours (the 34 codes the
# client's card_<n>.mp3 audio is named by).  Which suit is which, and the honour order, is the usual
# convention of such servers, not read from the capture.
SUIT = {0: "m", 1: "s", 2: "p"}          # 万 / 条(索) / 筒 by convention
HONOR = {0x31: "E", 0x32: "S", 0x33: "W", 0x34: "N", 0x35: "C", 0x36: "F", 0x37: "P"}  # 东南西北中发白
HIDDEN = 0xFF


def tile_name(t: int) -> str:
    if t == HIDDEN:
        return "?"
    if t in HONOR:
        return HONOR[t]
    s, r = t >> 4, t & 0xF
    if s in SUIT and 1 <= r <= 9:
        return f"{r}{SUIT[s]}"
    return f"#{t:02x}"


def is_tile(t: int) -> bool:
    return t in HONOR or ((t >> 4) in SUIT and 1 <= (t & 0xF) <= 9)


# ---- envelope: [0:2] u16 length of the whole message, [2:4] u16 command, [4] key index (login),
# [5] flags (0x40 always; 0x08 body zlib; 0x02 body encrypted; 0x80 routed), [6] 0,
# [7] header length (8, or 24: + u32 node, i32 table (-2 in the hall), u32 user id, u32 game id)
def envelope(d: bytes) -> dict:
    n, cmd = struct.unpack_from("<HH", d)
    flags, hlen = d[5], d[7]
    if n != len(d):
        raise ValueError(f"envelope says {n} bytes, message has {len(d)}")
    body = d[hlen:]
    if flags & 0x08:
        body = zlib.decompress(body)
    return {"cmd": cmd, "flags": flags, "hlen": hlen, "body": body}


HEARTBEAT = 0xFFFF   # C>S u32 tick (ms), u32 last round trip (ms); S>C echoes the tick

MELD = {0x1E: "pong"}


def _meld(m: bytes) -> dict:
    # 21 bytes: u8 kind, 7 x 0, u16 from seat, u16 tile, 3 bytes as drawn (0xff where the claimed tile lies)
    return {"kind": MELD.get(m[0], f"#{m[0]:02x}"), "from": struct.unpack_from("<H", m, 8)[0],
            "tile": tile_name(m[10]), "shape": [tile_name(x) for x in m[12:15]]}


def _hand(b: bytes) -> list[str]:
    return [tile_name(x) for x in b if x]


def game_event(cmd: int, b: bytes, outbound: bool) -> dict | None:
    """One in-game message -> event, or None for one that is not part of the hand."""
    if not outbound:
        if cmd == 33:     # this player's seat, after its 4105 (uid, sitting)
            return {"ev": "seat_assigned", "seat": struct.unpack_from("<H", b)[0]}
        if cmd == 4250:
            return {"ev": "game_start"}
        if cmd == 34:     # deal: u32 (1 here), 14-byte hand slot, ...
            return {"ev": "deal", "hand": _hand(b[4:18])}
        if cmd == 36:     # draw: u16 seq, u8 seat, 0, tile (0xff: another's), u16 options
            seq, seat = struct.unpack_from("<HB", b)
            return {"ev": "draw", "seq": seq, "seat": seat, "tile": tile_name(b[4]), "options": b[5:].hex()}
        if cmd == 38:     # discard: u16 seq, u8 seat, 0, tile, 0, u8 n, n x 5-byte claim offered to me
            seq, seat = struct.unpack_from("<HB", b)
            n = b[6]
            offers = [{"kind": MELD.get(b[7 + 5 * i], f"#{b[7 + 5 * i]:02x}"), "raw": b[7 + 5 * i:12 + 5 * i].hex()}
                      for i in range(n)]
            return {"ev": "discard", "seq": seq, "seat": seat, "tile": tile_name(b[4]), "offers": offers}
        if cmd == 40:     # claim made: u16 seq, u8 seat, u8 2, 4 bytes, u8 meld index, meld
            seq, seat = struct.unpack_from("<HB", b)
            return {"ev": "meld", "seq": seq, "seat": seat, "index": b[8], **_meld(b[9:30])}
        if cmd == 62:
            return {"ev": "turn_end"}
        if cmd == 6:      # S>C n, C>S 7 n back, S>C 8 per-seat counts
            return {"ev": "sync", "n": struct.unpack_from("<H", b)[0]}
        if cmd == 8:
            return {"ev": "sync_state", "seats": list(b[:4])}
        if cmd == 35:     # settlement
            return {"ev": "settle",
                    "delta": list(struct.unpack_from("<4q", b, 0)),
                    "base": [struct.unpack_from("<i", b, 65 + 8 * s)[0] for s in range(4)],
                    "half": [struct.unpack_from("<i", b, 597 + 8 * s)[0] for s in range(4)],
                    "hands": [_hand(b[120 + 14 * s:134 + 14 * s]) for s in range(4)],
                    "melds": [[_meld(b[176 + 84 * s + 21 * k:197 + 84 * s + 21 * k])
                               for k in range(4) if b[176 + 84 * s + 21 * k]] for s in range(4)],
                    "extra_tiles": _hand(b[557:557 + b[523]]),
                    "flags": b[112:120].hex()}
        if cmd == 4104:
            return {"ev": "player_left"}
        if cmd == 31:
            return {"ev": "table_closed"}
    else:
        if cmd == 37:     # my discard: u16 seq of my draw, tile, 0
            return {"ev": "my_discard", "seq": struct.unpack_from("<H", b)[0], "tile": tile_name(b[2])}
        if cmd == 39:     # my answer to an offer: u16 seq, u16 kind, u8 1 (take)
            seq, kind = struct.unpack_from("<HH", b)
            return {"ev": "my_claim", "seq": seq, "kind": MELD.get(kind, f"#{kind:02x}"), "take": b[4]}
        if cmd == 7:
            return {"ev": "sync_ack", "n": struct.unpack_from("<H", b)[0]}
        if cmd in (32, 500):
            return {"ev": "ready", "cmd": cmd}
    return None


def events_of_saz(path: str):
    sys.path.insert(0, __file__.rsplit("/", 1)[0])
    from saz import read_saz
    from wsproto import Assembler, decode_frame
    for s in read_saz(path):
        if not s.has_ws or b"jiaxiangxm.com" not in s.request.split(b"\r\n", 1)[0]:
            continue
        a = Assembler()
        for m in s.ws:
            r = a.feed(m.outbound, decode_frame(m.raw))
            if r is None or r[0] != 2:
                continue
            env = envelope(r[1])
            if env["cmd"] == HEARTBEAT or env["flags"] & 0x02:
                continue
            e = game_event(env["cmd"], env["body"], m.outbound)
            if e:
                e["sid"], e["id"], e["at"] = s.sid, m.id, m.done_read
                yield e


def check(events: list[dict]) -> list[str]:
    """Replay the hand from the events; the settlement must agree."""
    fails = []
    deal = [e for e in events if e["ev"] == "deal"]
    settle = [e for e in events if e["ev"] == "settle"]
    if not deal or not settle:
        return ["no deal or no settlement in the capture"]
    me = [e["seat"] for e in events if e["ev"] == "seat_assigned"]
    first = next(e for e in events if e["ev"] in ("draw", "discard"))
    dealer = first["seat"]
    size = [13] * 4
    size[dealer] = 14
    mine = collections.Counter(deal[0]["hand"])
    my_seat = next(e["seat"] for e in events if e["ev"] == "draw" and e["tile"] != "?")
    seq = None
    for e in events:
        if e["ev"] in ("draw", "discard", "meld"):
            if seq is not None and e["seq"] != seq + 1:
                fails.append(f"seq {e['seq']} after {seq}")
            seq = e["seq"]
        if e["ev"] == "draw":
            size[e["seat"]] += 1
            if e["seat"] == my_seat:
                mine[e["tile"]] += 1
        elif e["ev"] == "discard":
            size[e["seat"]] -= 1
            if e["seat"] == my_seat:
                mine[e["tile"]] -= 1
            last = e
        elif e["ev"] == "meld":
            size[e["seat"]] -= 2
            if e["seat"] == my_seat:
                mine[e["tile"]] -= 2
    st = settle[0]
    winners = [s for s in range(4) if st["delta"][s] > 0]
    for s in range(4):
        want = size[s] + (1 if s in winners and len(st["hands"][s]) == size[s] + 1 else 0)
        if len(st["hands"][s]) != want:
            fails.append(f"seat {s}: {len(st['hands'][s])} tiles settled, {size[s]} replayed")
    mh = sorted(t for t, c in mine.items() for _ in range(c))
    if mh != sorted(st["hands"][my_seat]):
        fails.append(f"my hand replayed {mh}, settled {sorted(st['hands'][my_seat])}")
    if sum(st["delta"]) != 0:
        fails.append(f"deltas do not sum to 0: {st['delta']}")
    melds = sum(len(m) for m in st["melds"])
    if melds != sum(1 for e in events if e["ev"] == "meld"):
        fails.append("melds in settlement differ from the claims made")
    return fails


if __name__ == "__main__":
    evs = list(events_of_saz(sys.argv[1]))
    if "--check" in sys.argv:
        f = check(evs)
        print("PASS" if not f else "FAIL:\n  " + "\n  ".join(f))
        sys.exit(1 if f else 0)
    for e in evs:
        print(json.dumps(e, ensure_ascii=False))
