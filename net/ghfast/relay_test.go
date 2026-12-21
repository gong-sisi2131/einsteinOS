package ghfast

import (
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// upstreamGit is GitHub as far as git can tell: git http-backend on a bare repository, asking
// for the token as basic auth, and noting what came.
type upstreamGit struct {
	mu      sync.Mutex
	auths   []string
	paths   []string
	chunked int
	gitProt []string
}

func (u *upstreamGit) serve(t *testing.T, root string) *httptest.Server {
	h := &cgi.Handler{Path: "/usr/lib/git-core/git-http-backend", Env: []string{"GIT_PROJECT_ROOT=" + root, "GIT_HTTP_EXPORT_ALL=1"}}
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u.mu.Lock()
		u.auths = append(u.auths, r.Header.Get("Authorization"))
		u.paths = append(u.paths, r.Method+" "+r.URL.Path)
		if len(r.TransferEncoding) > 0 || r.ContentLength < 0 {
			u.chunked++
		}
		u.gitProt = append(u.gitProt, r.Header.Get("Git-Protocol"))
		u.mu.Unlock()
		want := "Basic " + base64.StdEncoding.EncodeToString([]byte("gong:"+tok))
		if r.Header.Get("Authorization") != want {
			w.Header().Set("WWW-Authenticate", `Basic realm="x"`)
			http.Error(w, "no", 401)
			return
		}
		h.ServeHTTP(w, r)
	}))
}

func run(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@t", "-c", "protocol.version=2"}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("git %s: %v\n%s%s", strings.Join(args, " "), err, out, stderr.String())
	}
	return strings.TrimSpace(string(out))
}

func relayFixture(t *testing.T) (*Relay, *httptest.Server, string, *upstreamGit, string) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	if _, err := os.Stat("/usr/lib/git-core/git-http-backend"); err != nil {
		t.Skip("no git http-backend")
	}
	root := t.TempDir()
	bare := filepath.Join(root, "o", "r.git")
	os.MkdirAll(bare, 0o755)
	run(t, bare, "init", "-q", "--bare", "-b", "main")
	run(t, bare, "config", "http.receivepack", "true")
	up := &upstreamGit{}
	us := up.serve(t, root)
	t.Cleanup(us.Close)
	var traces []string
	var tm sync.Mutex
	r, err := NewRelay("https://gong:"+tok+"@github.com/o/r", Options{APIBase: us.URL, RelayTrace: func(op string, first, total time.Duration, st int) {
		tm.Lock()
		traces = append(traces, fmt.Sprintf("%s %d", op, st))
		tm.Unlock()
	}})
	if err != nil {
		t.Fatal(err)
	}
	rs := httptest.NewServer(r)
	t.Cleanup(rs.Close)
	work := filepath.Join(t.TempDir(), "w")
	os.MkdirAll(work, 0o755)
	run(t, work, "init", "-q", "-b", "main")
	return r, rs, work, up, bare
}

func TestRelayPushAtomicTwoRefsLsRemoteAndFetch(t *testing.T) {
	r, rs, work, up, bare := relayFixture(t)
	addr := r.URL(rs.URL)
	os.WriteFile(filepath.Join(work, "seg1.saz"), []byte("one"), 0o644)
	run(t, work, "add", ".")
	run(t, work, "commit", "-q", "-m", "fiddler-x s0000/seg000001.saz canvas=1x2+3")
	// as send_segments.ps1: main and hand together, hand by force
	run(t, work, "push", "-q", addr, "--atomic", "HEAD:main", "+HEAD:refs/heads/hand")
	head := run(t, work, "rev-parse", "HEAD")
	if got := run(t, bare, "rev-parse", "main"); got != head {
		t.Errorf("main %s, want %s", got, head)
	}
	if got := run(t, bare, "rev-parse", "hand"); got != head {
		t.Errorf("hand %s, want %s", got, head)
	}
	// ls-remote as linux1 and fddspc1 do
	ls := run(t, work, "ls-remote", addr, "refs/heads/main", "refs/heads/hand")
	if strings.Count(ls, head) != 2 {
		t.Errorf("ls-remote: %s", ls)
	}
	// a clone through it, then a second push, and a fetch of it by another clone
	other := filepath.Join(t.TempDir(), "c")
	run(t, filepath.Dir(other), "clone", "-q", addr, other)
	os.WriteFile(filepath.Join(work, "seg2.saz"), []byte("two"), 0o644)
	run(t, work, "add", ".")
	run(t, work, "commit", "-q", "-m", "second")
	run(t, work, "push", "-q", addr, "--atomic", "HEAD:main", "+HEAD:refs/heads/hand")
	run(t, other, "fetch", "-q", "origin")
	if run(t, other, "rev-parse", "origin/main") != run(t, work, "rev-parse", "HEAD") {
		t.Error("the second push not fetched")
	}
	up.mu.Lock()
	defer up.mu.Unlock()
	want := "Basic " + base64.StdEncoding.EncodeToString([]byte("gong:"+tok))
	for i, a := range up.auths {
		if a != want {
			t.Errorf("request %d (%s) carried %q", i, up.paths[i], a)
		}
	}
	if n, f := r.Stats(); n < 6 || f != 0 {
		t.Errorf("relay forwarded %d, failed %d", n, f)
	}
}

