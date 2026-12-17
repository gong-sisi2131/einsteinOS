#!/bin/bash
# the PC2 -> linux1 hop: Fiddler's records cross an ssh tunnel that drops.  tools/tunnel.py stands in
# for ssh -L; it is killed -9 twice mid-capture and started again (ssh reconnecting).
set -u
cd "$(dirname "$0")/.."
SAZ=${1:-/mnt/user-data/uploads/1215_majiang.saz}; SPEED=${SPEED:-10}; B=${B:-build}
export LD_LIBRARY_PATH=/opt/fdds/install/lib:${LD_LIBRARY_PATH:-}
W=/tmp/tunnel-fdds; rm -rf $W; mkdir -p $W/store
CAP=$(basename "$SAZ" .saz); ts() { date +%T.%3N; }
$B/fiddler_bridge --port 8855 2>$W/bridge.log & BR=$!
$B/fiddler_recorder $W/store --seg-sessions 200 2>$W/recorder.log & RC=$!
$B/fiddler_analyzer $W/an.jsonl 2>$W/analyzer.log & AN=$!
python3 tools/tunnel.py 8856 8855 & TU=$!
sleep 1.5
echo "$(ts) fiddler (replay) starts, through the tunnel"
python3 tools/replay_saz.py "$SAZ" --port 8856 --speed $SPEED 2>$W/replay.log & RP=$!
for drop in 4 9; do
  sleep $drop; echo "$(ts) tunnel dropped (kill -9), recorder has $(ls $W/store/$CAP/sessions | grep -c _m.xml) sessions"
  kill -9 $TU; sleep 3
  python3 tools/tunnel.py 8856 8855 & TU=$!; echo "$(ts) tunnel up again"
done
wait $RP; echo "$(ts) $(cat $W/replay.log)"
sleep 2; kill $AN $RC; wait $AN $RC 2>/dev/null; kill $BR $TU; wait $BR 2>/dev/null
$B/fiddler_recorder $W/store --export "$CAP" $W/export.saz
grep -E "resuming|stopping" $W/bridge.log
echo "--- check"; cd tools && python3 check_e2e.py "$SAZ" $W/store "$CAP" $W/an.jsonl $W/export.saz
