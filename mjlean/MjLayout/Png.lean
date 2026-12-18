/- PNG read and write for the overlay mode (Go's image/png in mj_layout/main.go):
   zlib inflate (stored, fixed and dynamic Huffman blocks), the five PNG filters, 8-bit gray, RGB,
   gray+alpha, RGBA and palette images read to RGBA; RGBA written as 8-bit RGBA, zlib stored blocks. -/
namespace MjLayout.Png

/-- an RGBA image, 4 bytes a pixel, rows top to bottom -/
structure Image where
  w : Nat
  h : Nat
  px : ByteArray

-- ---------- inflate (RFC 1950/1951), as zlib's puff.c ----------

structure Bits where
  data : ByteArray
  pos : Nat := 0     -- byte
  bit : Nat := 0     -- bit within the byte, LSB first

abbrev InfM := StateT Bits (Except String)

def needBit : InfM Nat := do
  let s ← get
  if s.pos ≥ s.data.size then throw "inflate: out of input"
  let b := ((s.data.get! s.pos).toNat >>> s.bit) &&& 1
  if s.bit == 7 then set { s with pos := s.pos + 1, bit := 0 } else set { s with bit := s.bit + 1 }
  return b

def bits (n : Nat) : InfM Nat := do
  let mut v := 0
  for i in [0:n] do
    let b ← needBit
    v := v ||| (b <<< i)
  return v

/-- canonical Huffman code: count of codes of each length, symbols in canonical order -/
structure Huff where
  count : Array Nat   -- index 0..15
  symbol : Array Nat

def mkHuff (lengths : Array Nat) : Huff := Id.run do
  let mut count := Array.mkArray 16 0
  for l in lengths do
    count := count.set! l (count[l]! + 1)
  let mut offs := Array.mkArray 16 0
  for len in [1:15] do
    offs := offs.set! (len + 1) (offs[len]! + count[len]!)
  let mut symbol := Array.mkArray lengths.size 0
  for sym in [0:lengths.size] do
    let l := lengths[sym]!
    if l != 0 then
      symbol := symbol.set! offs[l]! sym
      offs := offs.set! l (offs[l]! + 1)
  return { count, symbol }

def decodeSym (h : Huff) : InfM Nat := do
  let mut code := 0
  let mut first := 0
  let mut index := 0
  for len in [1:16] do
    code := code ||| (← needBit)
    let cnt := h.count[len]!
    if code < first + cnt then
      return h.symbol[index + (code - first)]!
    index := index + cnt
    first := (first + cnt) <<< 1
    code := code <<< 1
  throw "inflate: bad code"

def lbase : Array Nat := #[3, 4, 5, 6, 7, 8, 9, 10, 11, 13, 15, 17, 19, 23, 27, 31, 35, 43, 51, 59, 67, 83, 99, 115, 131, 163, 195, 227, 258]
def lext : Array Nat := #[0, 0, 0, 0, 0, 0, 0, 0, 1, 1, 1, 1, 2, 2, 2, 2, 3, 3, 3, 3, 4, 4, 4, 4, 5, 5, 5, 5, 0]
def dbase : Array Nat := #[1, 2, 3, 4, 5, 7, 9, 13, 17, 25, 33, 49, 65, 97, 129, 193, 257, 385, 513, 769, 1025, 1537, 2049, 3073, 4097, 6145, 8193, 12289, 16385, 24577]
def dext : Array Nat := #[0, 0, 0, 0, 1, 1, 2, 2, 3, 3, 4, 4, 5, 5, 6, 6, 7, 7, 8, 8, 9, 9, 10, 10, 11, 11, 12, 12, 13, 13]

partial def codes (lc dc : Huff) (out : ByteArray) : InfM ByteArray := do
  let sym ← decodeSym lc
  if sym < 256 then
    codes lc dc (out.push sym.toUInt8)
  else if sym == 256 then
    return out
  else
    let si := sym - 257
    if si ≥ 29 then throw "inflate: bad length symbol"
    let len := lbase[si]! + (← bits lext[si]!)
    let ds ← decodeSym dc
    if ds ≥ 30 then throw "inflate: bad distance symbol"
    let dist := dbase[ds]! + (← bits dext[ds]!)
    if dist > out.size then throw "inflate: distance too far back"
    let mut o := out
    for _ in [0:len] do
      o := o.push (o.get! (o.size - dist))
    codes lc dc o

def fixedHuffs : Huff × Huff :=
  let l := (Array.mkArray 144 8) ++ (Array.mkArray 112 9) ++ (Array.mkArray 24 7) ++ (Array.mkArray 8 8)
  (mkHuff l, mkHuff (Array.mkArray 30 5))

def clOrder : Array Nat := #[16, 17, 18, 0, 8, 7, 9, 6, 10, 5, 11, 4, 12, 3, 13, 2, 14, 1, 15]

def dynamicHuffs : InfM (Huff × Huff) := do
  let nlen := (← bits 5) + 257
  let ndist := (← bits 5) + 1
  let ncode := (← bits 4) + 4
  let mut cl := Array.mkArray 19 0
  for i in [0:ncode] do
    cl := cl.set! clOrder[i]! (← bits 3)
  let ch := mkHuff cl
  let mut lens : Array Nat := #[]
  while lens.size < nlen + ndist do
    let sym ← decodeSym ch
    if sym < 16 then
      lens := lens.push sym
    else
      let (v, n) ← if sym == 16 then do
          if lens.isEmpty then throw "inflate: repeat with no length"
          pure (lens[lens.size - 1]!, 3 + (← bits 2))
        else if sym == 17 then pure (0, 3 + (← bits 3))
        else pure (0, 11 + (← bits 7))
      for _ in [0:n] do
        lens := lens.push v
  return (mkHuff (lens.extract 0 nlen), mkHuff (lens.extract nlen (nlen + ndist)))

partial def blocks (out : ByteArray) : InfM ByteArray := do
  let last ← needBit
  let typ ← bits 2
  let out ← match typ with
    | 0 => do
      let s ← get
      let p := if s.bit == 0 then s.pos else s.pos + 1
      if p + 4 > s.data.size then throw "inflate: stored header"
      let len := (s.data.get! p).toNat ||| ((s.data.get! (p + 1)).toNat <<< 8)
      if p + 4 + len > s.data.size then throw "inflate: stored block"
      set { s with pos := p + 4 + len, bit := 0 }
      pure (out ++ s.data.extract (p + 4) (p + 4 + len))
    | 1 => let (l, d) := fixedHuffs; codes l d out
    | 2 => do let (l, d) ← dynamicHuffs; codes l d out
    | _ => throw "inflate: bad block type"
  if last == 1 then return out else blocks out

/-- a zlib stream's data -/
def zlibInflate (z : ByteArray) : Except String ByteArray :=
  if z.size < 2 then .error "zlib: short" else
  (blocks ByteArray.empty).run' { data := z, pos := 2 }

-- ---------- checksums ----------

def crcTable : Array UInt32 := Id.run do
  let mut t : Array UInt32 := #[]
  for n in [0:256] do
    let mut c : UInt32 := n.toUInt32
    for _ in [0:8] do
      c := if c &&& 1 == 1 then (0xEDB88320 : UInt32) ^^^ (c >>> 1) else c >>> 1
    t := t.push c
  return t

def crc32 (bs : ByteArray) : UInt32 := Id.run do
  let mut c : UInt32 := 0xFFFFFFFF
  for b in bs do
    c := crcTable[((c ^^^ b.toUInt32) &&& 0xFF).toNat]! ^^^ (c >>> 8)
  return c ^^^ 0xFFFFFFFF

def adler32 (bs : ByteArray) : UInt32 := Id.run do
  let mut a : UInt32 := 1
  let mut b : UInt32 := 0
  for x in bs do
    a := (a + x.toUInt32) % 65521
    b := (b + a) % 65521
  return (b <<< 16) ||| a

-- ---------- PNG ----------

def be32 (bs : ByteArray) (i : Nat) : Nat :=
  ((bs.get! i).toNat <<< 24) ||| ((bs.get! (i+1)).toNat <<< 16) ||| ((bs.get! (i+2)).toNat <<< 8) ||| (bs.get! (i+3)).toNat

def u32be (v : UInt32) : ByteArray :=
  ⟨#[(v >>> 24).toUInt8, (v >>> 16).toUInt8, (v >>> 8).toUInt8, v.toUInt8]⟩

def signature : ByteArray := ⟨#[137, 80, 78, 71, 13, 10, 26, 10]⟩

def paeth (a b c : Nat) : Nat :=
  let p : Int := a + b - c
  let pa := (p - a).natAbs
  let pb := (p - b).natAbs
  let pc := (p - c).natAbs
  if pa ≤ pb && pa ≤ pc then a else if pb ≤ pc then b else c

/-- a PNG file read to RGBA: 8-bit gray (0), RGB (2), palette (3), gray+alpha (4), RGBA (6), not interlaced -/
def decode (file : ByteArray) : Except String Image := do
  if file.size < 8 || (file.extract 0 8).toList != signature.toList then throw "png: not a PNG file"
  let mut p := 8
  let mut w := 0
  let mut h := 0
  let mut depth := 0
  let mut ctype := 0
  let mut interlace := 0
  let mut idat := ByteArray.empty
  let mut plte := ByteArray.empty
  let mut trns := ByteArray.empty
  while p + 8 ≤ file.size do
    let len := be32 file p
    let typ := String.mk ((file.extract (p + 4) (p + 8)).toList.map (fun b => Char.ofNat b.toNat))
    let data := file.extract (p + 8) (p + 8 + len)
    if typ == "IHDR" then
      w := be32 data 0; h := be32 data 4
      depth := (data.get! 8).toNat; ctype := (data.get! 9).toNat; interlace := (data.get! 12).toNat
    else if typ == "PLTE" then plte := data
    else if typ == "tRNS" then trns := data
    else if typ == "IDAT" then idat := idat ++ data
    else if typ == "IEND" then break
    p := p + 12 + len
  if depth != 8 then throw s!"png: bit depth {depth} not read (8 only)"
  if interlace != 0 then throw "png: interlaced images not read"
  let ch ← match ctype with
    | 0 => pure 1 | 2 => pure 3 | 3 => pure 1 | 4 => pure 2 | 6 => pure 4
    | c => throw s!"png: color type {c} not read"
  let raw ← zlibInflate idat
  let stride := w * ch
  if raw.size < h * (stride + 1) then throw "png: short image data"
  let mut cur := ByteArray.mk (Array.mkArray (h * stride) 0)
  for y in [0:h] do
    let f := (raw.get! (y * (stride + 1))).toNat
    let base := y * (stride + 1) + 1
    for x in [0:stride] do
      let r := (raw.get! (base + x)).toNat
      let a := if x ≥ ch then (cur.get! (y * stride + x - ch)).toNat else 0
      let b := if y > 0 then (cur.get! ((y - 1) * stride + x)).toNat else 0
      let c := if x ≥ ch && y > 0 then (cur.get! ((y - 1) * stride + x - ch)).toNat else 0
      let v := match f with
        | 1 => r + a
        | 2 => r + b
        | 3 => r + (a + b) / 2
        | 4 => r + paeth a b c
        | _ => r
      cur := cur.set! (y * stride + x) (v % 256).toUInt8
  let mut px := ByteArray.mk (Array.mkArray (w * h * 4) 0)
  for i in [0:w * h] do
    let (r, g, b, a) : UInt8 × UInt8 × UInt8 × UInt8 := match ch with
      | 1 =>
        if ctype == 3 then
          let k := (cur.get! i).toNat
          (plte.get! (3 * k), plte.get! (3 * k + 1), plte.get! (3 * k + 2), if k < trns.size then trns.get! k else 255)
        else let v := cur.get! i; (v, v, v, 255)
      | 2 => let v := cur.get! (2 * i); (v, v, v, cur.get! (2 * i + 1))
      | 3 => (cur.get! (3 * i), cur.get! (3 * i + 1), cur.get! (3 * i + 2), 255)
      | _ => (cur.get! (4 * i), cur.get! (4 * i + 1), cur.get! (4 * i + 2), cur.get! (4 * i + 3))
    px := ((px.set! (4 * i) r).set! (4 * i + 1) g).set! (4 * i + 2) b |>.set! (4 * i + 3) a
  return { w, h, px }

def chunk (typ : String) (data : ByteArray) : ByteArray :=
  let t := ByteArray.mk (typ.toList.map (fun c => c.toNat.toUInt8)).toArray
  u32be data.size.toUInt32 ++ t ++ data ++ u32be (crc32 (t ++ data))

/-- an RGBA image as a PNG file: 8-bit RGBA, filter 0, zlib stored blocks -/
def encode (img : Image) : ByteArray := Id.run do
  let stride := img.w * 4
  let mut raw := ByteArray.empty
  for y in [0:img.h] do
    raw := raw.push 0
    raw := raw ++ img.px.extract (y * stride) ((y + 1) * stride)
  let mut z : ByteArray := ⟨#[0x78, 0x01]⟩
  let mut i := 0
  while i < raw.size || (raw.size == 0 && i == 0) do
    let n := min 65535 (raw.size - i)
    let last := i + n ≥ raw.size
    z := z.push (if last then 1 else 0)
    z := z.push (n % 256).toUInt8 |>.push (n / 256).toUInt8
    z := z.push ((65535 - n) % 256).toUInt8 |>.push ((65535 - n) / 256).toUInt8
    z := z ++ raw.extract i (i + n)
    i := i + n
    if raw.size == 0 then break
  z := z ++ u32be (adler32 raw)
  let ihdr := u32be img.w.toUInt32 ++ u32be img.h.toUInt32 ++ ⟨#[8, 6, 0, 0, 0]⟩
  return signature ++ chunk "IHDR" ihdr ++ chunk "IDAT" z ++ chunk "IEND" ByteArray.empty

end MjLayout.Png
