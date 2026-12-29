#!/bin/bash
# Fiddler saving a sealed .saz segment at 5 Hz without clearing (tools/fiddler_5hz.py plays what
# fiddler/fdds_5hz.js does), the sender pushing each through a tunnel that drops twice, the bridge
# writing only what is new to DDS; the analyzer late and slow; recorder and analyzer each kill -9'd
# once.  Checked against the original .saz: every session byte for byte, every message once.
#
#   tests/seg5hz.sh [ORIGINAL.saz]      no argument: a synthetic capture (tools/make_test_saz.py)
#   FULL=1 tests/seg5hz.sh              every session in every segment ("save all" at 5 Hz)
#   TRATE=8000 tests/seg5hz.sh          a tunnel of 8 kB/s each way (12/17 PC2: 0.3 MB in 38 s)
#   SENDER=ps1 tests/seg5hz.sh          PC1's fiddler/send_segments.ps1 instead of the Python sender
#   KEEP='^dif\d*\.jiaxiang(xm|game)\.com$' WATCH=... tests/seg5hz.sh CAPTURE.saz
#                                       Fiddler seals only the game's socket (fdds_5hz.js fddsKeep):
#                                       checked by einsteinOS's events alone, the store holding no more
set -u
cd "$(dirname "$0")/.."
SPEED=${SPEED:-2}; WORK=${WORK:-60}; B=${B:-build}; PORT=${PORT:-8855}; TPORT=$((PORT + 1))
python3 -c "import socket,sys; s=socket.socket(); s.bind(('127.0.0.1',$PORT)); s.close()" 2>/dev/null || {
  echo "port $PORT is taken (a bridge left from an earlier run?): stop it first"; exit 2; }
W=/tmp/seg5hz-fdds; rm -rf $W; mkdir -p $W/store $W/captures
SAZ=${1:-$W/test.saz}; [ -f "$SAZ" ] || python3 tools/make_test_saz.py "$SAZ" --seconds ${SECONDS_:-40}
CAP=fiddler-$(date +%Y%m%d-%H%M%S); ts() { date +%T.%3N; }
WANT=$(cd tools && python3 count_ws.py "$SAZ")
$B/fiddler_bridge --port $PORT 2>$W/bridge.log & BR=$!
$B/fiddler_recorder $W/store --seg-sessions 200 2>$W/recorder1.log & RC=$!
python3 tools/tunnel.py $TPORT $PORT ${TRATE:-} & TU=$!
sleep 1.5
echo "$(ts) fiddler starts sealing a segment every 200 ms (speed ${SPEED}x)"
python3 tools/fiddler_5hz.py "$SAZ" $W/captures/$CAP --speed $SPEED ${FULL:+--full} ${KEEP:+--keep "$KEEP"} >$W/fiddler.log 2>&1 & FD=$!
if [ "${SENDER:-py}" = ps1 ]; then   # PC1's own sender, under PowerShell
  ${PWSH:-pwsh} -NoLogo -NoProfile -File fiddler/send_segments.ps1 -Root $W/captures -BridgeHost 127.0.0.1 -Port $TPORT -UntilIdle 3 -Hold 2 >$W/send.log 2>&1 & SD=$!
else
  python3 tools/send_segments.py $W/captures --port $TPORT --until-idle 3 --hold 2 >$W/send.log 2>&1 & SD=$!
fi
sleep 2; echo "$(ts) analyzer starts late, ${WORK} ms per message"
if [ -n "${WATCH:-}" ]; then   # einsteinOS's reader (cmd/fiddlerwatch) through fiddler_tap, also late
  echo "$(ts) einsteinOS fiddlerwatch starts late, through $B/fiddler_tap"
  $WATCH -tap $B/fiddler_tap -events >$W/watch.jsonl 2>$W/watch.log & WA=$!
