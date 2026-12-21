package ghfast

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

// The sender as PC1 runs it (fiddler/send_segments.ps1 of the fiddler_dds-relay branch, under
// PowerShell on any system), with git, a relay and GitHub stood in for by git http-backend:
//
//	PWSH=/path/to/pwsh SEND_SEGMENTS_PS1=/path/to/send_segments.ps1 go test -run PS1 ./net/ghfast
//
// Without those it is skipped.
func sazWithHand(t *testing.T, sid int, withHand bool) []byte {
	var b bytes.Buffer
	zw := zip.NewWriter(&b)
	put := func(name, body string) {
		w, _ := zw.Create(name)
		w.Write([]byte(body))
	}
	put("[Content_Types].xml", `<?xml version="1.0" encoding="utf-8" ?><Types/>`)
	put("raw/001_c.txt", "GET /x HTTP/1.1\r\nHost: game.example\r\n\r\n")
	put("raw/001_s.txt", "HTTP/1.1 101 Switching Protocols\r\n\r\n")
	put("raw/001_m.xml", fmt.Sprintf(`<?xml version="1.0"?><Session SID="%d" BitFlags="0"></Session>`, sid))
	if withHand {
		// one binary frame of 6 bytes whose payload's bytes 2-3 are 34, a deal
		frame := string([]byte{0x82, 0x04, 0, 0, 34, 0})
		put("raw/001_w.txt", "\r\nLength: 6\r\nID: 1\r\nTime: 1\r\n\r\n"+frame+"\r\n")
	}
	zw.Close()
	return b.Bytes()
}

