package main

import (
	"bufio"
	"image"
	"image/png"
	"os"
	"strconv"
	"strings"
	"testing"

	"google.golang.org/adk/v2/net/mjlayout"
)

// The lines are mjlean's mj_layout's: testdata/lean_cli.txt is what the Lean program printed for 180 argument sets.
func TestTheLinesAreTheLeanProgramsLines(t *testing.T) {
	f, err := os.Open("testdata/lean_cli.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	var cases [][]string
	for sc.Scan() {
		if l := sc.Text(); strings.HasPrefix(l, "# ") {
			cases = append(cases, []string{l})
		} else {
			cases[len(cases)-1] = append(cases[len(cases)-1], l)
		}
	}
	for _, c := range cases {
		a := strings.Fields(strings.TrimPrefix(c[0], "# "))
		var w, h, tb float64
		var hand, melds int
		var acts []string
		var mw []float64
		for i := 0; i+1 < len(a); i += 2 {
			switch a[i] {
			case "-w":
				w, _ = strconv.ParseFloat(a[i+1], 64)
			case "-h":
				h, _ = strconv.ParseFloat(a[i+1], 64)
			case "-hand":
				hand, _ = strconv.Atoi(a[i+1])
			case "-melds":
				melds, _ = strconv.Atoi(a[i+1])
			case "-titlebar":
				tb, _ = strconv.ParseFloat(a[i+1], 64)
			case "-actions":
				acts = strings.Split(a[i+1], ",")
			case "-meld-widths":
				for _, p := range strings.Split(a[i+1], ",") {
					v, _ := strconv.ParseFloat(p, 64)
					mw = append(mw, v)
				}
			}
		}
		got := strings.Join(Lines(w, h, hand, melds, 0, tb, acts, mw), "\n")
		if want := strings.Join(c[1:], "\n"); got != want {
			t.Fatalf("%s\nLean:\n%s\nGo:\n%s", c[0], want, got)
		}
	}
	if len(cases) != 180 {
		t.Fatalf("%d cases", len(cases))
	}
}

func load(t *testing.T, p string) image.Image {
	f, err := os.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	img, err := png.Decode(f)
	if err != nil {
		t.Fatal(err)
	}
	return img
}

// The overlay is mjlean's, pixel for pixel: testdata/lean_overlay.png is what the Lean program drew on shot.png.
func TestTheOverlayIsTheLeanProgramsOverlay(t *testing.T) {
	got := mjlayout.Overlay(load(t, "testdata/shot.png"), 7, 2, 0, 20, []string{"guo", "peng"}, nil)
	want := load(t, "testdata/lean_overlay.png")
	b := want.Bounds()
	if got.Bounds() != b {
		t.Fatalf("bounds %v, want %v", got.Bounds(), b)
	}
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			r1, g1, b1, a1 := got.At(x, y).RGBA()
			r2, g2, b2, a2 := want.At(x, y).RGBA()
			if r1 != r2 || g1 != g2 || b1 != b2 || a1 != a2 {
				t.Fatalf("pixel (%d,%d) differs", x, y)
			}
		}
	}
}
