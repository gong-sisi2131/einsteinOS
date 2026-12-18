// Package mjlayout is mjlean (the Lean 4 specification in mjlean/) in Go: the Nanning mahjong (微乐)
// self-hand geometry of majiang_artifacts' mj_layout, the client's order of a hand, and the place of
// the advised card. Each function is mjlean's of the same name; the theorems proved there (Sort.lean,
// Position.lean) are checked here as properties, and the outputs against the data mjlean's mjgolden
// prints (testdata/mjlean_golden.txt.gz). Geometry only: nothing here sends the game any input.
//
// 坐标系: 设计坐标原点左下角、y 向上、设计分辨率 1280x720; 画布像素原点左上角、y 向下;
// 窗口像素 = 画布像素 + 标题栏偏移(titlebar)。
package mjlayout

import "math"

// mjlean MjLayout/Basic.lean
const (
	DesignW         = 1280.0
	DesignH         = 720.0
	CardW           = 91.0  // Ue.Self_Hand_Card_Size.width
	CardH           = 132.0 // Ue.Self_Hand_Card_Size.height
	CardSpace       = 90.0  // Ue.Self_Hand_Card_Space
	TakeOffset      = 32.0  // Ue.Self_Card_To_Take_Card_Offset_2D.x
	FuziSpace       = 10.0  // Ue.Self_Fuzi_Space_X (碰杠组之间)
	FuziToHand      = 26.0  // Ue.Self_Fuzi_To_Hand_Offset_2D.x
	FuziOffsetY     = 1.0   // Ue.Self_Fuzi_Offset_2D.y
	MeldWidthGuess  = 0.0   // 0 = 按源码规则自动计算每组宽度(MeldWidth)
	BtnPadX         = 170.0 // 操作按钮区(3D) padding
	BtnPadY         = 235.0
	BtnGap          = 35.0
	HandMaxCountDef = 14
)

// BtnSize (mjlean btnSize): 0红=胡/自摸 1黄=吃碰杠听 2绿=过
func BtnSize(style int) (float64, float64) {
	if style == 2 {
		return 105, 116
	}
	return 132, 144
}

// BtnStyle (mjlean btnStyle)
func BtnStyle(name string) int {
	switch name {
	case "guo":
		return 2
	case "hu", "zimo":
		return 0
	}
	return 1
}

// BtnOrder: 从右到左 过、吃、碰、杠、听、胡/自摸
var BtnOrder = []string{"guo", "chi", "peng", "gang", "ting", "hu", "zimo"}

var lieSteps = []float64{0, 57, 59, 60, 56, 58, 60, 59, 56, 59, 59, 58, 54, 57, 57, 56, 55, 57, 58}
var lieW = []float64{77, 78, 77, 72, 72, 70, 68, 63, 64, 63, 61, 60, 65, 66, 67, 69, 72}

// MeldWidth (mjlean meldWidth): 第 j 组(0起)碰/杠牌组宽度(设计单位)
func MeldWidth(j int) float64 {
	s := 3*j + 1
	third := s + 2
	if third > 17 {
		third = 17
	}
	if s+1 >= len(lieSteps) {
		return lieSteps[len(lieSteps)-1]*2.0 + lieW[16]
	}
	return lieSteps[s] + lieSteps[s+1] + lieW[third-1]
}

// Canvas (mjlean Canvas, Canvas.mk')
type Canvas struct {
	W, H, Factor, K, DispW, DispH float64
	Widescreen                    bool
}

func NewCanvas(w, h float64) Canvas {
	factor := math.Max(w, h) / math.Min(w, h)
	wide := factor > 1.85
	k := w / DesignW
	if wide {
		k = h / DesignH
	}
	return Canvas{W: w, H: h, Factor: factor, K: k, DispW: w / k, DispH: h / k, Widescreen: wide}
}

func (c Canvas) SuperHigh() bool { return c.Factor < 1.21 }
func (c Canvas) Super2to1() bool { return c.Factor > 2.09 }

// ScreenOffsetW (getScreenOffsetWidth): 宽屏为 56
func (c Canvas) ScreenOffsetW() float64 {
	if c.Widescreen {
		return 56
	}
	return 0
}

// HandScale (mjlean handScale: HandCardKit.getHandCardScale, 3D)
func HandScale(c Canvas, maxCount int, custom float64) float64 {
	mc := float64(maxCount)
	switch {
	case c.Super2to1():
		if maxCount <= 14 {
			return custom * 1.0
		}
		return custom * 14.08 / mc
	case c.SuperHigh():
		if maxCount <= 14 {
			return custom * 0.93
		}
		return custom * 13.0 / mc
	default:
		if maxCount <= 14 {
			return custom * 0.98
		}
		return custom * 13.77 / mc
	}
}

