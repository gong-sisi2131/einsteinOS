/- The client's order of a hand (games/mj_common/game.js, SortHandData._sortDataByChair):
     a = t.splice(t.length - a, a), ArrayEx.sort(t);
     0 < laizis.length && ArrayEx.classify(t, e => isValueExist(laizis, e));
     dingQue != None && ArrayEx.classify(t, e => getDingQueByCardNumber(e) != dingQue);
     0 < a.length && ArrayEx.addObjects(t, a)
   — the last `a` cards (the one drawn, when the hand can play) kept last and unsorted, the rest by card
   value: 万 1-9 (0x01-0x09) < 条 (0x11-0x19) < 筒 (0x21-0x29) < 东南西北中发白 (0x31-0x37), as the
   saz analysis shows the deal "1万 6万 9万 9条 1筒 2筒 5筒 9筒 东 西 中 发 白".
   ArrayEx is not in the archive: classify is taken as the stable partition that puts the cards the
   predicate holds for first.

   This file is the specification the Go code (net/mjlayout) is held to: the theorems at its end state
   what the order is — a permutation of the hand, its last `a` cards untouched at its end, the rest in
   ascending card value when there is no laizi and no ding que — and they are proved, not tested. -/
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
def classify (t : List Nat) (p : Nat → Bool) : List Nat :=
  t.filter p ++ t.filter (fun x => !p x)

/-- ArrayEx.sort: ascending card value -/
def byValue (a b : Nat) : Bool := decide (a ≤ b)

/-- the sorted part: by value, then laizi first, then the ding que suit last -/
def sortBody (t : List Nat) (laizis : List Nat) (dingQue : Option Nat) : List Nat :=
  let b := t.mergeSort byValue
  let b := if laizis.isEmpty then b else classify b (fun x => laizis.contains x)
  match dingQue with
  | some q => classify b (fun x => dingQueOf x != some q)
  | none => b

/-- _sortDataByChair: notSortLast the cards kept last and unsorted -/
def sortDataByChair (t : List Nat) (notSortLast : Nat) (laizis : List Nat := []) (dingQue : Option Nat := none) : List Nat :=
  sortBody (t.take (t.length - notSortLast)) laizis dingQue ++ t.drop (t.length - notSortLast)

-- ---------- the specification, proved ----------

theorem classify_perm (t : List Nat) (p : Nat → Bool) : (classify t p).Perm t :=
  List.filter_append_perm p t

theorem sortBody_perm (t laizis : List Nat) (q : Option Nat) : (sortBody t laizis q).Perm t := by
  have h1 : (t.mergeSort byValue).Perm t := List.mergeSort_perm t byValue
  have h2 : (if laizis.isEmpty then t.mergeSort byValue
             else classify (t.mergeSort byValue) (fun x => laizis.contains x)).Perm t := by
    split
    · exact h1
    · exact (classify_perm _ _).trans h1
  unfold sortBody
  cases q with
  | none => exact h2
  | some q => exact (classify_perm _ _).trans h2

/-- the order is the hand, every card and no other -/
theorem sortDataByChair_perm (t : List Nat) (a : Nat) (laizis : List Nat) (q : Option Nat) :
    (sortDataByChair t a laizis q).Perm t := by
  unfold sortDataByChair
  have h := (sortBody_perm (t.take (t.length - a)) laizis q).append (List.Perm.refl (t.drop (t.length - a)))
  rw [List.take_append_drop] at h
  exact h

theorem sortDataByChair_length (t : List Nat) (a : Nat) (laizis : List Nat) (q : Option Nat) :
    (sortDataByChair t a laizis q).length = t.length :=
  (sortDataByChair_perm t a laizis q).length_eq

/-- the last a cards (the one drawn) stay at the end, untouched -/
theorem sortDataByChair_keepsLast (t : List Nat) (a : Nat) (laizis : List Nat) (q : Option Nat) :
    ∃ body, sortDataByChair t a laizis q = body ++ t.drop (t.length - a) :=
  ⟨_, rfl⟩

/-- with no laizi and no ding que the rest is in ascending card value -/
theorem sortBody_sorted (t : List Nat) : (sortBody t [] none).Pairwise (fun a b => a ≤ b) := by
  have h := List.sorted_mergeSort (le := byValue)
    (fun a b c hab hbc => by simp [byValue] at *; omega)
    (fun a b => by simp [byValue]; omega) t
  simp [sortBody, byValue] at *
  exact h

/-- …and the sorted part is as long as the hand less the cards kept last -/
theorem sortBody_length (t : List Nat) : (sortBody t [] none).length = t.length := by
  simp [sortBody, List.length_mergeSort]

end MjLayout
