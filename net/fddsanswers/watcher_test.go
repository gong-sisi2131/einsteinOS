package fddsanswers

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Answers pushed after the watcher starts are mailed, one mail a step, each line the advice and the
// answer's time against its segment commit's; what was there at its start, and commits that are not
// answers, are not.
func TestAnswersPushedAreMailedWithTheirAdviceAndTime(t *testing.T) {
	tmp := t.TempDir()
	origin, pc1 := filepath.Join(tmp, "o.git"), filepath.Join(tmp, "pc1")
	run := func(env []string, dir string, a ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@t"}, a...)...)
		cmd.Env = append(os.Environ(), env...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", a, err, out)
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

	var mails []string
	w := &Watcher{Repo: "file://" + origin, Cache: filepath.Join(tmp, "cache.git"), Deadline: 10 * time.Second,
		Send: func(s, b string) error { mails = append(mails, s+"\n"+b); return nil }}
	if err := w.Step(); err != nil || len(mails) != 0 {
		t.Fatalf("start: %v %q", err, mails)
	}
	run(at("2026-12-18T08:49:03Z"), pc1, "commit", "-q", "--allow-empty", "-m", seg+" N",
		"-m", "decision c 17 discard\n建议 打 北风；摸到 四条；手牌 字 北风\nstate pending=discard drawn=4s hand=[4s N]\nby: kernel")
	run(at("2026-12-18T08:49:30Z"), pc1, "commit", "-q", "--allow-empty", "-m", "not an answer")
	run(at("2026-12-18T08:49:40Z"), pc1, "commit", "-q", "--allow-empty", "-m", seg+" pong")
	run(nil, pc1, "push", "-q", "origin", "answers")
	var each []Answer
	w.Each = func(a Answer) { each = append(each, a) }
	if err := w.Step(); err != nil {
		t.Fatal(err)
	}
	if len(each) != 2 || each[0].Seq != "17" || each[0].Kind != "discard" || each[0].Drawn != "4s" || len(each[0].Hand) != 2 || each[1].Choice != "pong" || each[0].By != "kernel" || each[1].By != "" {
		t.Fatalf("each: %+v", each)
	}
	want := "fdds 建议 打 北风（2 个决策）\n建议 打 北风；摸到 四条；手牌 字 北风；从左数第1张 中心=(1229.0,967.9)｜6s 按时\npong｜43s 超时\n"
	if len(mails) != 1 || mails[0] != want {
		t.Fatalf("mails: %q", mails)
	}
	if err := w.Step(); err != nil || len(mails) != 1 {
		t.Fatalf("nothing new, yet mailed: %v %q", err, mails)
	}
	if c := w.segCanvas(seg); c != "1920x1000+80" {
		t.Fatalf("the segment's canvas: %q", c)
	}
	// the window measured now (PC1) comes first, the segment's next
	if c := w.canvasFor(seg); c != "1920x1000+80" {
		t.Fatalf("no live canvas: %q", c)
	}
	w.Live = func() string { return "1600x900+85" }
	if c := w.canvasFor(seg); c != "1600x900+85" {
		t.Fatalf("the live canvas: %q", c)
	}
	w.Live = func() string { return "" }
	if c := w.canvasFor(seg); c != "1920x1000+80" {
		t.Fatalf("no window measured: %q", c)
	}
}

// The line says where the card is (net/mjlayout): its place in the client's order and its slot's centre on
// the canvas PC1 sent with the segment, FDDS_CANVAS when it sent none.
func TestTheCardIsPlaced(t *testing.T) {
	w := &Watcher{Canvas: "1726x971+85"}
	body := "decision c 17 discard\n建议 打 九条\nstate pending=discard drawn=8s hand=[1m 6m 9m 9s 1p 2p 5p 9p E W C F P 8s]\n"
	if got := w.place(body, "9s", ""); got != "从左数第4张 中心=(419.6,960.7)" {
		t.Fatalf("place: %q", got)
	}
	if got := w.place(body, "9s", "1920x1000+80"); got == "从左数第4张 中心=(419.6,960.7)" || !strings.HasPrefix(got, "从左数第4张 中心=(") {
		t.Fatalf("place on the segment's canvas: %q", got)
	}
	if got := (&Watcher{}).place(body, "9s", ""); got != "从左数第4张" {
		t.Fatalf("place without a canvas: %q", got)
	}
	if w.place("decision c 39 claim\nstate pending=claim drawn=- hand=[E E]\n", "pong", "") != "" {
		t.Fatalf("a claim placed")
	}
	if w.place(body, "3m", "") != "" {
		t.Fatalf("a card not held placed")
	}
}

// NoTiming (PC1): an answer's line at once — no fetch of its segment commit, no time — its card placed
// on the window measured now.
func TestNoTimingShowsTheAnswerAtOnce(t *testing.T) {
	tmp := t.TempDir()
	origin, pc1 := filepath.Join(tmp, "o.git"), filepath.Join(tmp, "pc1")
	run := func(dir string, a ...string) {
		t.Helper()
		if out, err := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@t"}, a...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", a, err, out)
		}
	}
	exec.Command("git", "init", "-q", "--bare", origin).Run()
	exec.Command("git", "clone", "-q", origin, pc1).Run()
	run(pc1, "checkout", "-q", "--orphan", "answers")
	run(pc1, "commit", "-q", "--allow-empty", "-m", "answers")
	run(pc1, "push", "-q", "origin", "answers")
	var got []string
	w := &Watcher{Repo: "file://" + origin, Cache: filepath.Join(tmp, "c.git"), Deadline: 10 * time.Second, NoTiming: true,
		Live: func() string { return "1726x971+85" },
		Send: func(_, b string) error { got = append(got, b); return nil }}
	if err := w.Step(); err != nil {
		t.Fatal(err)
	}
	run(pc1, "commit", "-q", "--allow-empty", "-m", "0123456789abcdef0123456789abcdef01234567 9s",
		"-m", "decision c 41 discard\n建议 打 九条；摸到 八条\nstate pending=discard drawn=8s hand=[1m 6m 9m 9s 1p 2p 5p 9p E W C F P 8s]")
	run(pc1, "push", "-q", "origin", "answers")
	before := w.fetches
	if err := w.Step(); err != nil {
		t.Fatal(err)
	}
	if n := w.fetches - before; n != 1 {
		t.Fatalf("%d fetches: the segment commit fetched", n)
	}
	if len(got) != 1 || got[0] != "建议 打 九条；摸到 八条；从左数第4张 中心=(419.6,960.7)\n" {
		t.Fatalf("lines: %q", got)
	}
}

