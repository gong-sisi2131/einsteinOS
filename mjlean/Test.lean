/- mj_layout/main_test.go in Lean, and the parts it does not cover: the client's order, the place of a
   card, formatting as Go's, and the PNG codec. `lake exe mjtest` — non-zero on a failure. -/
import MjLayout
open MjLayout

def near (a b tol : Float) : Bool := (a - b).abs ≤ tol

structure T where
  fails : Array String := #[]

abbrev TM := StateT T IO

def check (name : String) (ok : Bool) (msg : String := "") : TM Unit := do
  if !ok then modify fun t => { t with fails := t.fails.push s!"{name}: {msg}" }

-- 截图实测: 画布1726x971, 13张手牌, 第1张左缘约5px, 相邻牌间距约119px。
def testHandSlots13 : TM Unit := do
  let L := handLayoutOf 1726 971 13 0 meldWidthGuess 14 85 #[]
  check "HandSlots13 count" (L.slots.size == 13 && !L.canOut) s!"{L.slots.size} canOut={L.canOut}"
  check "HandSlots13 left" (near L.slots[0]!.left 2.7 0.2) (fmtF L.slots[0]!.left 2)
  check "HandSlots13 spacing" (near (L.slots[1]!.left - L.slots[0]!.left) 118.9 0.3) ""

-- 14张: 最后一张单独放右, 额外 +32*0.98*k。
def testDrawnTileOffset : TM Unit := do
  let L := handLayoutOf 1726 971 14 0 meldWidthGuess 14 0 #[]
  let gap := L.slots[13]!.left - L.slots[12]!.left
  let want := (cardSpace + takeOffset) * 0.98 * L.canvas.k
  check "DrawnTileOffset" (near gap want 0.01 && L.slots[13]!.isLastSeparate) s!"gap={fmtF gap 2} want={fmtF want 2}"

-- 每组宽度按源码规则: 193, 184, 179, 177。
def testMeldWidths : TM Unit := do
  for (j, w) in [(0, 193.0), (1, 184.0), (2, 179.0), (3, 177.0)] do
    check s!"MeldWidth {j}" (near (meldWidth j) w 0.001) (fmtF (meldWidth j) 1)

-- 两组副露+7张手牌: 手牌起点=2+193+10+184+26=415, 1728宽画布第1张左缘约560px。
def testTwoMelds : TM Unit := do
  let L := handLayoutOf 1728 972 7 2 meldWidthGuess 14 90 #[]
  check "TwoMelds start" (near L.handStartDX 415 0.001 && !L.canOut) (fmtF L.handStartDX 2)
  check "TwoMelds left" (near L.slots[0]!.left 560.2 0.5) (fmtF L.slots[0]!.left 1)

-- 碰1组后11张: 起点 = 2+193+26 = 221 设计像素。
def testAfterOnePeng : TM Unit := do
  let L := handLayoutOf 1726 971 11 1 meldWidthGuess 14 0 #[]
  check "AfterOnePeng" (near L.handStartDX 221 0.001 && L.canOut) (fmtF L.handStartDX 2)

-- 按钮: 过/碰节点中心, 与截图3换算一致。
def testButtons : TM Unit := do
  let b := buttonLayoutOf 1726 971 ["peng", "guo"] 85
  check "Buttons order" (b.size == 2 && b[0]!.name == "guo" && b[1]!.name == "peng") ""
  check "Buttons cx" (near b[0]!.cx 1426.0 0.2 && near b[1]!.cx 1219.0 0.2) s!"{fmtF b[0]!.cx 1} {fmtF b[1]!.cx 1}"

-- 宽屏(>1.85)改用 FIXED_HEIGHT。
def testWidescreen : TM Unit := do
  let c := Canvas.mk' 2000 900
  check "Widescreen" (c.widescreen && near c.k 1.25 1e-9) (fmtF c.k 3)

