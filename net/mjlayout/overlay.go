package mjlayout

import (
	"image"
	"image/color"
	"image/draw"
	"math"
)

// mjlean MjLayout/Overlay.lean: 叠加到截图 (仅用于校准)

// drawRect (mjlean drawRect)
func drawRect(img *image.RGBA, x0, y0, x1, y1 float64, col color.RGBA, thick int) {
	b := img.Bounds()
	set := func(x, y int) {
		if x >= b.Min.X && x < b.Max.X && y >= b.Min.Y && y < b.Max.Y {
			img.SetRGBA(x, y, col)
		}
	}
	ix0, iy0, ix1, iy1 := int(math.Round(x0)), int(math.Round(y0)), int(math.Round(x1)), int(math.Round(y1))
	for t := 0; t < thick; t++ {
		for x := ix0; x <= ix1; x++ {
			set(x, iy0+t)
			set(x, iy1-t)
		}
		for y := iy0; y <= iy1; y++ {
			set(ix0+t, y)
			set(ix1-t, y)
		}
	}
}

// drawDot (mjlean drawDot)
func drawDot(img *image.RGBA, cx, cy float64, r int, col color.RGBA) {
	for dy := -r; dy <= r; dy++ {
		for dx := -r; dx <= r; dx++ {
			if dx*dx+dy*dy <= r*r {
				img.SetRGBA(int(cx)+dx, int(cy)+dy, col)
			}
		}
	}
}

// Overlay (mjlean overlayImage): the slots, melds and buttons on a screenshot, its canvas the image less the titlebar
func Overlay(src image.Image, hand, melds int, meldWidth, titlebar float64, actions []string, mw []float64) *image.RGBA {
	bnd := src.Bounds()
	img := image.NewRGBA(bnd)
	draw.Draw(img, bnd, src, bnd.Min, draw.Src)
	W, H := float64(bnd.Dx()), float64(bnd.Dy())
	L := HandLayoutOf(W, H-titlebar, hand, melds, meldWidth, HandMaxCountDef, titlebar, mw)
	red, blue := color.RGBA{255, 0, 0, 255}, color.RGBA{0, 120, 255, 255}
	orange, yellow := color.RGBA{255, 160, 0, 255}, color.RGBA{255, 255, 0, 255}
	for _, s := range L.Slots {
		col := red
		if s.IsLastSeparate {
			col = blue
		}
		drawRect(img, s.Left, s.Top, s.Right, s.Bottom, col, 3)
	}
	for _, m := range L.Melds {
		drawRect(img, m.Left, m.Bottom-3, m.Right, m.Bottom, orange, 2)
	}
	for _, b := range ButtonLayoutOf(W, H-titlebar, actions, titlebar) {
		drawRect(img, b.Left, b.Top, b.Right, b.Bottom, yellow, 3)
		drawDot(img, b.CX, b.CY, 4, yellow)
	}
	return img
}
