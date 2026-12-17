# fiddler_dds

Fiddler's capture as two DDS topics, so saving and reading run as separate processes at once,
without clearing Fiddler or cutting a WebSocket.  C++ against the Fast-DDS 2.14 API (what moonds
ports); readers relink against moonds once it provides it.

    Fiddler (FiddlerScript) --TCP, seq/ack/resume--> [ssh -L] --> fiddler_bridge --DDS--> fiddler_recorder
                                                                                    \--> fiddler_analyzer

    cmake -S . -B build -DCMAKE_PREFIX_PATH=<Fast-DDS install> && cmake --build build -j8
    export LD_LIBRARY_PATH=<Fast-DDS install>/lib FIDDLER_DDS_DOMAIN=42
    build/fiddler_bridge --port 8855 &
    build/fiddler_recorder STORE &          # STORE/<capture>/sessions, STORE/<capture>/saz/*.saz; one per STORE (STORE.lock)
    build/fiddler_analyzer OUT.jsonl &      # one decoded message per line; one per OUT (OUT.jsonl.lock)
    build/fiddler_recorder STORE --export CAPTURE OUT.saz
    build/fiddler_tap [--bodies] > records        # one more reader: the topics as records on stdout,
                                                  # for einsteinOS (branch einsteinos-fiddler, net/nnmj)

Fiddler side, saving at 5 Hz without clearing (what runs on PC1):

    fiddler/fdds_5hz.js          FiddlerScript: every 200 ms seals Captures\fdds\<capture>\segNNNNNN.saz
                                 (sessions new or changed since the last one, each moving WebSocket whole)
    fiddler/send_segments.ps1    sends each sealed segment as a 'Z' record, acked, resumed after a drop,
                                 then moves it to sent\
    fiddler_bridge               unzips each segment; writes a session once it is finished, and only
                                 the WebSocket message IDs it has not written yet

The game itself (南宁麻将 on the jiaxiangxm WebSocket): docs/nnmj_protocol.md; tools/nnmj.py decodes
a capture into one event per message (deal, draw, discard, claim, meld, settlement) and --check replays
the hand against the settlement; tests/golden/1215_majiang.events.jsonl is what it gives for the
reference capture (the capture itself holds login tokens and stays out of the repo).

Tests (tools/replay_saz.py plays Fiddler from a .saz):
  tests/seg5hz.sh  5 Hz segments (tools/fiddler_5hz.py) through a tunnel that drops twice; analyzer
                   late and slow; recorder and analyzer killed -9.  SENDER=ps1: PC1's PowerShell
                   sender.  FULL=1: every session in every segment.  No argument: a synthetic capture
  tests/stall.sh   late reader gets history; a reader killed -9 does not hold the writer
  tests/e2e.sh     slow, late analyzer; recorder and analyzer each killed -9 mid-capture
  tests/tunnel.sh  the link to the bridge dropped twice mid-capture
