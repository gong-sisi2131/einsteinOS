"""Stand-in for Fiddler + fiddler/fdds_5hz.js in tests: plays a finished .saz back on its own clock
and, every 200 ms (5 Hz), seals one segNNNN.saz into DIR the way the FiddlerScript does, without
clearing anything:

  - every session that is new since the last segment, or whose state changed (in flight -> done);
    one still in flight is written as Fiddler would save it then: the request, an empty response
    until it begins, timers not set
  - every WebSocket that got messages since the last segment, with all its messages so far
  - a tick with nothing new writes no segment (--every-tick: write one anyway)
  - --full: every session in the list each tick, as a plain "save all" would
  - --keep REGEX: only the WebSocket sessions (101) to a host REGEX matches, as fdds_5hz.js's
    fddsKeep: the game's socket, not the hall's pages and assets

Each segment is written to a .tmp name and renamed, so a reader never sees half a file.  As Fiddler
does, the files of each archive are numbered from 1 (raw/001_c.txt ...): a session is known by the
SID in its _m.xml, not by its file number, which differs from one segment to the next.

    python3 fiddler_5hz.py ORIGINAL.saz DIR [--speed 1] [--full] [--every-tick]
"""
from __future__ import annotations

import argparse
import datetime as dt
import os
import re
import time
import zipfile

from saz import read_saz, ws_file_bytes

NEVER = "0001-01-01T00:00:00"


def when(s: str) -> float:
    if not s or s.startswith("0001-01-01"):
        return float("inf")
    if "." in s:
        head, rest = s.split(".", 1)
        frac = "".join(c for c in rest if c.isdigit())
        s = f"{head}.{frac[:6]}{rest[len(frac):]}"
    return dt.datetime.fromisoformat(s).timestamp()


def in_flight_meta(meta: bytes) -> bytes:
    return re.sub(rb'ClientDoneResponse="[^"]*"', b'ClientDoneResponse="' + NEVER.encode() + b'"', meta)


def main() -> None:
    ap = argparse.ArgumentParser()
    ap.add_argument("saz")
    ap.add_argument("dir")
    ap.add_argument("--speed", type=float, default=1.0)
    ap.add_argument("--hz", type=float, default=5.0)
    ap.add_argument("--full", action="store_true")
    ap.add_argument("--every-tick", action="store_true")
    ap.add_argument("--keep", default="", help="host regex: only WebSocket sessions to it")
    a = ap.parse_args()
    os.makedirs(a.dir, exist_ok=True)
    ss = read_saz(a.saz)
    if a.keep:
        keep = re.compile(a.keep, re.I)
        def host(x):
            return re.sub(rb"^\S+ (https?://)?", b"", x.request.split(b"\r\n", 1)[0]).split(b"/")[0].split(b":")[0].decode("latin1")
        ss = [x for x in ss if x.response.startswith(b"HTTP/1.1 101") and keep.search(host(x))]
    t0 = min(when(s.timer("ClientBeginRequest")) for s in ss)
    end = max(max([when(s.timer("ClientDoneResponse"))] + [when(m.done_read) for m in s.ws]) for s in ss) - t0
    saved: dict[int, tuple[str, int]] = {}      # sid -> (state, ws count) when last written
    tick, seg, wall0 = 0, 0, time.monotonic()
    while True:
        t = tick / a.hz
        while time.monotonic() - wall0 < t / a.speed:
            time.sleep(0.002)
        picked = []
        for s in ss:
            begin = when(s.timer("ClientBeginRequest")) - t0
            if begin > t:
                continue
            done = when(s.timer("ClientDoneResponse")) - t0 <= t
            msgs = [m for m in s.ws if when(m.done_read) - t0 <= t]
            state = "done" if done else "flight"
            if a.full or saved.get(s.sid) != (state, len(msgs)):
                picked.append((s, done, msgs))
                saved[s.sid] = (state, len(msgs))
        if picked or a.every_tick:
            seg += 1
            path = os.path.join(a.dir, f"seg{seg:06d}.saz")
            with zipfile.ZipFile(path + ".tmp", "w", zipfile.ZIP_DEFLATED) as z:
                z.writestr("[Content_Types].xml", '<?xml version="1.0" encoding="utf-8" ?><Types/>')
                width = max(3, len(str(len(picked))))
                for k, (s, done, msgs) in enumerate(picked, 1):   # Fiddler numbers each archive from 1
                    began = when(s.timer("ServerBeginResponse")) - t0 <= t
                    num = str(k).zfill(width)
                    z.writestr(f"raw/{num}_c.txt", s.request)
                    z.writestr(f"raw/{num}_s.txt", s.response if done or began else b"")
                    z.writestr(f"raw/{num}_m.xml", s.meta if done else in_flight_meta(s.meta))
                    if s.has_ws and msgs:
                        z.writestr(f"raw/{num}_w.txt", ws_file_bytes(msgs))
            os.replace(path + ".tmp", path)
        tick += 1
        if t > end + 0.5:
            break
    print(f"fiddler_5hz: {tick} ticks, {seg} segments", flush=True)


if __name__ == "__main__":
    main()