// ToPx (mjlean toPx): 设计坐标(左下原点) -> 窗口像素(左上原点)
func ToPx(c Canvas, dx, dyUp, titlebar float64) (float64, float64) {
	return dx * c.K, c.H - dyUp*c.K + titlebar
}

type Slot struct {
	Index                            int
	Left, Top, Right, Bottom, CX, CY float64
	IsLastSeparate                   bool
}

type Meld struct {
	Index               int
	Left, Right, Bottom float64
}

type HandLayout struct {
	Canvas                       Canvas
	Scale, HandStartDX, Overflow float64
	CanOut                       bool
	Slots                        []Slot
	Melds                        []Meld
}

// HandLayoutOf (mjlean handLayoutOf): 手牌与碰杠组位置
func HandLayoutOf(canvasW, canvasH float64, handCount, melds int, meldWidth float64, maxCount int, titlebar float64, meldWidths []float64) HandLayout {
	c := NewCanvas(canvasW, canvasH)
	s := HandScale(c, maxCount, 1.0)
	canOut := handCount%3 == 2
	x0 := math.Max(2.0, 0.5*(c.DispW-s*(float64(maxCount)*CardW+TakeOffset)))
	y0 := 6.0
	if c.Widescreen {
		y0 = 16.0
	}
	widthOf := func(j int) float64 {
		if j < len(meldWidths) {
			return meldWidths[j]
		}
		if meldWidth > 0 {
			return meldWidth
		}
		return MeldWidth(j)
	}
	fuziX, fuziY, handX := x0, y0+FuziOffsetY, x0
	if melds > 0 {
		fw := 0.0
		for j := 0; j < melds; j++ {
			fw += widthOf(j)
		}
		fw += FuziSpace * float64(melds-1)
		handX = fuziX + fw + FuziToHand
	}
	xs := make([]float64, handCount)
	for i := range xs {
		xs[i] = float64(i) * CardSpace
	}
	if canOut && handCount > 0 {
		xs[handCount-1] += TakeOffset
	}
	right := handX
	if handCount > 0 {
		right = handX + s*(xs[handCount-1]+CardW)
	}
	overflow := math.Max(0, right+5-(c.DispW-c.ScreenOffsetW()))
	if overflow > 0 {
		handX -= overflow
		fuziX = math.Max(fuziX-overflow, 0)
	}
	L := HandLayout{Canvas: c, Scale: s, HandStartDX: handX, Overflow: overflow, CanOut: canOut}
	wPx, hPx := s*CardW*c.K, s*CardH*c.K
	for i := 0; i < handCount; i++ {
		l, b := ToPx(c, handX+s*xs[i], y0, titlebar)
		L.Slots = append(L.Slots, Slot{Index: i + 1, Left: l, Top: b - hPx, Right: l + wPx, Bottom: b,
			CX: l + wPx/2, CY: b - hPx/2, IsLastSeparate: canOut && i == handCount-1})
	}
	acc := 0.0
	for j := 0; j < melds; j++ {
		l, b := ToPx(c, fuziX+acc+FuziSpace*float64(j), fuziY, titlebar)
		L.Melds = append(L.Melds, Meld{Index: j + 1, Left: l, Right: l + widthOf(j)*c.K, Bottom: b})
		acc += widthOf(j)
	}
	return L
}

type Button struct {
	Name                                   string
	W, H, CX, CY, Left, Right, Top, Bottom float64
}

// ButtonLayoutOf (mjlean buttonLayoutOf): 按钮从右到左按 BtnOrder 排
func ButtonLayoutOf(canvasW, canvasH float64, actions []string, titlebar float64) []Button {
	c := NewCanvas(canvasW, canvasH)
	has := map[string]bool{}
	for _, a := range actions {
		has[a] = true
	}
	aOff := -BtnPadX
	var out []Button
	for _, name := range BtnOrder {
		if !has[name] {
			continue
		}
		w, h := BtnSize(BtnStyle(name))
		cxD := c.DispW - c.ScreenOffsetW() + aOff - w/2
		out = append(out, Button{Name: name, W: w, H: h, CX: cxD * c.K, CY: c.H - BtnPadY*c.K + titlebar,
			Left: (cxD - w/2) * c.K, Right: (cxD + w/2) * c.K,
			Top: c.H - (BtnPadY+h/2)*c.K + titlebar, Bottom: c.H - (BtnPadY-h/2)*c.K + titlebar})
		aOff -= w + BtnGap
	}
	return out
}
