"""Did everything Fiddler captured arrive, once, intact?

    python3 check_e2e.py ORIGINAL.saz STORE CAPTURE ANALYZER.jsonl EXPORT.saz
"""
from __future__ import annotations

import collections
import json
import os
import re
import sys
import zipfile

from saz import read_saz, ws_file_bytes
from wsproto import Assembler, decode_frame

orig_path, store, cap, ajson, export = sys.argv[1:6]
orig = {s.sid: s for s in read_saz(orig_path)}
fails: list[str] = []


def check(ok: bool, what: str) -> None:
    if not ok:
        fails.append(what)


# 1. the exported .saz: every session byte for byte, nothing more
exp = {s.sid: s for s in read_saz(export)}
check(set(exp) == set(orig), f"export sessions: {len(exp)} vs {len(orig)} in the original")
for sid, o in orig.items():
    e = exp.get(sid)
    if not e:
        continue
    check(e.request == o.request, f"sid {sid}: _c.txt differs")
    check(e.response == o.response, f"sid {sid}: _s.txt differs")
    check(e.meta == o.meta, f"sid {sid}: _m.xml differs")
    if o.has_ws:
        check(ws_file_bytes(e.ws) == ws_file_bytes(o.ws), f"sid {sid}: _w.txt differs")
print(f"export: {len(exp)} sessions, {sum(len(s.ws) for s in exp.values())} ws messages; "
      f"byte-identical to the original: {not fails}")

# 2. the live segments: each a whole zip; together every session at least once
segdir = os.path.join(store, cap, "saz")
seen: set[int] = set()
ws_in_seg = collections.Counter()
for name in sorted(os.listdir(segdir)):
    with zipfile.ZipFile(os.path.join(segdir, name)) as z:
        check(z.testzip() is None, f"{name}: a damaged entry")
    for s in read_saz(os.path.join(segdir, name)):
        seen.add(s.sid)
        o = orig[s.sid]
        # a WebSocket goes in as it stood: at its handshake, before Fiddler finished it at the close
        early = o.has_ws and s.meta == re.sub(rb'ClientDoneResponse="[^"]*"', b'ClientDoneResponse="0001-01-01T00:00:00"', o.meta)
        check(s.request == o.request and s.response == o.response and (s.meta == o.meta or early),
              f"{name}: sid {s.sid} differs from the original")
        if s.has_ws:
            ws_in_seg[s.sid] += 1
            ids = [m.id for m in s.ws]
            check(ids == sorted(set(ids)), f"{name}: sid {s.sid} ws ids out of order or repeated")
            byid = {m.id: m for m in o.ws}
            check(all(m.raw == byid[m.id].raw for m in s.ws), f"{name}: sid {s.sid} a frame differs")
check(seen == set(orig), f"segments hold {len(seen)} of {len(orig)} sessions")
print(f"live segments: {len(os.listdir(segdir))} .saz, {len(seen)} sessions, ws connections in them: {dict(ws_in_seg)}")

# 3. the analyzer: every message of every connection, once
want = {}
for sid, o in orig.items():
    a = Assembler()
    for m in o.ws:
        if a.feed(m.outbound, decode_frame(m.raw)):
            want[(sid, m.id)] = True
got = collections.Counter()
games = collections.Counter()
for line in open(ajson):
    r = json.loads(line)
    got[(r["sid"], r["id"])] += 1
    if "game" in r:
        games["zlib" if r["game"].get("zlib") else "plain"] += 1
        check("zlib_error" not in r["game"], f"analyzer: sid {r['sid']} id {r['id']} did not inflate")
dups = {k: v for k, v in got.items() if v > 1}
check(not dups, f"analyzer: {len(dups)} messages written more than once, e.g. {list(dups)[:3]}")
check(set(got) == set(want), f"analyzer: {len(set(got))} messages, {len(want)} expected; "
      f"missing {sorted(set(want) - set(got))[:5]}")
print(f"analyzer: {sum(got.values())} lines, {len(set(got))} distinct messages of {len(want)}; "
      f"game envelopes {dict(games)}")

print("PASS" if not fails else "FAIL:\n  " + "\n  ".join(fails[:20]))
sys.exit(1 if fails else 0)
