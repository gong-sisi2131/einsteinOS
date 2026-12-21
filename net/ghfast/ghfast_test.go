package ghfast

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

const tok = "ghp_testtokentesttokentesttokentest0001"

// fake is the part of GitHub's API this client uses, with the requests it saw.
type fake struct {
	mu       sync.Mutex
	refs     map[string]string
	commits  map[string][]map[string]any // branch -> newest first
	seen     []string
	inputs   []map[string]any
	etag     string
	staleFor int // the next n commit mutations answer that the head moved
	limit    bool
	n        int
}

func newFake() *fake {
	return &fake{refs: map[string]string{"main": "aaaa000000000000000000000000000000000000"}, commits: map[string][]map[string]any{}, etag: `"e1"`}
}

func (f *fake) server(t *testing.T) (*httptest.Server, *Client) {
	srv := httptest.NewServer(http.HandlerFunc(f.handle))
	t.Cleanup(srv.Close)
	c, err := New("https://gong:"+tok+"@github.com/o/r", Options{APIBase: srv.URL, MaxPerMin: 5, MaxPerHour: 100})
	if err != nil {
		t.Fatal(err)
	}
	return srv, c
}

func (f *fake) handle(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.seen = append(f.seen, r.Method+" "+r.URL.RequestURI())
	if r.Header.Get("Authorization") != "Bearer "+tok {
		w.WriteHeader(401)
		return
	}
	if f.limit {
		w.Header().Set("Retry-After", "7")
		w.WriteHeader(403)
		io.WriteString(w, `{"message":"You have exceeded a secondary rate limit"}`)
		return
	}
	body, _ := io.ReadAll(r.Body)
	p := r.URL.Path
	switch {
	case p == "/rate_limit":
		io.WriteString(w, `{}`)
	case strings.HasPrefix(p, "/repos/o/r/git/ref/heads/"):
		b := strings.TrimPrefix(p, "/repos/o/r/git/ref/heads/")
		if sha, ok := f.refs[b]; ok {
			io.WriteString(w, `{"object":{"sha":"`+sha+`"}}`)
		} else {
			w.WriteHeader(404)
		}
	case p == "/graphql":
		var q struct {
			Variables struct{ Input map[string]any }
		}
		json.Unmarshal(body, &q)
		f.inputs = append(f.inputs, q.Variables.Input)
		br := q.Variables.Input["branch"].(map[string]any)["branchName"].(string)
		if f.staleFor > 0 {
			f.staleFor--
			f.refs[br] = "bbbb000000000000000000000000000000000000"
		}
		if q.Variables.Input["expectedHeadOid"] != f.refs[br] {
			io.WriteString(w, `{"errors":[{"message":"Expected branch to point to \"x\" but it did not. Pull and try again."}]}`)
			return
		}
		f.n++
		oid := strings.Repeat(string(rune('c'+f.n)), 40)
		f.refs[br] = oid
		msg := q.Variables.Input["message"].(map[string]any)["headline"].(string)
		f.commits[br] = append([]map[string]any{{"sha": oid, "commit": map[string]any{"message": msg, "committer": map[string]any{"date": "2026-12-18T12:00:00Z"}}}}, f.commits[br]...)
		io.WriteString(w, `{"data":{"createCommitOnBranch":{"commit":{"oid":"`+oid+`"}}}}`)
	case strings.HasPrefix(p, "/repos/o/r/git/refs/heads/") && r.Method == "PATCH":
		b := strings.TrimPrefix(p, "/repos/o/r/git/refs/heads/")
		if _, ok := f.refs[b]; !ok {
			w.WriteHeader(422)
			io.WriteString(w, `{"message":"Reference does not exist"}`)
			return
		}
		var in struct {
			SHA   string
			Force bool
		}
		json.Unmarshal(body, &in)
		if !in.Force {
			w.WriteHeader(422)
			return
		}
		f.refs[b] = in.SHA
		io.WriteString(w, `{}`)
	case p == "/repos/o/r/git/refs" && r.Method == "POST":
		var in struct{ Ref, SHA string }
		json.Unmarshal(body, &in)
		f.refs[strings.TrimPrefix(in.Ref, "refs/heads/")] = in.SHA
		w.WriteHeader(201)
		io.WriteString(w, `{}`)
	case p == "/repos/o/r/commits":
		b := r.URL.Query().Get("sha")
		cs, ok := f.commits[b]
		if !ok {
			w.WriteHeader(404)
			return
		}
		if r.Header.Get("If-None-Match") == f.etag {
			w.WriteHeader(304)
			return
		}
		w.Header().Set("ETag", f.etag)
		json.NewEncoder(w).Encode(cs)
	case strings.HasPrefix(p, "/repos/o/r/git/commits/"):
		io.WriteString(w, `{"sha":"`+strings.TrimPrefix(p, "/repos/o/r/git/commits/")+`","message":"fiddler-x s0001/seg000100.saz canvas=1726x971+85","committer":{"date":"2026-12-18T12:00:03Z"}}`)
	default:
		w.WriteHeader(404)
	}
}

