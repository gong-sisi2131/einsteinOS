"""linux1: the segments PC1 pushed to GitHub (send_segments.ps1 -GitRepo) handed to the bridge.

Fetches the repository again and again; each new <capture>/seg<N>.saz in it is copied, once, into
STAGE/<capture>/, from where tools/send_segments.py sends it to fiddler_bridge as on the tunnel
(acked, resumed after a drop).  Which files are copied is kept in STAGE/.relayed, so a restart
copies nothing twice.  The repository is private: the clone URL carries the token.

    python3 git_relay.py URL CLONE_DIR STAGE_DIR [--branch main] [--every 0.3]
    python3 send_segments.py STAGE_DIR --port 8855
"""
from __future__ import annotations

import argparse
import os
import re
import shutil
import subprocess
import sys
import time

SEG = re.compile(r"^seg\d+\.saz$")


def git(clone: str, *a: str) -> str:
    r = subprocess.run(["git", "-C", clone, *a], capture_output=True, text=True)
    if r.returncode != 0:
        raise RuntimeError(f"git {' '.join(a)}: {r.stderr.strip()}")
    return r.stdout


def main() -> None:
    ap = argparse.ArgumentParser()
    ap.add_argument("url")
    ap.add_argument("clone")
    ap.add_argument("stage")
    ap.add_argument("--branch", default="main")
    ap.add_argument("--every", type=float, default=0.3, help="seconds between fetches")
    ap.add_argument("--until-idle", type=float, default=0, help="exit after this many seconds with nothing new")
    a = ap.parse_args()
    if not os.path.isdir(os.path.join(a.clone, ".git")):
        subprocess.run(["git", "clone", "-q", "--branch", a.branch, a.url, a.clone], check=True)
    os.makedirs(a.stage, exist_ok=True)
    state = os.path.join(a.stage, ".relayed")
    done = set(open(state).read().split()) if os.path.exists(state) else set()
    head, fetches, copied, last_new = "", 0, 0, time.monotonic()
    print(f"git_relay: {a.url.split('@')[-1]} ({a.branch}) -> {a.stage}", flush=True)
    while True:
        try:
            git(a.clone, "fetch", "-q", "origin", a.branch)
            fetches += 1
            h = git(a.clone, "rev-parse", f"origin/{a.branch}").strip()
            if h != head:
                git(a.clone, "reset", "-q", "--hard", f"origin/{a.branch}")
                head = h
                new = []
                for cap in sorted(os.listdir(a.clone)):
                    d = os.path.join(a.clone, cap)
                    if cap.startswith(".") or not os.path.isdir(d):
                        continue
                    for n in sorted(os.listdir(d)):
                        key = f"{cap}/{n}"
                        if SEG.match(n) and key not in done:
                            os.makedirs(os.path.join(a.stage, cap), exist_ok=True)
                            tmp = os.path.join(a.stage, cap, n + ".tmp")
                            shutil.copyfile(os.path.join(d, n), tmp)
                            os.replace(tmp, os.path.join(a.stage, cap, n))   # whole, for the sender
                            new.append(key)
                if new:
                    done.update(new)
                    with open(state, "a") as f:
                        f.write("".join(k + "\n" for k in new))
                    copied += len(new)
                    last_new = time.monotonic()
        except (RuntimeError, OSError) as e:
            print(f"git_relay: {e}; again", file=sys.stderr, flush=True)
            time.sleep(2)
        if a.until_idle and time.monotonic() - last_new > a.until_idle:
            break
        time.sleep(a.every)
    print(f"git_relay: {copied} segments relayed in {fetches} fetches", flush=True)


if __name__ == "__main__":
    main()
