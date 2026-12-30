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
