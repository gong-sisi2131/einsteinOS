package main

import (
	"strconv"
	"strings"

	"google.golang.org/adk/v2/net/fddsanswers"
	"google.golang.org/adk/v2/net/mjlayout"
)

// tiffany: the marker's colour, Tiffany blue #0ABAB5
const tiffanyR, tiffanyG, tiffanyB = 0x0A, 0xBA, 0xB5

// target: where the advised action is in the game window's client area, and the marker's radius, in
// pixels — a discard's card (its slot, net/mjlayout.PositionOf), or a claim's button: pong 碰 (peng),
// pass 过 (guo), laid out as the client lays out the two (net/mjlayout.ButtonLayoutOf) — on canvas
// "W x H + titlebar"; ok false when there is nothing to mark
func target(a fddsanswers.Answer, canvas string) (x, y, r float64, ok bool) {
	wh, tbS, _ := strings.Cut(canvas, "+")
	wS, hS, ok1 := strings.Cut(wh, "x")
	w, e1 := strconv.ParseFloat(wS, 64)
	h, e2 := strconv.ParseFloat(hS, 64)
	tb, e3 := strconv.ParseFloat(tbS, 64)
	if !ok1 || e1 != nil || e2 != nil || e3 != nil || w <= 0 || h <= 0 {
		return 0, 0, 0, false
	}
	switch a.Kind {
	case "discard":
		p := mjlayout.PositionOf(a.Hand, a.Drawn, a.Choice, &mjlayout.Canvas3{W: w, H: h, Titlebar: tb})
		if p.Slot == nil {
			return 0, 0, 0, false
		}
		return p.Slot.CX, p.Slot.CY, (p.Slot.Right - p.Slot.Left) / 2, true
	case "claim":
		name := map[string]string{"pong": "peng", "pass": "guo"}[a.Choice]
		for _, b := range mjlayout.ButtonLayoutOf(w, h, []string{"guo", "peng"}, tb) {
			if b.Name == name {
				return b.CX, b.CY, (b.Right - b.Left) / 2, true
			}
		}
	}
	return 0, 0, 0, false
}

// zhName: a tile by its name at the table — 九万, 三筒, 七条, 北风, 红中 — as fddsgame's advice says it
func zhName(t string) string {
	if h, ok := map[string]string{"E": "东风", "S": "南风", "W": "西风", "N": "北风", "C": "红中", "F": "发财", "P": "白板"}[t]; ok {
		return h
	}
	if len(t) == 2 && t[0] >= '1' && t[0] <= '9' {
		if s, ok := map[byte]string{'m': "万", 'p': "筒", 's': "条"}[t[1]]; ok {
			return []string{"", "一", "二", "三", "四", "五", "六", "七", "八", "九"}[t[0]-'0'] + s
		}
	}
	return t
}
