/- mjgolden: the data net/mjlayout's Go tests are held to, printed by the Lean specification —
   layouts over a grid of canvases, hand counts, melds, meld widths, titlebars and buttons; and the
   client's order and the advised card's place over generated hands. One case a line:
     layout <args> | k dispW dispH scale start overflow canOut | slot l t r b cx cy last;… | meld l r b;… | button name cx cy l r t b;…
     place <hand> | <drawn> <choice> | <order> | <index or -> | <melds> -/
import MjLayout
open MjLayout

def f (x : Float) : String := fmtF x 6

def layoutLine (w h : Float) (hand melds : Nat) (mw tb : Float) (mws : Array Float) (acts : List String) : String :=
  let L := handLayoutOf w h hand melds mw handMaxCountDef tb mws
  let c := L.canvas
  let slots := L.slots.toList.map (fun s => s!"{s.index} {f s.left} {f s.top} {f s.right} {f s.bottom} {f s.cx} {f s.cy} {s.isLastSeparate}")
  let ms := L.melds.toList.map (fun m => s!"{m.index} {f m.left} {f m.right} {f m.bottom}")
  let bs := (buttonLayoutOf w h acts tb).toList.map (fun b => s!"{b.name} {f b.cx} {f b.cy} {f b.left} {f b.right} {f b.top} {f b.bottom}")
  s!"layout {f w} {f h} {hand} {melds} {f mw} {f tb} {",".intercalate (mws.toList.map f)} {",".intercalate acts} | {f c.k} {f c.dispW} {f c.dispH} {f L.scale} {f L.handStartDX} {f L.overflow} {L.canOut} | {";".intercalate slots} | {";".intercalate ms} | {";".intercalate bs}"

def tiles : Array String := #["1m","2m","3m","4m","5m","6m","7m","8m","9m","1s","2s","3s","4s","5s","6s","7s","8s","9s",
  "1p","2p","3p","4p","5p","6p","7p","8p","9p","E","S","W","N","C","F","P"]

def main : IO Unit := do
  for (w, h) in [(1726.0, 971.0), (1728, 972), (1280, 720), (2000, 900), (1920, 1080), (2560, 1080),
                 (800, 600), (1727.5, 971.3)] do
    for hand in [0, 1, 2, 5, 8, 11, 13, 14, 17] do
      for melds in [0, 1, 2, 4] do
        for (mw, mws) in [(0.0, #[]), (193.0, #[]), (0.0, #[193.0, 184.0])] do
          for tb in [0.0, 85.0] do
            IO.println (layoutLine w h hand melds mw tb mws (if hand % 2 == 0 then ["guo", "peng"] else ["guo", "chi", "peng", "gang", "ting", "hu", "zimo"]))
  -- placements: a linear congruential generator, so the Go test needs no Lean
  let mut seed : Nat := 20261218
  let next := fun (s : Nat) => (s * 6364136223846793005 + 1442695040888963407) % (2 ^ 64)
  for _ in [0:3000] do
    seed := next seed
    let n := #[14, 13, 11, 10, 8, 7, 5, 4, 2, 1][(seed >>> 33) % 10]!
    let mut hand : List String := []
    for _ in [0:n] do
      seed := next seed
      hand := hand ++ [tiles[(seed >>> 33) % 34]!]
    seed := next seed
    let drawn := if n % 3 == 2 && (seed >>> 33) % 4 != 0 then hand.getLast! else "-"
    seed := next seed
    let choice := if (seed >>> 33) % 5 == 0 then tiles[(seed >>> 40) % 34]! else hand[((seed >>> 40) % n)]!
    let p := positionOf hand drawn choice none
    IO.println s!"place {" ".intercalate hand} | {drawn} {choice} | {" ".intercalate (p.order.map nameOf)} | {(p.index.map toString).getD "-"} | {p.melds}"
