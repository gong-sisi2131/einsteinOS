/- mj_layout's command line, as main.go's:
     mj_layout -w 1726 -h 971 -hand 13 -melds 0 -actions guo,peng
     mj_layout -w 1726 -h 971 -hand 11 -melds 1 -meld-width 193
     mj_layout -w 1726 -h 971 -hand 11 -melds 1 -overlay shot.png -titlebar 85 -out out.png -/
import MjLayout
open MjLayout

/-- Go's flag: -name value, -name=value, --name ... -/
def flagMap (args : List String) : Except String (List (String × String)) := do
  let rec go : List String → List (String × String) → Except String (List (String × String))
    | [], acc => .ok acc.reverse
    | a :: rest, acc =>
      if !a.startsWith "-" then .error s!"unexpected argument {a}" else
      let n := (a.dropWhile (· == '-'))
      match n.splitOn "=" with
      | [k, v] => go rest ((k, v) :: acc)
      | _ => match rest with
        | v :: rest' => go rest' ((n, v) :: acc)
        | [] => .error s!"flag needs an argument: -{n}"
  go args []

def get (m : List (String × String)) (k : String) : Option String := (m.reverse.find? (·.1 == k)).map (·.2)

def floatOf (m : List (String × String)) (k : String) (d : Float) : Except String Float :=
  match get m k with
  | none => .ok d
  | some v => match parseFloat? v with
    | some f => .ok f
    | none => .error s!"invalid value \"{v}\" for flag -{k}"

def natOf (m : List (String × String)) (k : String) (d : Nat) : Except String Nat :=
  match get m k with
  | none => .ok d
  | some v => match v.trim.toNat? with
    | some n => .ok n
    | none => .error s!"invalid value \"{v}\" for flag -{k}"

def main (args : List String) : IO UInt32 := do
  let parsed : Except String _ := do
    let m ← flagMap args
    let known := ["w", "h", "hand", "melds", "meld-width", "meld-widths", "titlebar", "actions", "overlay", "out"]
    for (k, _) in m do
      if !known.contains k then throw s!"flag provided but not defined: -{k}"
    let w ← floatOf m "w" 0
    let h ← floatOf m "h" 0
    let hand ← natOf m "hand" 13
    let melds ← natOf m "melds" 0
    let mwid ← floatOf m "meld-width" meldWidthGuess
    let tb ← floatOf m "titlebar" 0
    let acts := ((get m "actions").getD "").splitOn "," |>.map String.trim |>.filter (· != "")
    let mw := ((get m "meld-widths").getD "").splitOn "," |>.filterMap (fun p => parseFloat? p.trim) |>.toArray
    pure (w, h, hand, melds, mwid, tb, acts, mw, get m "overlay", (get m "out").getD "overlay.png")
  match parsed with
  | .error e => IO.eprintln e; return 2
  | .ok (w, h, hand, melds, mwid, tb, acts, mw, ov, out) =>
    if let some path := ov then
      try
        overlay path out hand melds mwid tb acts mw
        IO.println s!"saved {out}"
        return 0
      catch e =>
        IO.eprintln s!"错误: {e}"
        return 1
    if w ≤ 0 || h ≤ 0 then
      IO.eprintln "需要 -w 和 -h (画布像素宽高)"
      return 2
    let L := handLayoutOf w h hand melds mwid handMaxCountDef tb mw
    let c := L.canvas
    let policy := if c.widescreen then "FIXED_HEIGHT" else "FIXED_WIDTH"
    IO.println s!"k={fmtF c.k 4} 画布设计尺寸={fmtF c.dispW 1}x{fmtF c.dispH 1} 策略={policy} 手牌缩放={fmtF L.scale 2} 手牌起点x(设计)={fmtF L.handStartDX 1} 超出右边界={fmtF L.overflow 1} 可出牌={L.canOut}"
    for s in L.slots do
      let tag := if s.isLastSeparate then " <- 最后一张(单独放右,+32)" else ""
      IO.println s!"第{padLeft (toString s.index) 2}张 中心=({fmtF s.cx 1},{fmtF s.cy 1}) 框=({fmtF s.left 1},{fmtF s.top 1})-({fmtF s.right 1},{fmtF s.bottom 1}){tag}"
    for b in buttonLayoutOf w h acts tb do
      IO.println s!"按钮 {padRight b.name 4} 节点中心=({fmtF b.cx 1},{fmtF b.cy 1}) 大小={fmtF b.w 0}x{fmtF b.h 0}设计px"
    return 0
