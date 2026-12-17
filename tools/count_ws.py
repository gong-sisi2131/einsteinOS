"""How many WebSocket messages a capture holds; with KEEP (a host regex) set, only those of the
WebSocket sessions to a host it matches — what Fiddler seals with fdds_5hz.js's fddsKeep."""
import os
import re
import sys

from saz import read_saz
from wsproto import Assembler, decode_frame

keep = os.environ.get("KEEP")
n = 0
for s in read_saz(sys.argv[1]):
    host = re.sub(rb"^\S+ (https?://)?", b"", s.request.split(b"\r\n", 1)[0]).split(b"/")[0].split(b":")[0].decode("latin1")
    if keep and not (s.response.startswith(b"HTTP/1.1 101") and re.search(keep, host, re.I)):
        continue
    a = Assembler()
    for m in s.ws:
        n += a.feed(m.outbound, decode_frame(m.raw)) is not None
print(n)
