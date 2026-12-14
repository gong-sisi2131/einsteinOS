package kernel

import (
	"strings"
	"testing"
	"time"
)

// 12/11 08:55:17 the integration unit of 01529aaa82b9 ran build/generate_cli on the whole model,
// 7 tokens agreeing at 5.57 tok/s; 12/13 the integration unit of 6801c77ff6f7 was given none of it.
func writeOtherBooks(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	at := time.Date(2026, 12, 11, 8, 55, 17, 0, time.UTC)
	agreed := &DirectionBook{Unit: "uintegration01529aaa82b9", Dirs: map[string]*DirectionStat{
		"build/generate_cli [port]": {Key: "build/generate_cli [port]", LastAt: at, BestTookPermille: 1000, BestUnits: 12, BestTokens: 7, BestRate: 5.57},
		"pytools/e2e_infer.py [port]": {Key: "pytools/e2e_infer.py [port]", BestTookPermille: 400},
	}}
	none := &DirectionBook{Unit: "uintegrationaaaaaaaaaaaa", Dirs: map[string]*DirectionStat{
		"build/x [port]": {Key: "build/x [port]", BestTookPermille: 1000},
	}}
	self := &DirectionBook{Unit: "uintegration6801c77ff6f7", Dirs: map[string]*DirectionStat{
		"build/generate_model [port]": {Key: "build/generate_model [port]", BestTookPermille: 1000, BestUnits: 10},
	}}
	for _, b := range []*DirectionBook{agreed, none, self} {
		if err := writeDirections(dir, b); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestOtherAgreedDirections(t *testing.T) {
	dir := writeOtherBooks(t)
	got := otherAgreedDirections(dir, "uintegration6801c77ff6f7")
	if len(got) != 1 {
		t.Fatalf("want the one other unit whose tokens agreed, got %+v", got)
	}
	o := got[0]
	if o.Unit != "uintegration01529aaa82b9" || o.Ref != "01529aaa82b9" || o.Key != "build/generate_cli [port]" || o.Tokens != 7 || o.Rate != 5.57 {
		t.Fatalf("got %+v", o)
	}
	b := otherAgreedBlock(got)
	for _, w := range []string{"uintegration01529aaa82b9 (reference commit 01529aaa82b9)", "build/generate_cli [port]", "100% of the model", "12 unit(s)", "7 generated token(s) agreed, at 5.57 tok/s", "12/11 08:55:17"} {
		if !strings.Contains(b, w) {
			t.Errorf("block lacks %q:\n%s", w, b)
		}
	}
	if otherAgreedBlock(otherAgreedDirections(dir, "uintegration01529aaa82b9")) != "" {
		t.Errorf("the unit whose tokens agreed is given no other unit's: no token of 6801c77ff6f7 agreed")
	}
	if otherAgreedDirections("", "u") != nil {
		t.Error("no state dir, nothing")
	}
}
