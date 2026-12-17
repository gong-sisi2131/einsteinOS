#!/bin/bash
# measured on the DDS the programs link against (Fast-DDS 2.14 now, moonds later):
#  1. a reader that starts after everything was written still gets all of it (TRANSIENT_LOCAL),
#     samples of ~900 KB (Fiddler's biggest response here is 896 KB) included
#  2. a reader killed with -9 mid-stream: does the writer's write() wait on it?  KEEP_LAST vs KEEP_ALL
B=${B:-build}
export LD_LIBRARY_PATH=/opt/fdds/install/lib:${LD_LIBRARY_PATH:-}
echo "== 1. late reader, 50 samples of 900 KB, the reader starts after the last write"
$B/bench writer --size 900000 --count 50 --interval-ms 20 --linger-s 12 & W=$!
sleep 2.5; $B/bench reader --expect 50 --wait-s 8; kill $W 2>/dev/null; wait $W 2>/dev/null
for h in "" --keep-all; do
  echo "== 2. reader killed -9 at 2 s, writer ${h:-KEEP_LAST(1e6)}, 300 writes 20 ms apart"
  $B/bench writer $h --size 1000 --count 300 --interval-ms 20 & W=$!
  $B/bench reader --expect 1000000 --wait-s 30 >/dev/null & R=$!
  sleep 2; kill -9 $R; wait $W
done
