/- Where the advised card is on the screen: its place from the left in the client's order of the hand
   (sortDataByChair), and its slot (handLayoutOf). A hand that can play (count % 3 == 2) keeps its last
   card — the one drawn — last and unsorted (onBusinessNotSortLastCardCountByHandCount: 1); after a
   pong nothing is drawn and the hand's last card is its highest, so the whole hand is in order; its melds
   are (14 - count) / 3, a hand offered a discard's (13 - count) / 3.
   The theorems at the end are the specification net/mjlayout is held to. -/
import MjLayout.Basic
import MjLayout.Sort
namespace MjLayout

/-- the hand as the client shows it, card values left to right: the drawn card last when the hand can
    play and holds it, the rest — or the whole hand — in the client's order -/
def orderOf (vals : List Nat) (drawn : Option Nat) : List Nat :=
  match drawn with
  | some d => if vals.length % 3 == 2 && vals.contains d then sortDataByChair (vals.erase d ++ [d]) 1
              else sortDataByChair vals 0
  | none => sortDataByChair vals 0

/-- the 1-based place from the left of the first card c -/
def placeOf (order : List Nat) (c : Nat) : Option Nat :=
  (order.findIdx? (· == c)).map (· + 1)

def meldsOf (n : Nat) : Nat := if n % 3 == 2 then (14 - min n 14) / 3 else (13 - min n 13) / 3

structure Position where
  order : List Nat        -- the hand as the client shows it, card values, left to right
  index : Option Nat      -- 1-based place of the choice from the left
  melds : Nat
  slot : Option Slot

def nameOf (v : Nat) : String :=
  match v with
  | 0x31 => "E" | 0x32 => "S" | 0x33 => "W" | 0x34 => "N" | 0x35 => "C" | 0x36 => "F" | 0x37 => "P"
  | _ => toString (v % 16) ++ (if v < 0x10 then "m" else if v < 0x20 then "s" else "p")

/-- hand: the cards held (the drawn one among them), drawn: the one drawn or "-", choice: the card to play -/
def positionOf (hand : List String) (drawn choice : String) (canvas : Option (Float × Float × Float)) : Position :=
  let vals := hand.filterMap cardValue
  let order := orderOf vals (cardValue drawn)
  let melds := meldsOf vals.length
  let index := (cardValue choice).bind (placeOf order)
  let slot := match canvas, index with
    | some (w, h, tb), some i => (handLayoutOf w h vals.length melds meldWidthGuess handMaxCountDef tb #[]).slots[i - 1]?
    | _, _ => none
  { order, index, melds, slot }

-- ---------- the specification, proved ----------

/-- the order is the hand -/
theorem orderOf_perm (vals : List Nat) (d : Option Nat) : (orderOf vals d).Perm vals := by
  unfold orderOf
  cases d with
  | none => exact sortDataByChair_perm _ _ _ _
  | some d =>
    simp only
    split
    · rename_i h
      have hm : d ∈ vals := by simp at h; exact h.2
      have h1 := sortDataByChair_perm (vals.erase d ++ [d]) 1 [] none
      exact h1.trans ((List.perm_append_comm).trans (List.perm_cons_erase hm).symm)
    · exact sortDataByChair_perm _ _ _ _

/-- a hand that can play and holds the drawn card shows it last -/
theorem orderOf_drawnLast (vals : List Nat) (d : Nat) (h : vals.length % 3 = 2) (hm : d ∈ vals) :
    (orderOf vals (some d)).getLast? = some d := by
  have hc : (vals.length % 3 == 2 && vals.contains d) = true := by simp [h, hm]
  simp only [orderOf, hc, if_true, sortDataByChair]
  simp

/-- the place found is the card's -/
theorem placeOf_sound (order : List Nat) (c i : Nat) (h : placeOf order c = some i) :
    ∃ hi : i - 1 < order.length, order[i - 1] = c := by
  unfold placeOf at h
  cases hf : order.findIdx? (· == c) with
  | none => simp [hf] at h
  | some j =>
    simp [hf] at h
    subst h
    have ⟨hj, hp, _⟩ := List.findIdx?_eq_some_iff_getElem.mp hf
    exact ⟨by simpa using hj, by simpa using hp⟩

/-- …and it is the first of its kind from the left -/
theorem placeOf_first (order : List Nat) (c i : Nat) (h : placeOf order c = some i) :
    ∀ j (hj : j < i - 1), order[j]'(by
      have ⟨hi, _⟩ := placeOf_sound order c i h; omega) ≠ c := by
  unfold placeOf at h
  cases hf : order.findIdx? (· == c) with
  | none => simp [hf] at h
  | some k =>
    simp [hf] at h
    subst h
    have ⟨_, _, hmin⟩ := List.findIdx?_eq_some_iff_getElem.mp hf
    intro j hj
    have := hmin j (by simpa using hj)
    simpa using this

end MjLayout
