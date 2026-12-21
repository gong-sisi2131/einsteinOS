package fddsanswers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"google.golang.org/adk/v2/net/ghfast"
)

// gitAsAPI serves a bare repository's branches the way GitHub's API gives them, from git itself, so
// that the API's reading and git's are held to the same commits.
func gitAsAPI(t *testing.T, bare string, hits *atomic.Int64) *httptest.Server {
	g := func(a ...string) string {
		out, err := exec.Command("git", append([]string{"-C", bare}, a...)...).Output()
		if err != nil {
			return ""
		}
		return strings.TrimSpace(string(out))
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		switch {
		case r.URL.Path == "/repos/o/r/commits":
			b := r.URL.Query().Get("sha")
			head := g("rev-parse", "--verify", "-q", "refs/heads/"+b)
			if head == "" {
				w.WriteHeader(404)
				return
			}
			et := `"` + head + `"`
			if r.Header.Get("If-None-Match") == et {
				w.WriteHeader(304)
				return
			}
			w.Header().Set("ETag", et)
			var cs []map[string]any
			for _, sha := range strings.Fields(g("rev-list", "--max-count=30", head)) {
				cs = append(cs, map[string]any{"sha": sha, "commit": map[string]any{
					"message":   g("log", "-1", "--format=%B", sha),
					"committer": map[string]any{"date": g("log", "-1", "--format=%cI", sha)},
				}})
			}
			json.NewEncoder(w).Encode(cs)
		case strings.HasPrefix(r.URL.Path, "/repos/o/r/git/commits/"):
			sha := strings.TrimPrefix(r.URL.Path, "/repos/o/r/git/commits/")
			json.NewEncoder(w).Encode(map[string]any{"sha": sha, "message": g("log", "-1", "--format=%B", sha),
				"committer": map[string]any{"date": g("log", "-1", "--format=%cI", sha)}})
		default:
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

// The API's read mails what git's mails, line for line, with the same times and the same hook calls
// — and a step with nothing new is a 304, not a fetch.
func TestAPIReadMailsWhatGitMails(t *testing.T) {
	tmp := t.TempDir()
	origin, pc1 := filepath.Join(tmp, "o.git"), filepath.Join(tmp, "pc1")
	run := func(env []string, dir string, a ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@t"}, a...)...)
		cmd.Env = append(os.Environ(), env...)
		var se strings.Builder
		cmd.Stderr = &se
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("git %v: %v %s", a, err, se.String())
		}
		return strings.TrimSpace(string(out))
	}
	exec.Command("git", "init", "-q", "--bare", origin).Run()
	run(nil, origin, "config", "uploadpack.allowFilter", "true")
	run(nil, origin, "config", "uploadpack.allowAnySHA1InWant", "true")
	exec.Command("git", "clone", "-q", origin, pc1).Run()
	at := func(s string) []string { return []string{"GIT_COMMITTER_DATE=" + s, "GIT_AUTHOR_DATE=" + s} }
	run(at("2026-12-18T08:48:57Z"), pc1, "commit", "-q", "--allow-empty", "-m", "fiddler-x s0000/seg000017.saz canvas=1920x1000+80")
	seg := run(nil, pc1, "rev-parse", "HEAD")
	run(nil, pc1, "push", "-q", "origin", "HEAD:refs/heads/main")
	run(nil, pc1, "checkout", "-q", "--orphan", "answers")
	run(at("2026-12-18T08:40:00Z"), pc1, "commit", "-q", "--allow-empty", "-m", "answers: the workflow")
	run(nil, pc1, "push", "-q", "origin", "answers")

	var hits atomic.Int64
	srv := gitAsAPI(t, origin, &hits)
	api, err := ghfast.New("https://u:ghp_x@github.com/o/r", ghfast.Options{APIBase: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	var gm, am []string
	var ge, ae []Answer
	gw := &Watcher{Repo: "file://" + origin, Cache: filepath.Join(tmp, "g.git"), Deadline: 10 * time.Second,
		Send: func(s, b string) error { gm = append(gm, s+"\n"+b); return nil }, Each: func(a Answer) { ge = append(ge, a) }}
	aw := &Watcher{Repo: "file://" + origin, Cache: filepath.Join(tmp, "a.git"), Deadline: 10 * time.Second, API: api,
		Send: func(s, b string) error { am = append(am, s+"\n"+b); return nil }, Each: func(a Answer) { ae = append(ae, a) }}
	for _, w := range []*Watcher{gw, aw} {
		if err := w.Step(); err != nil {
			t.Fatal(err)
		}
	}
	if len(gm)+len(am) != 0 {
		t.Fatalf("what was there at the start was mailed: %q %q", gm, am)
	}
	if _, err := os.Stat(filepath.Join(tmp, "a.git")); err == nil {
		t.Error("the API's watcher made a git cache")
	}
	// nothing new: a 304 for the API
	before := hits.Load()
	if err := aw.Step(); err != nil {
		t.Fatal(err)
	}
	if hits.Load() != before+1 {
		t.Errorf("a step with nothing new made %d requests", hits.Load()-before)
	}

	run(at("2026-12-18T08:49:03Z"), pc1, "commit", "-q", "--allow-empty", "-m", seg+" N",
		"-m", "decision c 17 discard\n建议 打 北风；摸到 四条；手牌 字 北风\nstate pending=discard drawn=4s hand=[4s N]")
	run(at("2026-12-18T08:49:30Z"), pc1, "commit", "-q", "--allow-empty", "-m", "not an answer")
	run(at("2026-12-18T08:49:40Z"), pc1, "commit", "-q", "--allow-empty", "-m", seg+" pong")
	run(nil, pc1, "push", "-q", "origin", "answers")
	for _, w := range []*Watcher{gw, aw} {
		if err := w.Step(); err != nil {
			t.Fatal(err)
		}
	}
	if len(gm) != 1 || len(am) != 1 || gm[0] != am[0] {
		t.Fatalf("git mailed %q, the API %q", gm, am)
	}
	if len(ge) != 2 || len(ae) != 2 || ge[0].Seq != ae[0].Seq || ge[0].Drawn != ae[0].Drawn || ge[1].Choice != ae[1].Choice {
		t.Fatalf("each: git %+v, API %+v", ge, ae)
	}
	if !strings.Contains(am[0], "按时") || !strings.Contains(am[0], "超时") {
		t.Errorf("the times against the segment commit are not in %q", am[0])
	}
	// the segment's canvas read through the API too
	if c := aw.segCanvas(seg); c != "1920x1000+80" {
		t.Errorf("canvas %q", c)
	}
	if err := aw.Step(); err != nil || len(am) != 1 {
		t.Fatalf("nothing new, yet mailed: %v %q", err, am)
	}
}

// A failed API read is git's step, and git is read for apiPause before the API is tried again.
func TestAPIFailureFallsBackToGit(t *testing.T) {
	tmp := t.TempDir()
	origin, pc1 := filepath.Join(tmp, "o.git"), filepath.Join(tmp, "pc1")
	run := func(dir string, a ...string) {
		t.Helper()
		if out, err := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@t"}, a...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", a, err, out)
		}
	}
	exec.Command("git", "init", "-q", "--bare", origin).Run()
	run(origin, "config", "uploadpack.allowFilter", "true")
	exec.Command("git", "clone", "-q", origin, pc1).Run()
	run(pc1, "checkout", "-q", "--orphan", "answers")
	run(pc1, "commit", "-q", "--allow-empty", "-m", "answers: the workflow")
	run(pc1, "push", "-q", "origin", "answers")
	bad, _ := ghfast.New("https://u:ghp_x@github.com/o/r", ghfast.Options{APIBase: "http://127.0.0.1:1", Timeout: 300 * time.Millisecond})
	var mails []string
	w := &Watcher{Repo: "file://" + origin, Cache: filepath.Join(tmp, "c.git"), Deadline: time.Second, NoTiming: true, API: bad,
		Send: func(s, b string) error { mails = append(mails, b); return nil }}
	if err := w.Step(); err != nil {
		t.Fatal(err)
	}
	if w.apiOffUntil.IsZero() || !w.started {
		t.Fatalf("not fallen back: off until %v, started %v", w.apiOffUntil, w.started)
	}
	run(pc1, "commit", "-q", "--allow-empty", "-m", "0123456789abcdef0123456789abcdef01234567 8p", "-m", "decision c 3 discard\n建议 打 八筒")
	run(pc1, "push", "-q", "origin", "answers")
	if err := w.Step(); err != nil || len(mails) != 1 || !strings.Contains(mails[0], "建议 打 八筒") {
		t.Fatalf("git's step after the API's failure: %v %q", err, mails)
	}
}