fi
$B/fiddler_analyzer $W/an.jsonl --work-ms $WORK 2>$W/analyzer1.log & AN=$!
sleep 2; echo "$(ts) tunnel dropped (kill -9)"; kill -9 $TU; sleep 2
python3 tools/tunnel.py $TPORT $PORT ${TRATE:-} & TU=$!; echo "$(ts) tunnel up again"
sleep 2; echo "$(ts) kill -9 recorder ($(ls $W/store/$CAP/sessions 2>/dev/null | grep -c _m.xml) sessions stored)"; kill -9 $RC
sleep 1; $B/fiddler_recorder $W/store --seg-sessions 200 2>$W/recorder2.log & RC=$!; echo "$(ts) recorder starts again"
sleep 2; echo "$(ts) kill -9 analyzer ($(wc -l < $W/an.jsonl) messages done)"; kill -9 $AN
sleep 1; $B/fiddler_analyzer $W/an.jsonl --work-ms $WORK 2>$W/analyzer2.log & AN=$!; echo "$(ts) analyzer starts again"
sleep 2; echo "$(ts) tunnel dropped again"; kill -9 $TU; sleep 3
python3 tools/tunnel.py $TPORT $PORT ${TRATE:-} & TU=$!; echo "$(ts) tunnel up again"
wait $FD; echo "$(ts) $(tail -1 $W/fiddler.log); $(ls $W/captures/$CAP/*.saz 2>/dev/null | wc -l) still waiting to be sent"
wait $SD; echo "$(ts) $(tail -1 $W/send.log)"
echo "$(ts) the analyzer has $(wc -l < $W/an.jsonl) of $WANT messages at that moment"
for i in $(seq 1 1500); do [ "$(wc -l < $W/an.jsonl)" -ge "$WANT" ] && break; sleep 0.2; done
echo "$(ts) analyzer caught up: $(wc -l < $W/an.jsonl) lines"
sleep 1; [ -n "${WATCH:-}" ] && { kill $WA; wait $WA 2>/dev/null; }
kill $AN $RC; wait $AN $RC 2>/dev/null; kill $BR $TU; wait $BR 2>/dev/null
$B/fiddler_recorder $W/store --export "$CAP" $W/export.saz
echo "--- segments: $(ls $W/captures/$CAP/sent | wc -l) sent, $(du -sh $W/captures/$CAP/sent | cut -f1) on PC1's disk"
echo "--- logs"; tail -n 1 $W/bridge.log; grep -E "resuming|passed over;|took" $W/bridge.log | head -6
for f in recorder1 recorder2 analyzer1 analyzer2; do tail -n 1 $W/$f.log; done
echo "--- check"; cd tools
if [ -n "${KEEP:-}" ]; then RC_=0; echo "only the game's socket sealed: $(grep -o '[0-9.]* MB in' $W/bridge.log | tail -1) through the tunnel"
else python3 check_e2e.py "$SAZ" $W/store "$CAP" $W/an.jsonl $W/export.saz; RC_=$?; fi
if [ -n "${WATCH:-}" ]; then
  python3 - "$SAZ" $W/watch.jsonl <<'PY' || RC_=1
import json, sys
from nnmj import events_of_saz, check
want = [{k: v for k, v in e.items()} for e in events_of_saz(sys.argv[1])]
got = [json.loads(l) for l in open(sys.argv[2])]
ticks = [e.pop("tick", None) for e in got]          # the kernel's 5 Hz frame each event came in
norm = lambda es: sorted(json.dumps(e, sort_keys=True, ensure_ascii=False) for e in es)
same = norm(got) == norm(json.loads(json.dumps(want)))
ordered = all(a <= b for a, b in zip(ticks, ticks[1:]))
print(f"einsteinOS fdds device: {len(got)} events through DDS in {len(set(ticks))} frames of the kernel's 5 Hz clock "
      f"(ticks {min(ticks)}..{max(ticks)}), {len(want)} decoded from the capture; same: {same}; "
      f"frames in order: {ordered}; replay check: {check(got) or 'PASS'}")
sys.exit(0 if same and ordered and not check(got) else 1)
PY
fi
exit $RC_
