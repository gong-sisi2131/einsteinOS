/- printf-style formatting the CLI needs, as Go's fmt prints it: %.Nf, %2d, %-4s; and %g parsing. -/
namespace MjLayout

def padLeft (s : String) (w : Nat) (c : Char := ' ') : String :=
  String.mk (List.replicate (w - s.length) c) ++ s

def padRight (s : String) (w : Nat) : String :=
  s ++ String.mk (List.replicate (w - s.length) ' ')

/-- %.pf as Go prints it: the double's exact binary value (from its bits) rounded to p decimals,
    half to even on an exact tie (560.25 -> 560.2, 0.15 -> 0.1: 0.15 is 0.1499… in binary); a negative
    value keeps its sign ("-0.0") -/
def fmtF (x : Float) (p : Nat) : String :=
  let bitsV := x.toBits
  let neg := bitsV >>> 63 == 1
  let e := ((bitsV >>> 52) &&& 0x7FF).toNat
  let frac := (bitsV &&& 0xFFFFFFFFFFFFF).toNat
  -- |x| = m * 2^ex exactly
  let (m, ex) : Nat × Int := if e == 0 then (frac, -1074) else (frac + 2 ^ 52, (e : Int) - 1075)
  let n : Nat :=
    if ex ≥ 0 then m * 2 ^ ex.toNat * 10 ^ p
    else
      let num := m * 10 ^ p
      let den := 2 ^ (-ex).toNat
      let q := num / den
      let r := num % den
      if 2 * r > den then q + 1 else if 2 * r == den then (if q % 2 == 1 then q + 1 else q) else q
  let ip := n / 10 ^ p
  let fp := n % 10 ^ p
  let s := toString ip ++ (if p > 0 then "." ++ padLeft (toString fp) p '0' else "")
  if neg then "-" ++ s else s

/-- a decimal number as %g reads it: [+-]digits[.digits][e[+-]digits] -/
def parseFloat? (s : String) : Option Float := Id.run do
  let cs := s.trim.toList
  if cs.isEmpty then return none
  let (neg, cs) := match cs with
    | '-' :: r => (true, r)
    | '+' :: r => (false, r)
    | r => (false, r)
  let ip := cs.takeWhile Char.isDigit
  let cs := cs.drop ip.length
  let (fp, cs) := match cs with
    | '.' :: r => (r.takeWhile Char.isDigit, r.dropWhile Char.isDigit)
    | r => ([], r)
  if ip.isEmpty && fp.isEmpty then return none
  let (ex, ok) : Int × Bool := match cs with
    | [] => (0, true)
    | e :: r =>
      if e == 'e' || e == 'E' then
        let (en, r) := match r with
          | '-' :: q => (true, q)
          | '+' :: q => (false, q)
          | q => (false, q)
        if r.isEmpty || !r.all Char.isDigit then (0, false)
        else
          let v : Int := (String.mk r).toNat!
          (if en then -v else v, true)
      else (0, false)
  if !ok then return none
  let digits := String.mk (ip ++ fp)
  let m := (if digits.isEmpty then 0 else digits.toNat!).toFloat
  let e10 : Int := ex - fp.length
  let v := if e10 ≥ 0 then m * (10 : Float) ^ e10.toNat.toFloat else m / (10 : Float) ^ (-e10).toNat.toFloat
  return some (if neg then -v else v)

end MjLayout
