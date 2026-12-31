package kernel

import (
	"archive/zip"
	"bytes"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"google.golang.org/adk/v2/net/fiddler"
)

func fddsTestTap(t *testing.T) []any {
	t.Helper()
	f, err := os.Open("../net/nnmj/testdata/1215_game.tap")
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

// fddsTestSegments (cmd/fddsgame's writeSegments) seals the records as PC1's sender pushes them: each segment every session seen so
// far and, for each, only the frames since the segment before — k frames a segment.
func fddsTestSegments(t *testing.T, dir string, recs []any, k int) int {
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

// fddsTestCaptureRepo: a bare repository whose main has the 1215 hand pushed segment by segment, a
// commit each, as PC1 pushes it; the commits in order.
func fddsTestCaptureRepo(t *testing.T) (origin string, commits []string) {
	t.Helper()
	tmp := t.TempDir()
	git := func(dir string, a ...string) string {
		t.Helper()
		out, err := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@t"}, a...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", a, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	origin, work, all := filepath.Join(tmp, "o.git"), filepath.Join(tmp, "pc1"), filepath.Join(tmp, "all")
	exec.Command("git", "init", "-q", "--bare", "-b", "main", origin).Run()
	exec.Command("git", "-C", origin, "config", "uploadpack.allowAnySHA1InWant", "true").Run()
	exec.Command("git", "clone", "-q", origin, work).Run()
	os.MkdirAll(all, 0o755)
	n := fddsTestSegments(t, all, fddsTestTap(t), 7)
	// an older capture already in the repository, as on main: its name first in the tree
	old := filepath.Join(work, "fiddler-20261218-120000", "s0000")
	os.MkdirAll(old, 0o755)
	b1, _ := os.ReadFile(filepath.Join(all, "seg000001.saz"))
	os.WriteFile(filepath.Join(old, "seg000001.saz"), b1, 0o644)
	git(work, "add", ".")
	git(work, "commit", "-q", "-m", "an older capture")
	git(work, "push", "-q", "origin", "HEAD:main")
	capDir := filepath.Join(work, "fiddler-20261218-134803", "s0000")
	os.MkdirAll(capDir, 0o755)
	for i := 1; i <= n; i++ {
		name := fmt.Sprintf("seg%06d.saz", i)
		b, _ := os.ReadFile(filepath.Join(all, name))
		os.WriteFile(filepath.Join(capDir, name), b, 0o644)
		git(work, "add", ".")
		git(work, "commit", "-q", "-m", "seg")
		git(work, "push", "-q", "origin", "HEAD:main")
		commits = append(commits, git(work, "rev-parse", "HEAD"))
	}
	return origin, commits
}

// The mirror follows main as PC1 pushes it, and the hand at a commit an answer names is read from it
// — fetched by its sha when the mirror has gone past it, or has not come to it — as the decoder reads
// it: a decision pending part way, the settlement at the end.
func TestTheLiveMirrorReadsTheHandAtACommit(t *testing.T) {
	origin, commits := fddsTestCaptureRepo(t)
	oldRepo, oldDir := FddsSazRepo, FddsLayersDir
	defer func() {
		FddsSazRepo, FddsLayersDir = oldRepo, oldDir
		fddsLive.fetched, fddsLive.hands, fddsLive.order = "", nil, nil
	}()
	FddsSazRepo, FddsLayersDir = origin, filepath.Join(t.TempDir(), "layers")
	last := commits[len(commits)-1]
	h, full, err := fddsLiveHand(last[:7])
	if err != nil || full != last || !h.Settled || h.Deals == 0 {
		t.Fatalf("the hand's last commit: %v %s settled %v deals %d", err, full, h != nil && h.Settled, h.Deals)
	}
	pendingAt := ""
	for _, c := range commits {
		h, _, err := fddsLiveHand(c)
		if err != nil {
			t.Fatal(err)
		}
		if h.Pending != "" && !h.Settled {
			pendingAt = c
			break
		}
	}
	if pendingAt == "" {
		t.Fatalf("no decision pending at any commit")
	}
	hits := fddsLive.hits
	if _, _, err := fddsLiveHand(last); err != nil || fddsLive.hits != hits+1 {
		t.Fatalf("a hand read before not given from the cache: %v, hits %d -> %d", err, hits, fddsLive.hits)
	}
	fddsLiveMoved(last)
	for i := 0; i < 50; i++ {
		fddsLive.mu.Lock()
		got := fddsLive.fetched
		fddsLive.mu.Unlock()
		if got == last {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("main moved and the mirror did not follow")
}

// The mirror is a directory of its own, not the layers' .live checkout whose git it ran into.
func TestTheMirrorIsNotTheLayersCheckout(t *testing.T) {
	old := FddsLayersDir
	defer func() { FddsLayersDir = old }()
	FddsLayersDir = "/root/fdds_layers"
	if d := fddsLiveDir(); d == FddsLayersDir+".live" || d != "/root/fdds_layers.mirror" {
		t.Fatalf("the mirror: %s", d)
	}
}

// The state line at a commit is the decoder's line of the hand there, its capture the newest and its
// segments those on GitHub.
func TestTheStateLineAtACommitIsTheDecodersLine(t *testing.T) {
	oldRepo, oldDir := FddsSazRepo, FddsLayersDir
	defer func() { FddsSazRepo, FddsLayersDir = oldRepo, oldDir; fddsLive.hands, fddsLive.order = nil, nil }()
	origin, commits := fddsTestCaptureRepo(t)
	FddsSazRepo, FddsLayersDir = origin, filepath.Join(t.TempDir(), "layers")
	l := fddsLiveState(commits[len(commits)-1])
	if !strings.HasPrefix(l, "capture=fiddler-20261218-134803 segments=") || !strings.Contains(l, " settled=true") || strings.Contains(l, " events=0 ") {
		t.Fatalf("%s", l)
	}
	if l := fddsLiveState("0000000000000000000000000000000000000000"); l != "-" {
		t.Fatalf("a commit not there: %s", l)
	}
}
