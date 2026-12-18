package main

import (
	"archive/zip"
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"google.golang.org/adk/v2/net/fiddler"
)

// the 1215 game's records (net/nnmj/testdata/1215_game.tap)
func tapRecords(t *testing.T) []any {
	f, err := os.Open("../../net/nnmj/testdata/1215_game.tap")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	rd := fiddler.NewReader(f)
	var out []any
	for {
		r, err := rd.Next()
		if err == io.EOF {
			return out
		}
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, r)
	}
}

// writeSegments seals the records as PC1's sender pushes them: each segment every session seen so
// far and, for each, only the frames since the segment before — k frames a segment.
func writeSegments(t *testing.T, dir string, recs []any, k int) int {
	sessions := map[int32]*fiddler.Session{}
	var order []int32
	var pending []*fiddler.Frame
	n := 0
	seal := func() {
		n++
		var b bytes.Buffer
		z := zip.NewWriter(&b)
		for i, sid := range order {
			s := sessions[sid]
			num := fmt.Sprintf("%03d", i+1)
			put := func(name string, d []byte) {
				w, _ := z.Create("raw/" + num + name)
				w.Write(d)
			}
			put("_c.txt", s.Request)
			put("_s.txt", s.Response)
			meta := s.Meta
			if !bytes.Contains(meta, []byte("<Session SID=")) {
				meta = []byte(fmt.Sprintf(`<Session SID="%d"></Session>`, sid))
			}
			put("_m.xml", meta)
			var w bytes.Buffer
			for _, f := range pending {
				if f.SID != sid {
					continue
				}
				if w.Len() == 0 {
					w.WriteString("\r\n")
				}
				kind := "Response-Length"
				if f.Outbound {
					kind = "Request-Length"
				}
				fmt.Fprintf(&w, "%s: %d\r\nID: %d\r\n", kind, len(f.Raw), f.ID)
				for _, h := range f.Headers {
					if h[0] != "ID" {
						fmt.Fprintf(&w, "%s: %s\r\n", h[0], h[1])
					}
				}
				w.WriteString("\r\n")
				w.Write(f.Raw)
				w.WriteString("\r\n")
			}
			if w.Len() > 0 || s.WebSocket {
				put("_w.txt", w.Bytes())
			}
		}
		z.Close()
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("seg%06d.saz", n)), b.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
		pending = nil
	}
	for _, r := range recs {
		switch r := r.(type) {
		case *fiddler.Session:
			if sessions[r.SID] == nil {
				order = append(order, r.SID)
			}
			sessions[r.SID] = r
		case *fiddler.Frame:
			pending = append(pending, r)
			if len(pending) == k {
				seal()
			}
		}
	}
	if len(pending) > 0 {
		seal()
	}
	return n
}

// The hand read from the incremental segments of the repository is the hand of the capture: every
// event, the settlement — and, cut after some segments, the decision then pending with an answer.
func TestTheSegmentsInTheirOrderAreTheWholeHand(t *testing.T) {
	recs := tapRecords(t)
	whole, wholeEvs := State("c", 0, recs)
	dir := filepath.Join(t.TempDir(), "fiddler-20261218-104941")
	os.MkdirAll(dir, 0o755)
	segs := writeSegments(t, dir, recs, 7)
	got, segRecsN, err := fiddler.ReadSegments(dir, "fiddler-20261218-104941")
	if err != nil {
		t.Fatal(err)
	}
	line, evs := State("fiddler-20261218-104941", segRecsN, got)
	if segRecsN != segs || len(evs) != len(wholeEvs) || len(evs) != 72 || !strings.Contains(line, "settled=true") {
		t.Fatalf("segments %d of %d, events %d of %d (72): %s\nwhole: %s", segRecsN, segs, len(evs), len(wholeEvs), line, whole)
	}
	if newestCapture(filepath.Dir(dir)) != "fiddler-20261218-104941" {
		t.Fatalf("newest capture: %q", newestCapture(filepath.Dir(dir)))
	}
	// cut: a pending decision with an answer made at once, at some segment of the hand
	found := false
	for cut := 1; cut < segs && !found; cut++ {
		cutDir := filepath.Join(t.TempDir(), "cut")
		os.MkdirAll(cutDir, 0o755)
		for i := 1; i <= cut; i++ {
			b, _ := os.ReadFile(filepath.Join(dir, fmt.Sprintf("seg%06d.saz", i)))
			os.WriteFile(filepath.Join(cutDir, fmt.Sprintf("seg%06d.saz", i)), b, 0o644)
		}
		r, n, err := fiddler.ReadSegments(cutDir, "fiddler-20261218-104941")
		if err != nil {
			t.Fatal(err)
		}
		l, _ := State("fiddler-20261218-104941", n, r)
		if !strings.Contains(l, "pending=none") && !strings.Contains(l, "greedy=-") {
			found = true
		}
	}
	if !found {
		t.Fatalf("no segment of the hand has a decision pending with an answer")
	}
}
