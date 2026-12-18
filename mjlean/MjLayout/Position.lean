/- Where the advised tile is on the screen: its place from the left in the client's order of the hand
   (sortDataByChair), and its slot (handLayoutOf). A hand that can play (count % 3 == 2) keeps its last
   card — the one drawn — last and unsorted (onBusinessNotSortLastCardCountByHandCount: 1); after a
   pong nothing is drawn and the hand's last card is its highest, so the whole hand is in order; its melds
   are (14 - count) / 3, a hand offered a discard's (13 - count) / 3. -/
import MjLayout.Basic
import MjLayout.Sort
namespace MjLayout

structure Position where
  order : Array Nat        -- the hand as the client shows it, card values, left to right
  index : Option Nat       -- 1-based place of the choice from the left
  melds : Nat
  slot : Option Slot

def nameOf (v : Nat) : String :=
  match v with
  | 0x31 => "E" | 0x32 => "S" | 0x33 => "W" | 0x34 => "N" | 0x35 => "C" | 0x36 => "F" | 0x37 => "P"
  | _ => toString (v % 16) ++ (if v < 0x10 then "m" else if v < 0x20 then "s" else "p")

/-- hand: the cards held (the drawn one among them), drawn: the one drawn or "-", choice: the card to play -/
def positionOf (hand : List String) (drawn choice : String) (canvas : Option (Float × Float × Float)) : Position := Id.run do
  let vals := hand.filterMap cardValue
  let n := vals.length
  let canOut := n % 3 == 2
  -- the drawn card last, as the client puts it; the others in its order
  let (rest, last) : List Nat × List Nat :=
    match (if canOut then cardValue drawn else none) with
    | some d =>
      if vals.contains d then (vals.erase d, [d]) else (vals.dropLast, vals.getLast?.toList)
    | none => (vals, [])  -- nothing drawn (after a pong): the client shows the whole hand sorted
  let order := sortDataByChair (rest ++ last).toArray last.length
  let melds := if canOut then (14 - min n 14) / 3 else (13 - min n 13) / 3
  let index := (cardValue choice).bind (fun c => (order.findIdx? (· == c)).map (· + 1))
  let slot := match canvas, index with
    | some (w, h, tb), some i => (handLayoutOf w h n melds meldWidthGuess handMaxCountDef tb #[]).slots[i - 1]?
    | _, _ => none
  return { order, index, melds, slot }

end MjLayout
