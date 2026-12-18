/- mjpos: where the advised card is — its place from the left in the client's order, and its slot's
   centre on a canvas when one is given:
     mjpos -hand "1m 2m 6m 3p 8s 9s N P …" -drawn 8s -choice N [-w 1726 -h 971 -titlebar 85]
   prints: 从左数第5张 中心=(612.3,894.0)   (or 从左数第5张 without a canvas; 不在手牌 when the card is not held) -/
import MjLayout
open MjLayout

def main (args : List String) : IO UInt32 := do
  let rec kv : List String → List (String × String) → List (String × String)
    | k :: v :: r, acc => kv r ((k.dropWhile (· == '-'), v) :: acc)
    | _, acc => acc
  let m := kv args []
  let get := fun k => (m.find? (·.1 == k)).map (·.2)
  let hand := ((get "hand").getD "").splitOn " " |>.map String.trim |>.filter (· != "")
  let drawn := (get "drawn").getD "-"
  let some choice := get "choice" | IO.eprintln "usage: mjpos -hand \"<cards>\" -drawn <card|-> -choice <card> [-w W -h H -titlebar T]"; return 2
  let canvas := match (get "w").bind parseFloat?, (get "h").bind parseFloat? with
    | some w, some h => some (w, h, ((get "titlebar").bind parseFloat?).getD 0)
    | _, _ => none
  let p := positionOf hand drawn choice canvas
  match p.index with
  | none => IO.println "不在手牌"
  | some i =>
    match p.slot with
    | some s => IO.println s!"从左数第{i}张 中心=({fmtF s.cx 1},{fmtF s.cy 1})"
    | none => IO.println s!"从左数第{i}张"
  return 0
