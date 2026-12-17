# 南宁麻将 (nnmj) on the jiaxiangxm game WebSocket

Read from one capture, `1215_majiang.saz` (12/17 12:31:59–12:35:40, 694 sessions): one ranked
hand of 南宁麻将 (`rank_name nnmj_pw`, season S15) played in WeChat's mini-game, four seats, this
player in seat 1.  Decoder: `tools/nnmj.py`; expected events: `tests/golden/1215_majiang.events.jsonl`
(seats only, no user ids, no tokens).  `python3 tools/nnmj.py X.saz --check` replays the hand and
holds it to the settlement: every seat's tile count, this seat's tiles one by one, the sequence
numbers without a gap, the claims against the settled melds.  On this capture: PASS, and all 69
tiles in play (53 dealt, 16 drawn) are accounted for, none more than four times.

What is read here is marked **seen**; what is a guess is marked **guess**.

## Where it runs

| | |
|---|---|
| game socket | `wss://dif2009.jiaxiangxm.com/<path>`, binary frames; sid 79 (the hand), sid 824 (back in the hall afterwards) |
| hall / shop / config | HTTPS POST `bdjnrkq.`, `qezx45.`, `anhvcpo.jiaxiangxm.com` (JSON); assets `ffintpz.jiaxiangxm.com/release/dir/...` |
| not the game | `chat.chatway.app` socket.io (a support chat widget), 335 CONNECTs to `121.12.126.123:443` not decrypted |

## Envelope (every binary message) — seen, 240 of 240 messages agree

| bytes | |
|---|---|
| 0–1 | u16 LE length of the whole message (always equal to it) |
| 2–3 | u16 command |
| 4 | 0; on the encrypted login, a key index (47, 59) |
| 5 | flags: 0x40 always, 0x08 body is zlib, 0x02 body is encrypted (8509 login only), 0x80 routed |
| 6 | 0 |
| 7 | header length: 8, or 24 |
| 8–23 (24-byte header) | S→C: u32 node, i32 table (−2 in the hall), u32 user id, u32 game id (0x270a in the hand, 0x16 in the hall); C→S: u32 table, 0, u32 user id, u32 game id |

Command 0xFFFF is the heartbeat, every 5 s: C→S u32 tick (ms) + u32 last round trip (ms); S→C echoes the tick.

## Tiles — seen (codes), guess (names)

One byte: 0x01–0x09, 0x11–0x19, 0x21–0x29 three suits, 0x31–0x37 honours; 0xFF a tile not shown
to this player.  The same 34 codes name the client's `card_<n>.mp3` voice files (1–9, 17–25, 33–41,
49–55).  Which suit is 万/条/筒 and the honour order (东南西北中发白 for 0x31–0x37) is the usual
convention of such servers, not read from the capture; the decoder prints them as m/s/p and E S W N C F P.

## The hand (game id 0x270a, 24-byte header)

| cmd | dir | body | |
|---|---|---|---|
| 4105 | S→C | u32 user id, u8 1 sitting / 0 left | one per player, each followed by 33 |
| 33 | S→C | u16 seat | the seat of the player just named: seats 0–3 |
| 4250 | S→C | `gstart` | |
| 34 | S→C | u32 (1), 14-byte hand slot (13 tiles, 0-padded), … | this player's deal — seen |
| 32, 500 | C→S | empty | client ready — guess |
| 6 / 7 / 8 | S→C n / C→S n / S→C 4 bytes | sync rounds (n = 1 at the deal, 2 mid-hand); 8: a byte per seat | meaning — guess |
| 36 | S→C | u16 seq, u8 seat, 0, tile (0xFF for another seat), u16 options | draw — seen |
| 37 | C→S | u16 seq of my draw, tile, 0 | my discard — seen |
| 38 | S→C | u16 seq, u8 seat, 0, tile, 0, u8 n, n × 5-byte offer | discard; the offers are claims this player may make (0x1E…: pong) — seen |
| 39 | C→S | u16 seq, u16 kind (0x1E pong), u8 1 | my claim — seen |
| 40 | S→C | u16 seq, u8 seat, u8 2, 4 bytes, u8 meld index, 21-byte meld | a claim made — seen |
| 62 | S→C | 0xFF | after each of my discards and after the deal — guess: my turn is over |
| 35 | S→C, zlib, 660 bytes | settlement — below | seen |
| 108, 4020, 4021, 4068, 4098, 8068, 8231, 8272, 8393 | S→C | results and player records after the hand | partly read |
| 4104 | S→C | u32 user id | a player left the table |
| 31 | S→C | empty | the table is closed — guess |

The dealer is the seat whose discard comes first with no draw before it (seat 0 here).  Every
draw, discard and claim takes the next seq: 2, 3, … 40 here, no gap.

Meld (21 bytes): u8 kind (0x1E pong), 7 × 0, u16 seat it was taken from, u16 tile, 3 tiles as the
client lays them out — 0xFF where the taken tile goes (left, across, right of the taker), 5 × 0.

### Settlement (cmd 35)

| offset | |
|---|---|
| 0 | i64 × 4: each seat's change in coins (here 0, −7 380 000, +7 380 000, 0) |
| 65 + 8·seat | i32: each seat's score before the cap (−750 000 / +750 000) |
| 112–119 | a flag per seat — guess |
| 120 + 14·seat | each seat's tiles left in hand (the winner's with the winning tile: 14 here) |
| 176 + 84·seat + 21·k | the seat's melds, up to four, 21 bytes each |
| 523 | u8 n; 557: n tiles (10 here) — guess: 码/birds turned over |
| 597 + 8·seat | i32: half of the score at 65 — meaning a guess |

This hand: seat 2 won on this player's discard (seq 40, 9s) with seven pairs, one of them the same
pair twice (2m2m 3m3m 3m3m 4m4m 7m7m 4s4s 9s9s); this seat paid 7 380 000, its whole stack (4098
before 7 380 000, after 0), seat 2 got the same.

## Not read yet

- 8509 (login) is encrypted; 8518 / 8211 / 8400 / 8558 / 8272 / 4081 are hall and room config.
- Chow and kong, self-drawn wins, draws with options (36's last two bytes were always 0 here),
  and the offers' bytes past the kind: one capture holds only pongs and one win on a discard.