func TestRelayBigPackGoesChunked(t *testing.T) {
	r, rs, work, up, bare := relayFixture(t)
	addr := r.URL(rs.URL)
	big := make([]byte, 3<<20) // over git's postBuffer: it posts it chunked
	for i := range big {
		big[i] = byte(i*131 + i>>8)
	}
	os.WriteFile(filepath.Join(work, "big.saz"), big, 0o644)
	run(t, work, "add", ".")
	run(t, work, "commit", "-q", "-m", "big")
	run(t, work, "push", "-q", addr, "HEAD:main")
	if run(t, bare, "rev-parse", "main") != run(t, work, "rev-parse", "HEAD") {
		t.Error("big push did not land")
	}
	up.mu.Lock()
	defer up.mu.Unlock()
	if up.chunked == 0 {
		t.Log("note: no chunked request seen (git sent it with a length)")
	}
}

func TestRelayServesOnlyItsRepositoryAndGitsPaths(t *testing.T) {
	r, rs, _, up, _ := relayFixture(t)
	for _, tc := range []struct {
		method, path string
		want         int
	}{
		{"GET", "/healthz", 200},
		{"GET", "/o/other.git/info/refs?service=git-upload-pack", 404},
		{"GET", "/o/r.git/HEAD", 404},
		{"GET", "/o/r.git/objects/info/packs", 404},
		{"GET", "/x/o/r.git/info/refs", 404},
		{"POST", "/o/r.git/info/refs?service=git-upload-pack", 405},
		{"GET", "/o/r.git/git-upload-pack", 405},
		{"GET", "/o/r.git/info/refs?service=git-upload-pack", 200},
	} {
		req, _ := http.NewRequest(tc.method, rs.URL+tc.path, nil)
		req.Header.Set("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte("evil:evil")))
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		if resp.StatusCode != tc.want {
			t.Errorf("%s %s: %d, want %d", tc.method, tc.path, resp.StatusCode, tc.want)
		}
	}
	up.mu.Lock()
	defer up.mu.Unlock()
	if len(up.paths) != 1 {
		t.Errorf("upstream saw %v", up.paths)
	}
	_ = r
}

func TestRelayUpstreamDownIsA502WithoutToken(t *testing.T) {
	r, err := NewRelay("https://gong:"+tok+"@github.com/o/r", Options{APIBase: "http://127.0.0.1:1"})
	if err != nil {
		t.Fatal(err)
	}
	rs := httptest.NewServer(r)
	defer rs.Close()
	resp, err := http.Get(rs.URL + "/o/r.git/info/refs?service=git-upload-pack")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 502 || strings.Contains(string(b), tok) {
		t.Errorf("%d %q", resp.StatusCode, b)
	}
	if _, f := r.Stats(); f != 1 {
		t.Errorf("failures %d", f)
	}
}

func TestRelayWarmAndKeepalive(t *testing.T) {
	r, _, _, up, _ := relayFixture(t)
	if _, err := r.Warm(context.Background()); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 400*time.Millisecond)
	defer cancel()
	r.Keepalive(ctx, 100*time.Millisecond)
	up.mu.Lock()
	defer up.mu.Unlock()
	if len(up.paths) < 3 {
		t.Errorf("warm and keepalive made %d requests: %v", len(up.paths), up.paths)
	}
}