// The segment commits of a step's answers are fetched together, in one fetch (12/18 PC1: a fetch an
// answer, 10-20 s each through SSR).
func TestTheSegmentCommitsAreFetchedTogether(t *testing.T) {
	tmp := t.TempDir()
	origin, pc1 := filepath.Join(tmp, "o.git"), filepath.Join(tmp, "pc1")
	run := func(dir string, a ...string) string {
		t.Helper()
		out, err := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@t"}, a...)...).Output()
		if err != nil {
			t.Fatalf("git %v: %v", a, err)
		}
		return strings.TrimSpace(string(out))
	}
	exec.Command("git", "init", "-q", "--bare", origin).Run()
	run(origin, "config", "uploadpack.allowFilter", "true")
	run(origin, "config", "uploadpack.allowAnySHA1InWant", "true")
	exec.Command("git", "clone", "-q", origin, pc1).Run()
	run(pc1, "commit", "-q", "--allow-empty", "-m", "seg 1")
	s1 := run(pc1, "rev-parse", "HEAD")
	run(pc1, "commit", "-q", "--allow-empty", "-m", "seg 2")
	s2 := run(pc1, "rev-parse", "HEAD")
	run(pc1, "push", "-q", "origin", "HEAD:refs/heads/main")
	cache := filepath.Join(tmp, "c.git")
	exec.Command("git", "init", "-q", "--bare", cache).Run()
	w := &Watcher{Repo: "file://" + origin, Cache: cache}
	log := "t\x1f" + s1 + " N\n\ndecision c 1 discard\x1et\x1f" + s2 + " pong\n\ndecision c 2 claim\x1e"
	w.prefetch(log)
	if w.fetches != 1 {
		t.Fatalf("%d fetches for two segment commits", w.fetches)
	}
	for _, s := range []string{s1, s2} {
		if _, err := w.git("cat-file", "-e", s+"^{commit}"); err != nil {
			t.Fatalf("%s not fetched", s[:7])
		}
	}
	w.prefetch(log)
	if w.fetches != 1 {
		t.Fatalf("fetched again what the cache has")
	}
}
