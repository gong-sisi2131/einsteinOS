package kernel

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"google.golang.org/adk/v2/net/fiddler"
	"google.golang.org/adk/v2/net/nnmj"
)

// PC1's segments posted in order are followed as they come: the decisions of the 1215 hand put before
// the player one by one, each once, with the hand then; a segment out of order is refused with the
// one due, and a capture's first segment starts it again.
func TestPC1sSegmentsAreFollowedAsTheyCome(t *testing.T) {
	oldAddr, oldFn := FddsFeedAddr, fddsDirectDecisionFn
	defer func() {
		FddsFeedAddr, fddsDirectDecisionFn = oldAddr, oldFn
		fddsFeedStop(context.Background())
		fddsDirect.caps = nil
	}()
	FddsFeedAddr = "127.0.0.1:0"
	if err := FddsFeedStart(); err != nil {
		t.Fatal(err)
	}
	fddsFeed.mu.Lock()
	addr := fddsFeed.addr
	fddsFeed.mu.Unlock()
	dir := t.TempDir()
	n := fddsTestSegments(t, dir, fddsTestTap(t), 1) // a segment a frame, as PC1 seals at each change
	var keys []string
	var hands []*nnmj.Hand
	fddsDirectDecisionFn = func(capture string, seq int, key string, h *nnmj.Hand, at time.Time) {
		keys = append(keys, key)
		hands = append(hands, h)
	}
	post := func(seq int) (int, string) {
		b, _ := os.ReadFile(filepath.Join(dir, fmt.Sprintf("seg%06d.saz", seq)))
		resp, err := http.Post(fmt.Sprintf("http://%s/segments?capture=1215_game&seq=%d", addr, seq), "application/octet-stream", bytes.NewReader(b))
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, strings.TrimSpace(string(body))
	}
	if code, body := post(2); code != http.StatusConflict || body != "next=1" {
		t.Fatalf("a capture's second segment first: %d %q", code, body)
	}
	for i := 1; i <= n; i++ {
		if code, body := post(i); code != http.StatusNoContent {
			t.Fatalf("segment %d: %d %s", i, code, body)
		}
	}
	if len(keys) < 5 || keys[0] != "1.3 discard" {
		t.Fatalf("the decisions: %v", keys)
	}
	seen := map[string]bool{}
	for i, k := range keys {
		if seen[k] {
			t.Fatalf("decision %s put twice: %v", k, keys)
		}
		seen[k] = true
		if hands[i].Pending == "" {
			t.Fatalf("decision %s with no hand pending", k)
		}
	}
	if code, body := post(3); code != http.StatusConflict || body != fmt.Sprintf("next=%d", n+1) {
		t.Fatalf("a segment again: %d %q", code, body)
	}
	if code, _ := post(1); code != http.StatusNoContent {
		t.Fatalf("the capture started again: %d", code)
	}
}