func ctx() context.Context {
	c, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	time.AfterFunc(10*time.Second, cancel)
	return c
}

func TestParseRepo(t *testing.T) {
	for _, tc := range []struct{ in, o, r, tk string }{
		{"https://gong:ghp_abc@github.com/gong/dds_einsteinOS", "gong", "dds_einsteinOS", "ghp_abc"},
		{"https://github.com/gong/dds_einsteinOS.git", "gong", "dds_einsteinOS", ""},
		{"https://x-access-token:ghp_t@github.com/a/b.git", "a", "b", "ghp_t"},
		{"git@github.com:a/b.git", "a", "b", ""},
	} {
		o, r, tk, err := ParseRepo(tc.in)
		if err != nil || o != tc.o || r != tc.r || tk != tc.tk {
			t.Errorf("ParseRepo(%q) = %q %q %q %v", Redact(tc.in), o, r, tk, err)
		}
	}
	if _, _, _, err := ParseRepo("https://github.com/onlyowner"); err == nil {
		t.Error("owner alone taken for a repository")
	}
}

func TestRedact(t *testing.T) {
	if got := Redact("https://u:" + tok + "@github.com/o/r"); strings.Contains(got, tok) {
		t.Errorf("token left in %q", got)
	}
}

func TestCommitFilesKeepsHeadAndSendsFile(t *testing.T) {
	f := newFake()
	_, c := f.server(t)
	data := []byte("saz\x00bytes\xff")
	oid, err := c.CommitFiles(ctx(), "main", "cap s0001/seg000100.saz canvas=1x2+3", []File{{Path: "cap/s0001/seg000100.saz", Data: data}})
	if err != nil || oid == "" {
		t.Fatal(oid, err)
	}
	// the head read once, the commit made on it; the second commit needs no read
	if _, err := c.CommitFiles(ctx(), "main", "second", []File{{Path: "cap/s0001/seg000101.saz", Data: data}}); err != nil {
		t.Fatal(err)
	}
	reads := 0
	for _, s := range f.seen {
		if strings.HasPrefix(s, "GET /repos/o/r/git/ref/heads/main") {
			reads++
		}
	}
	if reads != 1 {
		t.Errorf("head read %d times for two commits, want 1: %v", reads, f.seen)
	}
	in := f.inputs[0]
	if in["expectedHeadOid"] != "aaaa000000000000000000000000000000000000" {
		t.Errorf("expectedHeadOid %v", in["expectedHeadOid"])
	}
	add := in["fileChanges"].(map[string]any)["additions"].([]any)[0].(map[string]any)
	got, _ := base64.StdEncoding.DecodeString(add["contents"].(string))
	if add["path"] != "cap/s0001/seg000100.saz" || string(got) != string(data) {
		t.Errorf("file sent: %v %q", add["path"], got)
	}
	if f.inputs[1]["expectedHeadOid"] != oid {
		t.Errorf("second commit not on the first: %v want %v", f.inputs[1]["expectedHeadOid"], oid)
	}
	if in["message"].(map[string]any)["headline"] != "cap s0001/seg000100.saz canvas=1x2+3" {
		t.Errorf("headline %v", in["message"])
	}
}

func TestCommitFilesMeetsAnotherPusher(t *testing.T) {
	f := newFake()
	_, c := f.server(t)
	if _, err := c.CommitFiles(ctx(), "main", "one", []File{{Path: "a", Data: []byte("1")}}); err != nil {
		t.Fatal(err)
	}
	f.staleFor = 1 // another pusher moves main before the next commit lands
	oid, err := c.CommitFiles(ctx(), "main", "two", []File{{Path: "b", Data: []byte("2")}})
	if err != nil || oid == "" {
		t.Fatalf("not retried on the new head: %v", err)
	}
	if f.refs["main"] != oid {
		t.Error("main not at the commit made")
	}
}

func TestCommitFilesTooLarge(t *testing.T) {
	f := newFake()
	_, c := f.server(t)
	old := MaxFile
	MaxFile = 10
	defer func() { MaxFile = old }()
	if _, err := c.CommitFiles(ctx(), "main", "big", []File{{Path: "a", Data: make([]byte, 11)}}); !errors.Is(err, ErrTooLarge) {
		t.Errorf("got %v", err)
	}
	if len(f.seen) != 0 {
		t.Error("a request made for a file too large")
	}
}

