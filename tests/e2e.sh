#!/bin/bash
# end to end on Fast-DDS: fiddler_bridge, fiddler_recorder and fiddler_analyzer as separate processes;
# tools/replay_saz.py plays Fiddler.  The analyzer starts late and is slow (WORK ms a message); the
# recorder and the analyzer are each killed -9 once mid-capture and started again.
set -u
cd "$(dirname "$0")/.."
SAZ=${1:-/mnt/user-data/uploads/1215_majiang.saz}; SPEED=${SPEED:-10}; WORK=${WORK:-120}; B=${B:-build}
export LD_LIBRARY_PATH=/opt/fdds/install/lib:${LD_LIBRARY_PATH:-}
W=/tmp/e2e-fdds; rm -rf $W; mkdir -p $W/store
CAP=$(basename "$SAZ" .saz); ts() { date +%T.%3N; }
WANT=$(cd tools && python3 -c "
from saz import read_saz; from wsproto import Assembler, decode_frame
n=0
for s in read_saz('$SAZ'):
    a=Assembler()
    for m in s.ws: n += a.feed(m.outbound, decode_frame(m.raw)) is not None
print(n)")
$B/fiddler_bridge --port 8855 2>$W/bridge.log & BR=$!
$B/fiddler_recorder $W/store --seg-sessions 200 2>$W/recorder1.log & RC=$!
sleep 1.5
echo "$(ts) fiddler (replay) starts"; python3 tools/replay_saz.py "$SAZ" --speed $SPEED 2>$W/replay.log & RP=$!
sleep 3; echo "$(ts) analyzer starts late, ${WORK} ms per message"
$B/fiddler_analyzer $W/an.jsonl --work-ms $WORK 2>$W/analyzer1.log & AN=$!
sleep 5; echo "$(ts) kill -9 recorder ($(ls $W/store/$CAP/sessions | grep -c _m.xml) sessions stored)"; kill -9 $RC
sleep 2; echo "$(ts) recorder starts again"; $B/fiddler_recorder $W/store --seg-sessions 200 2>$W/recorder2.log & RC=$!
sleep 2; echo "$(ts) kill -9 analyzer ($(wc -l < $W/an.jsonl) messages done)"; kill -9 $AN
sleep 2; echo "$(ts) analyzer starts again"; $B/fiddler_analyzer $W/an.jsonl --work-ms $WORK 2>$W/analyzer2.log & AN=$!
wait $RP; echo "$(ts) fiddler (replay) done: $(cat $W/replay.log)"
echo "$(ts) the analyzer has $(wc -l < $W/an.jsonl) of $WANT messages at that moment"
for i in $(seq 1 900); do [ "$(wc -l < $W/an.jsonl)" -ge "$WANT" ] && break; sleep 0.2; done
echo "$(ts) analyzer caught up: $(wc -l < $W/an.jsonl) lines"
kill $AN $RC; wait $AN $RC 2>/dev/null; kill $BR; wait $BR 2>/dev/null
$B/fiddler_recorder $W/store --export "$CAP" $W/export.saz
echo "--- logs"; for f in bridge recorder1 recorder2 analyzer1 analyzer2; do tail -n 1 $W/$f.log; done
grep "took" $W/bridge.log | head -3
echo "--- check"; cd tools && python3 check_e2e.py "$SAZ" $W/store "$CAP" $W/an.jsonl $W/export.saz
