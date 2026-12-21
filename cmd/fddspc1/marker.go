package main

import (
	"strconv"
	"strings"

	"google.golang.org/adk/v2/net/fddsanswers"
	"google.golang.org/adk/v2/net/mjlayout"
)

const tiffanyR, tiffanyG, tiffanyB = 0x0A, 0xBA, 0xB5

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
