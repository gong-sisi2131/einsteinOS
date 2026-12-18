/- The client's order of a hand (games/mj_common/game.js, SortHandData._sortDataByChair):
     a = t.splice(t.length - a, a), ArrayEx.sort(t);
     0 < laizis.length && ArrayEx.classify(t, e => isValueExist(laizis, e));
     dingQue != None && ArrayEx.classify(t, e => getDingQueByCardNumber(e) != dingQue);
     0 < a.length && ArrayEx.addObjects(t, a)
   — the last `a` cards (the one drawn, when the hand can play) kept last and unsorted, the rest by card
   value: 万 1-9 (0x01-0x09) < 条 (0x11-0x19) < 筒 (0x21-0x29) < 东南西北中发白 (0x31-0x37), as the
   saz analysis shows the deal "1万 6万 9万 9条 1筒 2筒 5筒 9筒 东 西 中 发 白".
   ArrayEx is not in the archive: classify is taken as the stable partition that puts the cards the
   predicate holds for first. -/
namespace MjLayout

/-- a card's value from its name in net/nnmj: 1m-9m 万, 1s-9s 条, 1p-9p 筒, E S W N C F P -/
def cardValue (t : String) : Option Nat :=
  match t with
  | "E" => some 0x31 | "S" => some 0x32 | "W" => some 0x33 | "N" => some 0x34
  | "C" => some 0x35 | "F" => some 0x36 | "P" => some 0x37
  | _ =>
    if t.length != 2 then none else
    let d := t.get 0
    let s := t.get ⟨1⟩
    if d < '1' || d > '9' then none else
    let n := d.toNat - '0'.toNat
    match s with
    | 'm' => some n | 's' => some (0x10 + n) | 'p' => some (0x20 + n) | _ => none

/-- getDingQueByCardNumber: 0 万, 1 条, 2 筒; none for 字 -/
def dingQueOf (v : Nat) : Option Nat :=
  if v ≥ 0x01 && v ≤ 0x09 then some 0
  else if v ≥ 0x11 && v ≤ 0x19 then some 1
  else if v ≥ 0x21 && v ≤ 0x29 then some 2
  else none

/-- ArrayEx.classify, as a stable partition: the cards p holds for, then the others -/
def classify (t : Array Nat) (p : Nat → Bool) : Array Nat :=
  t.filter p ++ t.filter (fun x => !p x)

/-- _sortDataByChair: notSortLast the cards kept last and unsorted -/
def sortDataByChair (t : Array Nat) (notSortLast : Nat) (laizis : List Nat := []) (dingQue : Option Nat := none) : Array Nat :=
  let a := min notSortLast t.size
  let keep := t.extract (t.size - a) t.size
  let body := (t.extract 0 (t.size - a)).qsort (· < ·)
  let body := if laizis.isEmpty then body else classify body (fun x => laizis.contains x)
  let body := match dingQue with
    | some q => classify body (fun x => dingQueOf x != some q)
    | none => body
  body ++ keep

end MjLayout
