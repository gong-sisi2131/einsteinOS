package main

import (
	"strconv"
	"strings"
	"sync"

	"google.golang.org/adk/v2/net/fddsanswers"
	"google.golang.org/adk/v2/net/mjlayout"
)

const tiffanyR, tiffanyG, tiffanyB = 0x0A, 0xBA, 0xB5

// loc is where the advised action is in the game window's client area (the titlebar in it), with what it
// was computed from: the canvas, the slot or button's bounds and its place in the hand
type loc struct {
	X, Y, R                  float64 // centre and radius, client pixels
	Name                     string  // "slot" or the button's name
	Index                    int     // the slot's place from the left
	Left, Top, Right, Bottom float64
	CanvasW, CanvasH, Bar    float64
}

// locate: the advised action placed on canvas "W x H + titlebar"; ok false when there is nothing to mark
func locate(a fddsanswers.Answer, canvas string) (l loc, ok bool) {
	wh, tbS, _ := strings.Cut(canvas, "+")
	wS, hS, ok1 := strings.Cut(wh, "x")
	w, e1 := strconv.ParseFloat(wS, 64)
	h, e2 := strconv.ParseFloat(hS, 64)
	tb, e3 := strconv.ParseFloat(tbS, 64)
	if !ok1 || e1 != nil || e2 != nil || e3 != nil || w <= 0 || h <= 0 {
		return loc{}, false
	}
	l = loc{CanvasW: w, CanvasH: h, Bar: tb}
	switch a.Kind {
	case "discard":
		p := mjlayout.PositionOf(a.Hand, a.Drawn, a.Choice, &mjlayout.Canvas3{W: w, H: h, Titlebar: tb})
		if p.Slot == nil {
			return loc{}, false
		}
		s := p.Slot
		l.X, l.Y, l.R, l.Name, l.Index = s.CX, s.CY, (s.Right-s.Left)/2, "slot", p.Index
		l.Left, l.Top, l.Right, l.Bottom = s.Left, s.Top, s.Right, s.Bottom
		return l, true
	case "claim":
		name := map[string]string{"pong": "peng", "pass": "guo"}[a.Choice]
		for _, b := range mjlayout.ButtonLayoutOf(w, h, []string{"guo", "peng"}, tb) {
			if b.Name == name {
				l.X, l.Y, l.R, l.Name = b.CX, b.CY, (b.Right-b.Left)/2, name
				l.Left, l.Top, l.Right, l.Bottom = b.Left, b.Top, b.Right, b.Bottom
				return l, true
			}
		}
	}
	return loc{}, false
}

// target: where the advised action is in the client area, and the marker's radius, in pixels
func target(a fddsanswers.Answer, canvas string) (x, y, r float64, ok bool) {
	l, ok := locate(a, canvas)
	return l.X, l.Y, l.R, ok
}

// oneDisc: the one disc on the screen — a disc going up closes the one before it, so a decision whose
// answer changed (the plan's first, the conversation's after it) shows the newest alone: 12/30 06:58
// 5.17 the plan's 4p and the conversation's S, 5.71 the plan's 4m and its 1p, both discs up at once;
// the person, 12/30: 一个决策只保留一个圈.
type oneDisc struct {
	mu    sync.Mutex
	close func()
}

// up: a disc is up, close closing it; the one before it is closed.
func (d *oneDisc) up(close func()) {
	d.mu.Lock()
	prev := d.close
	d.close = close
	d.mu.Unlock()
	if prev != nil {
		prev()
	}
}

// discs: the disc of the overlay (overlay_windows.go).
var discs oneDisc