// A capture's first segment from PC1 has what of the capture is on GitHub read from the mirror: the
// sender is told to go on from the segment after it, and the decisions put after are the same as
// when every segment came from PC1.
func TestPC1SendsACaptureFromAfterWhatIsOnGitHub(t *testing.T) {
	oldAddr, oldFn, oldMir := FddsFeedAddr, fddsDirectDecisionFn, fddsDirectMirrorFn
	defer func() {
		FddsFeedAddr, fddsDirectDecisionFn, fddsDirectMirrorFn = oldAddr, oldFn, oldMir
		fddsFeedStop(context.Background())
		fddsDirect.caps = nil
	}()
	FddsFeedAddr = "127.0.0.1:0"
	if err := FddsFeedStart(); err != nil {
		t.Fatal(err)
	}
	fddsFeed.mu.Lock()
	addr := fddsFeed.addr
	fddsFeed.mu.Unlock()
	dir := t.TempDir()
	n := fddsTestSegments(t, dir, fddsTestTap(t), 1)
	type put struct {
		seq int
		key string
	}
	var puts []put
	fddsDirectDecisionFn = func(capture string, seq int, key string, h *nnmj.Hand, at time.Time) {
		puts = append(puts, put{seq, key})
	}
	post := func(seq int) (int, string) {
		b, _ := os.ReadFile(filepath.Join(dir, fmt.Sprintf("seg%06d.saz", seq)))
		resp, err := http.Post(fmt.Sprintf("http://%s/segments?capture=1215_game&seq=%d", addr, seq), "application/octet-stream", bytes.NewReader(b))
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, strings.TrimSpace(string(body))
	}
	// every segment from PC1, none on GitHub
	fddsDirectMirrorFn = func(string) (int, []any, error) { return 0, nil, nil }
	for i := 1; i <= n; i++ {
		if code, body := post(i); code != http.StatusNoContent {
			t.Fatalf("segment %d: %d %s", i, code, body)
		}
	}
	full := puts
	// the first k on GitHub
	k := n / 2
	var recs []any
	for i := 1; i <= k; i++ {
		b, _ := os.ReadFile(filepath.Join(dir, fmt.Sprintf("seg%06d.saz", i)))
		r, err := fiddler.ReadSaz(bytes.NewReader(b), int64(len(b)), "1215_game")
		if err != nil {
			t.Fatal(err)
		}
		recs = append(recs, r...)
	}
	fddsDirectMirrorFn = func(string) (int, []any, error) { return k, recs, nil }
	fddsDirect.caps, puts = nil, nil
	if code, body := post(1); code != http.StatusConflict || body != fmt.Sprintf("next=%d", k+1) {
		t.Fatalf("the first segment with %d on GitHub: %d %q", k, code, body)
	}
	for i := k + 1; i <= n; i++ {
		if code, body := post(i); code != http.StatusNoContent {
			t.Fatalf("segment %d after GitHub's: %d %s", i, code, body)
		}
	}
	var want []put
	for _, p := range full {
		if p.seq > k {
			want = append(want, p)
		}
	}
	if len(want) == 0 || fmt.Sprint(puts) != fmt.Sprint(want) {
		t.Fatalf("the decisions after GitHub's %d segments:\n got %v\nwant %v", k, puts, want)
	}
}

// What of a capture is on GitHub is read from the mirror: its segments 1 to n, the records in order,
// the hand they follow settled at the capture's last push; a capture not there has none.
func TestACapturesSegmentsOnGitHubAreReadFromTheMirror(t *testing.T) {
	oldRepo, oldDir := FddsSazRepo, FddsLayersDir
	defer func() { FddsSazRepo, FddsLayersDir = oldRepo, oldDir }()
	origin, _ := fddsTestCaptureRepo(t)
	FddsSazRepo, FddsLayersDir = origin, filepath.Join(t.TempDir(), "layers")
	n, recs, err := fddsDirectMirror("fiddler-20261218-134803")
	if err != nil || n < 2 || len(recs) == 0 {
		t.Fatalf("the capture on GitHub: %d segments, %d records, %v", n, len(recs), err)
	}
	if settled, events := fddsHandSettledIn(recs); !settled || events == 0 {
		t.Fatalf("its hand: settled %v, %d events", settled, events)
	}
	if n, _, err := fddsDirectMirror("fiddler-20990101-000000"); err != nil || n != 0 {
		t.Fatalf("a capture not on GitHub: %d %v", n, err)
	}
}

// The last of a capture's segments on GitHub is the greatest number among them, numbers missing or
// not: PC1 does not push every segment it seals.
func TestTheLastOfACapturesSegmentsOnGitHubIsItsGreatest(t *testing.T) {
	files := "fiddler-x/s0000/seg000001.saz\nfiddler-x/s0000/seg000004.saz\nfiddler-x/s0113/seg011362.saz\nfiddler-x/README\n"
	if n, most := fddsDirectLastOnGitHub(files); n != 3 || most != 11362 {
		t.Fatalf("%d segments, the last %d", n, most)
	}
	if n, most := fddsDirectLastOnGitHub(""); n != 0 || most != 0 {
		t.Fatalf("none: %d %d", n, most)
	}
}