-- the client's order: by card value, the drawn card kept last; classify for laizi and ding que
def testSort : TM Unit := do
  let deal := ["P", "1m", "E", "9s", "6m", "C", "5p", "9m", "1p", "W", "2p", "F", "9p"].filterMap cardValue
  let o := sortDataByChair deal.toArray 0
  check "Sort deal" ((o.toList.map nameOf) == ["1m", "6m", "9m", "9s", "1p", "2p", "5p", "9p", "E", "W", "C", "F", "P"]) (toString (o.toList.map nameOf))
  let o := sortDataByChair #[0x21, 0x05, 0x31, 0x03] 1
  check "Sort keeps last" (o == #[0x05, 0x21, 0x31, 0x03]) (toString o)
  check "Sort laizi first" (sortDataByChair #[0x05, 0x21, 0x03] 0 [0x21] == #[0x21, 0x03, 0x05]) ""
  check "Sort dingque last" (sortDataByChair #[0x13, 0x05, 0x21, 0x02] 0 [] (some 0) == #[0x13, 0x21, 0x02, 0x05]) ""

-- the place of a card: the drawn one last, its slot the layout's
def testPosition : TM Unit := do
  let hand := ["1m", "6m", "9m", "9s", "1p", "2p", "5p", "9p", "E", "W", "C", "F", "P", "8s"]
  let p := positionOf hand "8s" "9s" (some (1726, 971, 85))
  check "Position 9s" (p.index == some 4 && p.melds == 0) s!"{p.index}"
  let L := handLayoutOf 1726 971 14 0 meldWidthGuess 14 85 #[]
  check "Position slot" ((p.slot.map (·.cx)) == some L.slots[3]!.cx) ""
  check "Position drawn last" ((positionOf hand "8s" "8s" none).index == some 14) ""
  check "Position after pong" ((positionOf ["E", "1m", "2m", "3m", "4m", "5m", "6m", "7m", "8m", "9m", "W"] "-" "W" none).melds == 1) ""
  check "Position not held" ((positionOf hand "8s" "3m" none).index == none) ""
  -- after a pong, nothing drawn: the whole hand in the client's order (12/18 e2e: W was put 11th)
  let pong := ["2p", "2p", "5p", "6s", "9p", "9s", "C", "E", "F", "P", "W"]
  check "Position after pong order" ((positionOf pong "-" "W" none).index == some 8) s!"{(positionOf pong "-" "W" none).index}"

-- formatting as Go's %.Nf: exact binary value, half to even
def testFormat : TM Unit := do
  for (x, p, s) in [(560.25, 1, "560.2"), (0.15, 1, "0.1"), (2.5, 0, "2"), (3.5, 0, "4"), (-0.04, 1, "-0.0"),
                    (1.3487, 4, "1.3487"), (0.0, 2, "0.00"), (1219.0, 1, "1219.0"), (0.125, 2, "0.12")] do
    check s!"fmtF {s}" (fmtF x p == s) (fmtF x p)
  check "parse" (parseFloat? "1.5e2" == some 150.0 && parseFloat? "-.5" == some (-0.5) && parseFloat? "x" == none) ""

-- the PNG codec: an image written and read back is the same; a stored block's checksums right
def testPng : TM Unit := do
  let w := 37; let h := 11
  let mut px := ByteArray.empty
  for i in [0:w * h * 4] do
    px := px.push ((i * 7 + i / 5) % 256).toUInt8
  let img : Png.Image := { w, h, px }
  match Png.decode (Png.encode img) with
  | .ok back => check "png roundtrip" (back.w == w && back.h == h && back.px.toList == px.toList) ""
  | .error e => check "png roundtrip" false e
  check "crc32" (Png.crc32 "IEND".toUTF8 == 0xAE426082) ""
  check "adler32" (Png.adler32 "Wikipedia".toUTF8 == 0x11E60398) ""

def main : IO UInt32 := do
  let (_, t) ← (do
      testHandSlots13; testDrawnTileOffset; testMeldWidths; testTwoMelds; testAfterOnePeng
      testButtons; testWidescreen; testSort; testPosition; testFormat; testPng : TM Unit).run {}
  for f in t.fails do IO.eprintln s!"FAIL {f}"
  if t.fails.isEmpty then IO.println "ok mjlean" ; return 0 else return 1