func TestSetRefMovesAndMakes(t *testing.T) {
	f := newFake()
	_, c := f.server(t)
	f.refs["hand"] = "dddd000000000000000000000000000000000000"
	if err := c.SetRef(ctx(), "hand", "eeee000000000000000000000000000000000000"); err != nil || f.refs["hand"][:4] != "eeee" {
		t.Fatal(err, f.refs["hand"])
	}
	delete(f.refs, "hand")
	if err := c.SetRef(ctx(), "hand", "ffff000000000000000000000000000000000000"); err != nil || f.refs["hand"][:4] != "ffff" {
		t.Fatal("not made:", err, f.refs["hand"])
	}
}

func TestCommitsETagGivesNothingNewAs304(t *testing.T) {
	f := newFake()
	_, c := f.server(t)
	if cs, changed, err := c.Commits(ctx(), "answers", 30); err != nil || len(cs) != 0 || !changed {
		t.Fatalf("no branch: %v %v %v", cs, changed, err)
	}
	f.commits["answers"] = []map[string]any{{"sha": strings.Repeat("a", 40), "commit": map[string]any{"message": "aaaaaaa 8p\n\nbody", "committer": map[string]any{"date": "2026-12-18T12:00:00Z"}}}}
	cs, changed, err := c.Commits(ctx(), "answers", 30)
	if err != nil || !changed || len(cs) != 1 || cs[0].Message != "aaaaaaa 8p\n\nbody" || cs[0].Time.IsZero() {
		t.Fatalf("first read: %+v %v %v", cs, changed, err)
	}
	cs2, changed, err := c.Commits(ctx(), "answers", 30)
	if err != nil || changed || len(cs2) != 1 {
		t.Fatalf("second read should be 304 with the last answer: %+v %v %v", cs2, changed, err)
	}
	f.etag = `"e2"`
	f.commits["answers"] = append([]map[string]any{{"sha": strings.Repeat("b", 40), "commit": map[string]any{"message": "bbbbbbb 9m", "committer": map[string]any{"date": "2026-12-18T12:00:05Z"}}}}, f.commits["answers"]...)
	cs3, changed, err := c.Commits(ctx(), "answers", 30)
	if err != nil || !changed || len(cs3) != 2 || cs3[0].SHA[0] != 'b' {
		t.Fatalf("after a change: %+v %v %v", cs3, changed, err)
	}
}

func TestRateLimitFailsFastAfterOnce(t *testing.T) {
	f := newFake()
	_, c := f.server(t)
	f.limit = true
	_, err := c.CommitFiles(ctx(), "main", "x", []File{{Path: "a", Data: []byte("1")}})
	var le *LimitError
	if !errors.As(err, &le) || le.After != 7*time.Second {
		t.Fatalf("got %v", err)
	}
	n := len(f.seen)
	if _, _, err := c.Commits(ctx(), "answers", 5); !errors.As(err, &le) {
		t.Fatalf("not kept: %v", err)
	}
	if len(f.seen) != n {
		t.Error("a request went out while the pause was kept")
	}
}

func TestBudgetStopsBeforeGitHubDoes(t *testing.T) {
	f := newFake()
	_, c := f.server(t) // five a minute
	var err error
	made := 0
	for i := 0; i < 8; i++ {
		if _, err = c.CommitFiles(ctx(), "main", "x", []File{{Path: "a", Data: []byte{byte(i)}}}); err != nil {
			break
		}
		made++
	}
	if !errors.Is(err, ErrBudget) || made != 5 {
		t.Fatalf("made %d, then %v", made, err)
	}
	if m, h := c.Budget(); m != 5 || h != 5 {
		t.Errorf("budget %d/%d", m, h)
	}
}

func TestErrorsCarryNoToken(t *testing.T) {
	c, err := New("https://u:"+tok+"@github.com/o/r", Options{APIBase: "http://127.0.0.1:1", Timeout: 500 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	err = c.Warm(ctx())
	if err == nil || strings.Contains(err.Error(), tok) {
		t.Fatalf("want a connection error without the token, got %v", err)
	}
}

func TestCommitInfoKept(t *testing.T) {
	f := newFake()
	_, c := f.server(t)
	for i := 0; i < 3; i++ {
		ci, err := c.CommitInfo(ctx(), strings.Repeat("a", 40))
		if err != nil || !strings.Contains(ci.Message, "canvas=1726x971+85") || ci.Time.IsZero() {
			t.Fatal(ci, err)
		}
	}
	n := 0
	for _, s := range f.seen {
		if strings.Contains(s, "/git/commits/") {
			n++
		}
	}
	if n != 1 {
		t.Errorf("commit read %d times", n)
	}
}