func TestPS1SendsThroughTheRelayAndFallsBack(t *testing.T) {
	pwsh, ps1 := os.Getenv("PWSH"), os.Getenv("SEND_SEGMENTS_PS1")
	if pwsh == "" || ps1 == "" {
		t.Skip("PWSH and SEND_SEGMENTS_PS1 not set")
	}
	if _, err := os.Stat("/usr/lib/git-core/git-http-backend"); err != nil {
		t.Skip("no git http-backend")
	}
	root := t.TempDir()
	bare := filepath.Join(root, "o", "r.git")
	os.MkdirAll(bare, 0o755)
	run(t, bare, "init", "-q", "--bare", "-b", "main")
	run(t, bare, "config", "http.receivepack", "true")
	os.MkdirAll(filepath.Join(root, "github.com", "o"), 0o755)
	os.Symlink(bare, filepath.Join(root, "github.com", "o", "r.git")) // origin's path, which holds "github.com/o/r"

	var relayFailing atomic.Bool
	var relayReceives, originReceives atomic.Int64
	be := &cgi.Handler{Path: "/usr/lib/git-core/git-http-backend", Env: []string{"GIT_PROJECT_ROOT=" + root, "GIT_HTTP_EXPORT_ALL=1"}}
	want := "Basic " + base64.StdEncoding.EncodeToString([]byte("gong:"+tok))
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != want {
			w.Header().Set("WWW-Authenticate", `Basic realm="x"`)
			http.Error(w, "no", 401)
			return
		}
		viaRelay := strings.HasPrefix(r.URL.Path, "/o/r.git/")
		if strings.HasSuffix(r.URL.Path, "/git-receive-pack") {
			if viaRelay {
				relayReceives.Add(1)
			} else {
				originReceives.Add(1)
			}
		}
		if viaRelay && relayFailing.Load() && strings.HasSuffix(r.URL.Path, "/git-receive-pack") {
			http.Error(w, "boom", 500)
			return
		}
		be.ServeHTTP(w, r)
	}))
	defer up.Close()
	rel, err := NewRelay("https://gong:"+tok+"@github.com/o/r", Options{APIBase: up.URL})
	if err != nil {
		t.Fatal(err)
	}
	rs := httptest.NewServer(rel)

	work := filepath.Join(t.TempDir(), "w")
	os.MkdirAll(work, 0o755)
	run(t, work, "init", "-q", "-b", "main")
	run(t, work, "remote", "add", "origin", strings.Replace(up.URL, "http://", "http://gong:"+tok+"@", 1)+"/github.com/o/r.git")
	run(t, work, "commit", "-q", "--allow-empty", "-m", "root")
	run(t, work, "push", "-q", "origin", "HEAD:main")

	caps := t.TempDir()
	send := func(seq int, relayURL string, hand bool) string {
		capDir := filepath.Join(caps, "fiddler-20261218-000000")
		os.MkdirAll(capDir, 0o755)
		os.WriteFile(filepath.Join(capDir, fmt.Sprintf("seg%06d.saz", seq)), sazWithHand(t, seq, hand), 0o644)
		args := []string{"-NoProfile", "-File", ps1, "-Root", caps, "-GitRepo", work, "-UntilIdle", "1"}
		if relayURL != "" {
			args = append(args, "-Relay", relayURL)
		}
		cmd := exec.Command(pwsh, args...)
		cmd.Env = append(os.Environ(), "DOTNET_SYSTEM_GLOBALIZATION_INVARIANT=1", "GIT_TERMINAL_PROMPT=0")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("send_segments: %v\n%s", err, out)
		}
		return string(out)
	}
	head := func(ref string) string { return run(t, bare, "rev-parse", ref) }

	// 1. the relay answers: the push goes through it, main and hand to one commit
	out := send(1, rs.URL, true)
	if relayReceives.Load() != 1 || originReceives.Load() != 1 { // origin's: the test's own root push
		t.Fatalf("receive-pack through the relay %d, to origin %d\n%s", relayReceives.Load(), originReceives.Load(), out)
	}
	if !strings.Contains(out, "through the relay") {
		t.Errorf("the sender did not say it uses the relay:\n%s", out)
	}
	if head("main") != head("hand") {
		t.Errorf("hand %s is not main %s", head("hand"), head("main"))
	}
	if msg := run(t, bare, "log", "-1", "--format=%s", "main"); msg != "fiddler-20261218-000000 s0000/seg000001.saz" {
		t.Errorf("commit message %q", msg)
	}
	if files := run(t, bare, "ls-tree", "-r", "--name-only", "main"); !strings.Contains(files, "fiddler-20261218-000000/s0000/seg000001.saz") {
		t.Errorf("tree %q", files)
	}

	// 2. no relay (its port closed): origin, with nothing said of a failure
	rs.Close()
	before := originReceives.Load()
	out = send(2, rs.URL, false)
	if originReceives.Load() != before+1 || strings.Contains(out, "the relay failed") {
		t.Fatalf("with no relay: origin received %d, output:\n%s", originReceives.Load()-before, out)
	}
	if !strings.Contains(out, "send_segments: pushing to origin") {
		t.Errorf("the destination was not said:\n%s", out)
	}
	if !strings.Contains(run(t, bare, "log", "-1", "--format=%s", "main"), "seg000002.saz") {
		t.Error("segment 2 not on main")
	}

	// 3. the relay answers but its push fails: said, and origin at once
	rs = httptest.NewServer(rel)
	defer rs.Close()
	relayFailing.Store(true)
	before = originReceives.Load()
	out = send(3, rs.URL, true)
	if !strings.Contains(out, "the relay failed") || originReceives.Load() != before+1 {
		t.Fatalf("relay failing: origin received %d, output:\n%s", originReceives.Load()-before, out)
	}
	if head("main") != head("hand") || !strings.Contains(run(t, bare, "log", "-1", "--format=%s", "main"), "seg000003.saz") {
		t.Error("segment 3 not on main and hand")
	}
	// the local clone and the repository agree, with no segment twice
	if n := strings.Count(run(t, bare, "ls-tree", "-r", "--name-only", "main"), "seg00000"); n != 3 {
		t.Errorf("%d segment files on main, want 3", n)
	}
}
