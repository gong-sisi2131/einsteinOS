// mjlayout is mjlean's mj_layout (Main.lean, Overlay.lean) in Go, on net/mjlayout: the self-hand slots,
// the melds and the buttons of the Nanning mahjong (微乐) window, printed, or drawn on a screenshot to
// calibrate them. Geometry only: it sends the game no input.
//
//	mjlayout -w 1726 -h 971 -hand 13 -melds 0 -actions guo,peng
//	mjlayout -w 1726 -h 971 -hand 11 -melds 1 -meld-width 193
//	mjlayout -w 1726 -h 971 -hand 11 -melds 1 -overlay shot.png -titlebar 85 -out out.png
package main

import (
	"flag"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
	"os"
	"strconv"
	"strings"

	"google.golang.org/adk/v2/net/mjlayout"
)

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
	L := mjlayout.HandLayoutOf(W, H-titlebar, hand, melds, meldWidth, mjlayout.HandMaxCountDef, titlebar, mw)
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
	for _, b := range mjlayout.ButtonLayoutOf(W, H-titlebar, actions, titlebar) {
		drawRect(img, b.Left, b.Top, b.Right, b.Bottom, yellow, 3)
		drawDot(img, b.CX, b.CY, 4, yellow)
	}
	return img
}

// Lines: the printed layout (mjlean Main.lean)
func Lines(w, h float64, hand, melds int, meldWidth, titlebar float64, acts []string, mw []float64) []string {
	L := mjlayout.HandLayoutOf(w, h, hand, melds, meldWidth, mjlayout.HandMaxCountDef, titlebar, mw)
	c := L.Canvas
	policy := "FIXED_WIDTH"
	if c.Widescreen {
		policy = "FIXED_HEIGHT"
	}
	out := []string{fmt.Sprintf("k=%.4f 画布设计尺寸=%.1fx%.1f 策略=%s 手牌缩放=%.2f 手牌起点x(设计)=%.1f 超出右边界=%.1f 可出牌=%v",
		c.K, c.DispW, c.DispH, policy, L.Scale, L.HandStartDX, L.Overflow, L.CanOut)}
	for _, s := range L.Slots {
		tag := ""
		if s.IsLastSeparate {
			tag = " <- 最后一张(单独放右,+32)"
		}
		out = append(out, fmt.Sprintf("第%2d张 中心=(%.1f,%.1f) 框=(%.1f,%.1f)-(%.1f,%.1f)%s", s.Index, s.CX, s.CY, s.Left, s.Top, s.Right, s.Bottom, tag))
	}
	for _, b := range mjlayout.ButtonLayoutOf(w, h, acts, titlebar) {
		out = append(out, fmt.Sprintf("按钮 %-4s 节点中心=(%.1f,%.1f) 大小=%.0fx%.0f设计px", b.Name, b.CX, b.CY, b.W, b.H))
	}
	return out
}

func main() {
	w := flag.Float64("w", 0, "画布像素宽")
	h := flag.Float64("h", 0, "画布像素高(不含标题栏)")
	hand := flag.Int("hand", 13, "手牌张数(不含碰杠牌组)")
	melds := flag.Int("melds", 0, "已有碰/杠组数")
	meldWidth := flag.Float64("meld-width", mjlayout.MeldWidthGuess, "每组碰牌宽度(设计单位);0=自动按源码规则计算")
	meldWidthsArg := flag.String("meld-widths", "", "逐组宽度(设计单位),例: 193,184 (优先于 -meld-width)")
	titlebar := flag.Float64("titlebar", 0, "标题栏高度(像素),用于换算窗口坐标")
	actions := flag.String("actions", "", "按钮,例: guo,peng,hu")
	ov := flag.String("overlay", "", "要叠加的截图(png)")
	out := flag.String("out", "overlay.png", "叠加输出文件")
	flag.Parse()
	var acts []string
	for _, a := range strings.Split(*actions, ",") {
		if a = strings.TrimSpace(a); a != "" {
			acts = append(acts, a)
		}
	}
	var mw []float64
	for _, p := range strings.Split(*meldWidthsArg, ",") {
		if v, err := strconv.ParseFloat(strings.TrimSpace(p), 64); err == nil {
			mw = append(mw, v)
		}
	}
	if *ov != "" {
		if err := overlayFile(*ov, *out, *hand, *melds, *meldWidth, *titlebar, acts, mw); err != nil {
			fmt.Fprintln(os.Stderr, "错误:", err)
			os.Exit(1)
		}
		fmt.Println("saved", *out)
		return
	}
	if *w <= 0 || *h <= 0 {
		fmt.Fprintln(os.Stderr, "需要 -w 和 -h (画布像素宽高)")
		os.Exit(2)
	}
	for _, l := range Lines(*w, *h, *hand, *melds, *meldWidth, *titlebar, acts, mw) {
		fmt.Println(l)
	}
}

func overlayFile(path, out string, hand, melds int, meldWidth, titlebar float64, acts []string, mw []float64) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	src, err := png.Decode(f)
	if err != nil {
		return err
	}
	o, err := os.Create(out)
	if err != nil {
		return err
	}
	defer o.Close()
	return png.Encode(o, Overlay(src, hand, melds, meldWidth, titlebar, acts, mw))
}
