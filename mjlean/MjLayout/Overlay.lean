/- 叠加到截图 (仅用于校准): main.go's drawRect, drawDot, overlay -/
import MjLayout.Basic
import MjLayout.Png
namespace MjLayout
open Png

def setPx (img : Image) (x y : Int) (c : UInt8 × UInt8 × UInt8 × UInt8) : Image :=
  if x < 0 || y < 0 || x ≥ img.w || y ≥ img.h then img else
  let i := 4 * (y.toNat * img.w + x.toNat)
  let (r, g, b, a) := c
  { img with px := ((img.px.set! i r).set! (i + 1) g).set! (i + 2) b |>.set! (i + 3) a }

/-- Go's math.Round to an int: half away from zero -/
def roundI (x : Float) : Int :=
  let r := x.abs.round.toUInt64.toNat
  if x < 0 then -(r : Int) else r

/-- Go's int(x): toward zero -/
def truncI (x : Float) : Int :=
  let r := x.abs.floor.toUInt64.toNat
  if x < 0 then -(r : Int) else r

def drawRect (img : Image) (x0 y0 x1 y1 : Float) (col : UInt8 × UInt8 × UInt8 × UInt8) (thick : Nat) : Image := Id.run do
  let ix0 := roundI x0; let iy0 := roundI y0; let ix1 := roundI x1; let iy1 := roundI y1
  let mut im := img
  for t in [0:thick] do
    let mut x := ix0
    while x ≤ ix1 do
      im := setPx im x (iy0 + t) col
      im := setPx im x (iy1 - t) col
      x := x + 1
    let mut y := iy0
    while y ≤ iy1 do
      im := setPx im (ix0 + t) y col
      im := setPx im (ix1 - t) y col
      y := y + 1
  return im

def drawDot (img : Image) (cx cy : Float) (r : Int) (col : UInt8 × UInt8 × UInt8 × UInt8) : Image := Id.run do
  let mut im := img
  let mut dy := -r
  while dy ≤ r do
    let mut dx := -r
    while dx ≤ r do
      if dx * dx + dy * dy ≤ r * r then
        im := setPx im (truncI cx + dx) (truncI cy + dy) col
      dx := dx + 1
    dy := dy + 1
  return im

def red : UInt8 × UInt8 × UInt8 × UInt8 := (255, 0, 0, 255)
def blue : UInt8 × UInt8 × UInt8 × UInt8 := (0, 120, 255, 255)
def orange : UInt8 × UInt8 × UInt8 × UInt8 := (255, 160, 0, 255)
def yellow : UInt8 × UInt8 × UInt8 × UInt8 := (255, 255, 0, 255)

/-- the slots, melds and buttons drawn on a screenshot, its canvas the image less the titlebar -/
def overlayImage (src : Image) (hand melds : Nat) (meldWidth' titlebar : Float) (actions : List String)
    (mw : Array Float) : Image := Id.run do
  let W := src.w.toFloat
  let H := src.h.toFloat
  let L := handLayoutOf W (H - titlebar) hand melds meldWidth' handMaxCountDef titlebar mw
  let mut img := src
  for s in L.slots do
    img := drawRect img s.left s.top s.right s.bottom (if s.isLastSeparate then blue else red) 3
  for m in L.melds do
    img := drawRect img m.left (m.bottom - 3) m.right m.bottom orange 2
  for b in buttonLayoutOf W (H - titlebar) actions titlebar do
    img := drawRect img b.left b.top b.right b.bottom yellow 3
    img := drawDot img b.cx b.cy 4 yellow
  return img

def overlay (path out : String) (hand melds : Nat) (meldWidth' titlebar : Float) (actions : List String)
    (mw : Array Float) : IO Unit := do
  let src ← match Png.decode (← IO.FS.readBinFile path) with
    | .ok i => pure i
    | .error e => throw (IO.userError e)
  IO.FS.writeBinFile out (Png.encode (overlayImage src hand melds meldWidth' titlebar actions mw))

end MjLayout
