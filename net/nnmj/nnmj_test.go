package nnmj

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"os"
	"reflect"
	"strings"
	"testing"

	"google.golang.org/adk/v2/net/fiddler"
)

// testdata/1215_game.tap: the game sockets of 1215_majiang.saz as fiddler_tap writes them, nothing
// personal left (fiddler_dds tools/make_tap_fixture.py); 1215_majiang.events.jsonl: what
// fiddler_dds tools/nnmj.py decodes from the capture itself.

func readTap(t *testing.T) []any {
	t.Helper()
	f, err := os.Open("testdata/1215_game.tap")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var recs []any
	rd := fiddler.NewReader(f)
	for {
		r, err := rd.Next()
		if err == io.EOF {
			return recs
		}
		if err != nil {
			t.Fatal(err)
		}
		recs = append(recs, r)
	}
}

func golden(t *testing.T) []map[string]any {
	t.Helper()
	f, err := os.Open("testdata/1215_majiang.events.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var out []map[string]any
	sc := bufio.NewScanner(f)
	sc.Buffer(nil, 1<<20)
	for sc.Scan() {
		var m map[string]any
		if err := json.Unmarshal(sc.Bytes(), &m); err != nil {
			t.Fatal(err)
		}
		out = append(out, m)
	}
	return out
}

// as JSON both ways, so ints and lists compare the same
func norm(t *testing.T, e Event) map[string]any {
	b, err := json.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	json.Unmarshal(b, &m)
	return m
}

func decodeAll(t *testing.T, recs []any) ([]Event, *Table) {
	tb := NewTable()
	var evs []Event
	for _, r := range recs {
		evs = append(evs, tb.Feed(r)...)
	}
	return evs, tb
}

func TestDecodesTheReferenceHandAsThePythonDecoderDoes(t *testing.T) {
	evs, tb := decodeAll(t, readTap(t))
	if len(tb.Errors) != 0 {
		t.Fatalf("decode errors: %v", tb.Errors)
	}
	want := golden(t)
	if len(evs) != len(want) {
		t.Fatalf("%d events, %d expected", len(evs), len(want))
	}
	for i := range want {
		if got := norm(t, evs[i]); !reflect.DeepEqual(got, want[i]) {
			t.Fatalf("event %d:\n got  %v\n want %v", i, got, want[i])
		}
	}
}

func TestTheReferenceHandReplaysToItsSettlement(t *testing.T) {
	evs, _ := decodeAll(t, readTap(t))
	if f := Check(evs); len(f) != 0 {
		t.Fatalf("check: %v", f)
	}
	// and the golden events as read back from JSON
	var back []Event
	for _, m := range golden(t) {
		back = append(back, Event(m))
	}
	if f := Check(back); len(f) != 0 {
		t.Fatalf("check on golden: %v", f)
	}
}

func TestCheckFindsAHandThatDoesNotAddUp(t *testing.T) {
	evs, _ := decodeAll(t, readTap(t))
	cases := map[string]func([]Event) []Event{
		"a draw lost": func(es []Event) (o []Event) {
			for _, e := range es {
				if !(e["ev"] == "draw" && num(e["seq"]) == 19) {
					o = append(o, e)
				}
			}
			return
		},
		"a discard misread": func(es []Event) (o []Event) {
			for _, e := range es {
				if e["ev"] == "discard" && num(e["seq"]) == 20 {
					c := Event{}
					for k, v := range e {
						c[k] = v
					}
					c["tile"] = "9s"
					e = c
				}
				o = append(o, e)
			}
			return
		},
		"a claim lost": func(es []Event) (o []Event) {
			for _, e := range es {
				if !(e["ev"] == "meld" && num(e["seq"]) == 39) {
					o = append(o, e)
				}
			}
			return
		},
	}
	for name, f := range cases {
		if fails := Check(f(evs)); len(fails) == 0 {
			t.Errorf("%s: Check found nothing", name)
		}
	}
}

func TestFramesBeforeTheirSessionWaitAndFramesSentTwiceArePassedOver(t *testing.T) {
	recs := readTap(t)
	var sessions, frames []any
	for _, r := range recs {
		if _, ok := r.(*fiddler.Session); ok {
			sessions = append(sessions, r)
		} else {
			frames = append(frames, r)
		}
	}
	// every frame first, twice (a writer that restarted), then the sessions
	mixed := append(append(append([]any{}, frames...), frames...), sessions...)
	evs, tb := decodeAll(t, mixed)
	if len(tb.Errors) != 0 {
		t.Fatalf("decode errors: %v", tb.Errors)
	}
	if len(evs) != len(golden(t)) {
		t.Fatalf("%d events, %d expected", len(evs), len(golden(t)))
	}
}

func TestOtherSocketsAreLeftAlone(t *testing.T) {
	recs := readTap(t)
	for _, r := range recs {
		if s, ok := r.(*fiddler.Session); ok {
			s.Request = bytes.Replace(s.Request, []byte("jiaxiangxm.com"), []byte("example.test"), 1)
		}
	}
	if evs, _ := decodeAll(t, recs); len(evs) != 0 {
		t.Fatalf("%d events from a socket that is not the game's", len(evs))
	}
}

// The game reconnects to its other domain (12/29 12:09:47: 1007 on dif2009.jiaxiangxm.com, then 1105
// on dif2009.jiaxianggame.com): a socket there is the game's, every event of it decoded.
func TestTheGamesOtherDomainIsTheGame(t *testing.T) {
	recs := readTap(t)
	for _, r := range recs {
		if s, ok := r.(*fiddler.Session); ok {
			s.Request = bytes.Replace(s.Request, []byte("jiaxiangxm.com"), []byte("jiaxianggame.com"), -1)
		}
	}
	evs, tb := decodeAll(t, recs)
	if len(tb.Errors) != 0 || len(evs) != len(golden(t)) {
		t.Fatalf("%d events (%d expected), errors %v", len(evs), len(golden(t)), tb.Errors)
	}
}

func TestTileNames(t *testing.T) {
	var all []string
	for _, c := range []byte{0x01, 0x09, 0x11, 0x19, 0x21, 0x29, 0x31, 0x37, 0xff, 0x0a, 0x38} {
		all = append(all, TileName(c))
	}
	if got := strings.Join(all, " "); got != "1m 9m 1s 9s 1p 9p E P ? #0a #38" {
		t.Fatal(got)
	}
}

func TestOpenRefusesALengthThatDisagrees(t *testing.T) {
	if _, err := Open([]byte{9, 0, 36, 0, 0, 0x40, 0, 8}); err == nil {
		t.Fatal("a message whose length field disagrees was opened")
	}
}

func TestLinesOfTheReferenceHand(t *testing.T) {
	evs, _ := decodeAll(t, readTap(t))
	for _, m := range golden(t) { // and as a reader of the device gets them: read back from JSON
		evs = append(evs, Event(m))
	}
	var b strings.Builder
	for _, e := range evs {
		if l := Line(e); l != "" {
			b.WriteString(l + "\n")
		}
	}
	out := b.String()
	for _, want := range []string{"发牌: 1m 6m 9m 9s 1p 2p 5p 9p E W C F P", "#40 1号位 打 9s", "#39 1号位 pong 1m (来自3号位)",
		"#38 3号位 打 1m (可: pong)", "2号位 +7380000  手牌 2m 2m 3m 3m 3m 3m 4m 4m 7m 7m 4s 4s 9s 9s"} {
		if !strings.Contains(out, want) {
			t.Fatalf("no %q in:\n%s", want, out)
		}
	}
}

func TestAFrameWaitsForItsSessionAndGoesOnTheMomentItComes(t *testing.T) {
	recs := readTap(t)
	var session *fiddler.Session
	var frames []*fiddler.Frame
	for _, r := range recs {
		switch x := r.(type) {
		case *fiddler.Session:
			if session == nil {
				session = x
			}
		case *fiddler.Frame:
			if session != nil && x.SID == session.SID {
				frames = append(frames, x)
			}
		}
	}
	tb := NewTable()
	n := 0
	for _, f := range frames[:20] {
		n += len(tb.Feed(f))
	}
	if n != 0 {
		t.Fatalf("%d events before the socket's session", n)
	}
	got := len(tb.Feed(session)) // the session: the frames that waited go on at once
	for _, f := range frames[20:] {
		got += len(tb.Feed(f))
	}
	if got != len(golden(t)) {
		t.Fatalf("%d events, %d expected", got, len(golden(t)))
	}
}

// The hand says this player's last action as the server took it and the others' after it, as a
// game's trajectory writes them: its discard, its pong, an offer let go (pass) — when another draws
// after it, or when it draws itself — and each other seat's draw, discard and meld after it.
func TestTheHandSaysItsLastActionAndTheOthersAfterIt(t *testing.T) {
	h := NewHand()
	for _, e := range []Event{
		{"ev": "deal", "hand": []any{"1m", "2m", "3m"}},
		{"ev": "draw", "seat": 1, "seq": 1, "tile": "5p"},
		{"ev": "discard", "seat": 1, "seq": 2, "tile": "5p"},
		{"ev": "draw", "seat": 2, "seq": 3, "tile": "?"},
		{"ev": "discard", "seat": 2, "seq": 4, "tile": "1m", "offers": []any{map[string]any{"kind": "pong"}}},
	} {
		h.Follow(e)
	}
	if h.Played != "5p" || h.AfterText() != `[[2,"draw"],[2,"1m"]]` || h.Pending != "claim" {
		t.Fatalf("after its discard: played %q after %s pending %q", h.Played, h.AfterText(), h.Pending)
	}
	h.Follow(Event{"ev": "meld", "seat": 1, "seq": 5, "kind": "pong", "tile": "1m"})
	if h.Played != "pong" || h.AfterText() != "[]" {
		t.Fatalf("after its pong: played %q after %s", h.Played, h.AfterText())
	}
	h.Follow(Event{"ev": "discard", "seat": 1, "seq": 6, "tile": "3m"})
	h.Follow(Event{"ev": "discard", "seat": 3, "seq": 7, "tile": "2m", "offers": []any{map[string]any{"kind": "pong"}}})
	h.Follow(Event{"ev": "draw", "seat": 0, "seq": 8, "tile": "?"}) // another draws: the offer was let go
	if h.Played != "pass" || h.AfterText() != `[[0,"draw"]]` {
		t.Fatalf("an offer let go: played %q after %s", h.Played, h.AfterText())
	}
	h.Follow(Event{"ev": "discard", "seat": 0, "seq": 9, "tile": "2m", "offers": []any{map[string]any{"kind": "pong"}}})
	h.Follow(Event{"ev": "draw", "seat": 1, "seq": 10, "tile": "7s"}) // it draws itself: let go too
	if h.Played != "pass" || h.AfterText() != "[]" || h.Pending != "discard" {
		t.Fatalf("an offer let go by its own draw: played %q after %s pending %q", h.Played, h.AfterText(), h.Pending)
	}
}
