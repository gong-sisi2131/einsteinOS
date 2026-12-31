package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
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
	whole, wholeEvs := State("c", 0, recs, "-")
	dir := filepath.Join(t.TempDir(), "fiddler-20261218-104941")
	os.MkdirAll(dir, 0o755)
	segs := writeSegments(t, dir, recs, 7)
	got, segRecsN, err := fiddler.ReadSegments(dir, "fiddler-20261218-104941")
	if err != nil {
		t.Fatal(err)
	}
	line, evs := State("fiddler-20261218-104941", segRecsN, got, "-")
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
		l, _ := State("fiddler-20261218-104941", n, r, "-")
		if !strings.Contains(l, "pending=none") && aTile(l) != "-" {
			found = true
		}
	}
	if !found {
		t.Fatalf("no segment of the hand has a decision pending with an answer")
	}
}

// The repository's URL, as the prompt gives it, is what fddsgame takes: cloned once, then fetched
// on each run, so the commit it reads (sha) and the segments are the newest pushed.
func TestTheRepositorysURLIsReadAtItsNewestCommit(t *testing.T) {
	git := func(dir string, a ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@t"}, a...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", a, err, out)
		}
	}
	tmp := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", filepath.Join(tmp, "cache"))
	origin, work := filepath.Join(tmp, "origin.git"), filepath.Join(tmp, "pc1")
	exec.Command("git", "init", "-q", "--bare", "-b", "main", origin).Run()
	exec.Command("git", "clone", "-q", origin, work).Run()
	all := filepath.Join(tmp, "all")
	os.MkdirAll(all, 0o755)
	segs := writeSegments(t, all, tapRecords(t), 7)
	capDir := filepath.Join(work, "fiddler-20261218-104941")
	os.MkdirAll(capDir, 0o755)
	push := func(from, to int) {
		for i := from; i <= to; i++ {
			b, _ := os.ReadFile(filepath.Join(all, fmt.Sprintf("seg%06d.saz", i)))
			os.WriteFile(filepath.Join(capDir, fmt.Sprintf("seg%06d.saz", i)), b, 0o644)
		}
		git(work, "add", ".")
		git(work, "commit", "-q", "-m", "segs")
		git(work, "push", "-q", "origin", "HEAD:main")
	}
	push(1, segs/2)
	url := "file://" + origin
	dir, head1, err := Checkout(url)
	if err != nil || len(head1) != 40 {
		t.Fatalf("first: %v %q", err, head1)
	}
	r1, n1, _ := fiddler.ReadSegments(filepath.Join(dir, "fiddler-20261218-104941"), "c")
	push(segs/2+1, segs)
	dir2, head2, err := Checkout(url)
	r2, n2, _ := fiddler.ReadSegments(filepath.Join(dir2, "fiddler-20261218-104941"), "c")
	if err != nil || dir2 != dir || head2 == head1 || n1 != segs/2 || n2 != segs {
		t.Fatalf("second: %v dir %v head %s→%s segments %d→%d of %d", err, dir2 == dir, head1, head2, n1, n2, segs)
	}
	if l, _ := State("c", n2, r2, "-"); !strings.Contains(l, "settled=true") || len(r1) >= len(r2) {
		t.Fatalf("the newest pushed is not read: %s", l)
	}
}

// fddsgame's run on the repository's URL with a -choice answers a pending decision at once: "<sha> <choice>"
// on the answers branch, made in its own checkout (no second clone), the branch's commits before kept.
func TestAPendingDecisionIsAnsweredByAChoiceInTheSameRun(t *testing.T) {
	git := func(dir string, a ...string) string {
		t.Helper()
		out, err := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@t"}, a...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", a, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	tmp := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", filepath.Join(tmp, "cache"))
	origin, work := filepath.Join(tmp, "origin.git"), filepath.Join(tmp, "pc1")
	exec.Command("git", "init", "-q", "--bare", "-b", "main", origin).Run()
	exec.Command("git", "clone", "-q", origin, work).Run()
	// the answers branch as it is: a workflow commit
	git(work, "checkout", "-q", "--orphan", "answers")
	os.WriteFile(filepath.Join(work, "README.md"), []byte("answers\n"), 0o644)
	git(work, "add", ".")
	git(work, "commit", "-q", "-m", "answers")
	git(work, "push", "-q", "origin", "answers")
	git(work, "checkout", "-q", "--orphan", "main")
	git(work, "rm", "-rq", "--cached", ".")
	os.Remove(filepath.Join(work, "README.md"))
	// main: the hand up to a decision pending
	all := filepath.Join(tmp, "all")
	os.MkdirAll(all, 0o755)
	segs := writeSegments(t, all, tapRecords(t), 7)
	capDir := filepath.Join(work, "fiddler-20261218-134803")
	os.MkdirAll(capDir, 0o755)
	var line string
	dir := ""
	for i := 1; i <= segs; i++ {
		b, _ := os.ReadFile(filepath.Join(all, fmt.Sprintf("seg%06d.saz", i)))
		os.WriteFile(filepath.Join(capDir, fmt.Sprintf("seg%06d.saz", i)), b, 0o644)
		git(work, "add", ".")
		git(work, "commit", "-q", "-m", "seg")
		git(work, "push", "-q", "origin", "HEAD:main")
		d, head, err := Checkout("file://" + origin)
		if err != nil {
			t.Fatal(err)
		}
		recs, n, _ := fiddler.ReadSegments(filepath.Join(d, "fiddler-20261218-134803"), "c")
		l, _ := State("c", n, recs, "-")
		l = "sha=" + head + " " + l
		if aTile(l) != "-" && field(l, "settled") == "false" {
			line, dir = l, d
			break
		}
	}
	if line == "" {
		t.Fatalf("no decision pending in the hand")
	}
	moved := false
	beforePush = func() { // another answer lands on the branch between fddsgame's fetch and push
		if !moved {
			moved = true
			git(work, "fetch", "-q", "origin", "answers")
			git(work, "push", "-q", "origin", git(work, "commit-tree", git(work, "rev-parse", "FETCH_HEAD^{tree}"), "-p", "FETCH_HEAD", "-m", "0000000aaaa pass")+":refs/heads/answers")
		}
	}
	defer func() { beforePush = func() {} }()
	g := aTile(line) // a tile of the hand, chosen here as the conversation would
	got := Choose(dir, line, g)
	want := field(line, "sha") + " " + g
	if got != "pushed "+g {
		t.Fatalf("answered: %q", got)
	}
	log := git(origin, "log", "--format=%s", "answers")
	if !strings.HasPrefix(log, want+"\n0000000aaaa pass\n") || !strings.HasSuffix(log, "answers") {
		t.Fatalf("answers branch: %q, want %q on the branch as it was", log, want)
	}
	if again := Choose(dir, line, g); again != "already "+g || git(origin, "rev-list", "--count", "answers") != "3" {
		t.Fatalf("answered again: %q, %s commits", again, git(origin, "rev-list", "--count", "answers"))
	}
	if Choose(dir, strings.Replace(line, "pending=discard", "pending=none", 1), g) != "- nothing pending" {
		t.Fatalf("answered with nothing pending")
	}
}

// The conversation's own choice goes through fddsgame too — on the answers branch as it is, no clone
// of its own, main's segments never on it — and nothing is pushed for a commit with no decision
// pending (12/18 06:26 "a P" for a settled hand, 06:29 "9m" for a discard already made).
func TestTheConversationsChoiceIsPushedByFddsgameOnlyWhenPending(t *testing.T) {
	git := func(dir string, a ...string) string {
		t.Helper()
		out, err := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@t"}, a...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", a, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	tmp := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", filepath.Join(tmp, "cache"))
	origin, work := filepath.Join(tmp, "origin.git"), filepath.Join(tmp, "pc1")
	exec.Command("git", "init", "-q", "--bare", "-b", "main", origin).Run()
	exec.Command("git", "clone", "-q", origin, work).Run()
	git(work, "checkout", "-q", "--orphan", "answers")
	os.WriteFile(filepath.Join(work, "README.md"), []byte("answers\n"), 0o644)
	git(work, "add", ".")
	git(work, "commit", "-q", "-m", "answers")
	git(work, "push", "-q", "origin", "answers")
	git(work, "checkout", "-q", "--orphan", "main")
	git(work, "rm", "-rq", "--cached", ".")
	os.Remove(filepath.Join(work, "README.md"))
	all := filepath.Join(tmp, "all")
	os.MkdirAll(all, 0o755)
	segs := writeSegments(t, all, tapRecords(t), 7)
	capDir := filepath.Join(work, "fiddler-20261218-134803")
	os.MkdirAll(capDir, 0o755)
	var pendingLine, noneLine, dir string
	for i := 1; i <= segs && (pendingLine == "" || noneLine == ""); i++ {
		b, _ := os.ReadFile(filepath.Join(all, fmt.Sprintf("seg%06d.saz", i)))
		os.WriteFile(filepath.Join(capDir, fmt.Sprintf("seg%06d.saz", i)), b, 0o644)
		git(work, "add", ".")
		git(work, "commit", "-q", "-m", "seg")
		git(work, "push", "-q", "origin", "HEAD:main")
		d, head, err := Checkout("file://" + origin)
		if err != nil {
			t.Fatal(err)
		}
		recs, n, _ := fiddler.ReadSegments(filepath.Join(d, "fiddler-20261218-134803"), "c")
		l, _ := State("c", n, recs, "-")
		l = "sha=" + head + " " + l
		dir = d
		if field(l, "pending") == "discard" && pendingLine == "" {
			pendingLine = l
		}
		if field(l, "pending") == "none" && field(l, "events") != "0" && noneLine == "" {
			noneLine = l
		}
	}
	if pendingLine == "" || noneLine == "" {
		t.Fatalf("no decision pending, or none without one, in the hand")
	}
	if got := Choose(dir, noneLine, "9m"); got != "- nothing pending" {
		t.Fatalf("nothing pending: %q", got)
	}
	if got := Choose(dir, pendingLine, "pong"); got != "- not a choice of discard" {
		t.Fatalf("a claim's choice for a discard: %q", got)
	}
	if got := Choose(dir, pendingLine, "ZZ"); got != "- not a choice of discard" {
		t.Fatalf("a tile not in the hand: %q", got)
	}
	inHand := aTile(pendingLine) // a tile of the hand
	if got := Choose(dir, pendingLine, inHand); got != "pushed "+inHand {
		t.Fatalf("pending: %q", got)
	}
	log := git(origin, "log", "--format=%s", "answers")
	if log != field(pendingLine, "sha")+" "+inHand+"\nanswers" {
		t.Fatalf("answers branch: %q", log)
	}
}

// A capture whose segments are grouped (<capture>/<group>/seg<N>.saz) is found as the newest.
func TestTheNewestCaptureIsFoundWithItsSegmentsGrouped(t *testing.T) {
	repo := t.TempDir()
	os.MkdirAll(filepath.Join(repo, "fiddler-20261218-104941"), 0o755)
	os.WriteFile(filepath.Join(repo, "fiddler-20261218-104941", "seg000001.saz"), nil, 0o644)
	os.MkdirAll(filepath.Join(repo, "fiddler-20261218-134803", "s0001"), 0o755)
	os.WriteFile(filepath.Join(repo, "fiddler-20261218-134803", "s0001", "seg000100.saz"), nil, 0o644)
	if c := newestCapture(repo); c != "fiddler-20261218-134803" {
		t.Fatalf("newest: %q", c)
	}
}

// pendingRepo: an origin with an answers branch and main pushed segment by segment up to the first
// decision pending; its URL, the PC1 clone, and the segments still to push
func pendingRepo(t *testing.T, backdate string) (url, work string, rest []string) {
	t.Helper()
	git := func(dir string, a ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@t"}, a...)...)
		if backdate != "" {
			cmd.Env = append(os.Environ(), "GIT_COMMITTER_DATE="+backdate)
		}
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", a, err, out)
		}
	}
	tmp := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", filepath.Join(tmp, "cache"))
	origin, work := filepath.Join(tmp, "origin.git"), filepath.Join(tmp, "pc1")
	exec.Command("git", "init", "-q", "--bare", "-b", "main", origin).Run()
	exec.Command("git", "clone", "-q", origin, work).Run()
	git(work, "checkout", "-q", "--orphan", "answers")
	os.WriteFile(filepath.Join(work, "README.md"), []byte("answers\n"), 0o644)
	git(work, "add", ".")
	git(work, "commit", "-q", "-m", "answers")
	git(work, "push", "-q", "origin", "answers")
	git(work, "checkout", "-q", "--orphan", "main")
	git(work, "rm", "-rq", "--cached", ".")
	os.Remove(filepath.Join(work, "README.md"))
	all := filepath.Join(tmp, "all")
	os.MkdirAll(all, 0o755)
	segs := writeSegments(t, all, tapRecords(t), 7)
	capDir := filepath.Join(work, "fiddler-20261218-134803")
	os.MkdirAll(capDir, 0o755)
	url = "file://" + origin
	for i := 1; i <= segs; i++ {
		name := fmt.Sprintf("seg%06d.saz", i)
		b, _ := os.ReadFile(filepath.Join(all, name))
		os.WriteFile(filepath.Join(capDir, name), b, 0o644)
		git(work, "add", ".")
		git(work, "commit", "-q", "-m", "seg")
		git(work, "push", "-q", "origin", "HEAD:main")
		l, _, err := Once(url, "", "", time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		if field(l, "pending") != "none" && field(l, "settled") == "false" {
			for j := i + 1; j <= segs; j++ {
				rest = append(rest, filepath.Join(all, fmt.Sprintf("seg%06d.saz", j)))
			}
			return url, work, rest
		}
	}
	t.Fatalf("no decision pending in the hand")
	return
}

// hint reads the repository as it is and gives the hand's greedy= tile, a tile of the hand to choose
func hint(t *testing.T, url string) string {
	t.Helper()
	l, _, err := Once(url, "", "", time.Hour)
	if err != nil || aTile(l) == "-" {
		t.Fatalf("no tile to choose: %v %s", err, l)
	}
	return aTile(l)
}

// LIFESPAN: a decision whose commit is older than the deadline is not answered ("- expired"); one
// younger is, by the choice given.
func TestADecisionOlderThanTheDeadlineIsNotAnswered(t *testing.T) {
	url, _, _ := pendingRepo(t, "2026-12-18T07:00:00Z") // committed long before now
	if l, _, err := Once(url, "", hint(t, url), 10*time.Second); err != nil || !strings.Contains(l, "answered=- expired") {
		t.Fatalf("an old decision: %v %s", err, l)
	}
	url, _, _ = pendingRepo(t, "")
	g := hint(t, url)
	if l, _, err := Once(url, "", g, 10*time.Second); err != nil || !strings.Contains(l, "answered=pushed "+g) {
		t.Fatalf("a young decision: %v %s", err, l)
	}
}

// A run with no -choice pushes nothing, whatever greedy= says: the line has no answered= and the
// answers branch is as it was (12/21 nine answers on it, every one nnmj.Greedy's).
func TestARunWithNoChoicePushesNothing(t *testing.T) {
	url, _, _ := pendingRepo(t, "")
	l, _, err := Once(url, "", "", time.Hour)
	if err != nil || strings.Contains(l, "answered=") || aTile(l) == "-" {
		t.Fatalf("no choice: %v %s", err, l)
	}
	if c, _ := exec.Command("git", "-C", strings.TrimPrefix(url, "file://"), "rev-list", "--count", "answers").Output(); strings.TrimSpace(string(c)) != "1" {
		t.Fatalf("answers branch has %s commits, want the one it began with", c)
	}
}

// -watch stays: commits pushed while it watches are read and each decision pending in them is
// written as a line, with no tool call between (12/18 07:11-07:14 two decisions of a hand seen,
// between the runs of fddsgame) — and nothing is pushed: the answers branch is as it was.
func TestWatchSeesTheDecisionsAsTheyComeAndPushesNone(t *testing.T) {
	url, work, rest := pendingRepo(t, "")
	git := func(a ...string) {
		if out, err := exec.Command("git", append([]string{"-C", work, "-c", "user.name=t", "-c", "user.email=t@t"}, a...)...).CombinedOutput(); err != nil {
			t.Errorf("git %v: %v %s", a, err, out)
		}
	}
	done := make(chan string)
	var out strings.Builder
	go func() { done <- Watch(&out, url, "", 6*time.Second, 10*time.Second, 50*time.Millisecond) }()
	capDir := filepath.Join(work, "fiddler-20261218-134803")
	for _, seg := range rest[:min(len(rest), 12)] { // PC1 pushing on while it watches
		b, _ := os.ReadFile(seg)
		os.WriteFile(filepath.Join(capDir, filepath.Base(seg)), b, 0o644)
		git("add", ".")
		git("commit", "-q", "-m", "seg")
		git("push", "-q", "origin", "HEAD:main")
		time.Sleep(150 * time.Millisecond)
	}
	sum := <-done
	n := strings.Count(out.String(), "sha=")
	if n < 2 || !strings.Contains(sum, fmt.Sprintf("%d decisions seen", n)) {
		t.Fatalf("seen %d in the watch: %s\n%s", n, sum, out.String())
	}
	if strings.Contains(out.String(), "answered=") {
		t.Fatalf("the watch answered: %s", out.String())
	}
	if c, _ := exec.Command("git", "-C", strings.TrimPrefix(url, "file://"), "rev-list", "--count", "answers").Output(); strings.TrimSpace(string(c)) != "1" {
		t.Fatalf("answers branch has %s commits, want the one it began with", c)
	}
}

// A decision still pending in the next commits (another player's frames between) is answered with
// the same choice once, not once a commit (12/18 07:41:46-07:42:04 four "6s" for one discard).
func TestOneChoiceADecisionAcrossCommits(t *testing.T) {
	url, work, _ := pendingRepo(t, "")
	g := hint(t, url)
	l1, _, err := Once(url, "", g, time.Hour)
	if err != nil || !strings.Contains(l1, "answered=pushed "+g) {
		t.Fatalf("first: %v %s", err, l1)
	}
	git := func(a ...string) {
		if out, err := exec.Command("git", append([]string{"-C", work, "-c", "user.name=t", "-c", "user.email=t@t"}, a...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", a, err, out)
		}
	}
	// a commit that changes nothing of the decision: the same segments, a new commit
	git("commit", "-q", "--allow-empty", "-m", "seg")
	git("push", "-q", "origin", "HEAD:main")
	l2, _, err := Once(url, "", g, time.Hour)
	if err != nil || field(l2, "sha") == field(l1, "sha") || !strings.Contains(l2, "answered=already "+g) {
		t.Fatalf("the same decision, a new commit: %v %s", err, l2)
	}
}

// The conversation's -choice repeated for a decision is not pushed again; another choice for it —
// a better one found within the deadline — is, once (12/18 08:49:25-08:50:26 five answers pushed
// again by -choice).
func TestAChoiceIsPushedOnceAndAnotherChoiceOnce(t *testing.T) {
	url, _, _ := pendingRepo(t, "")
	l, _, _ := Once(url, "", "", time.Hour)
	g := aTile(l)
	if c, _, _ := Once(url, "", g, time.Hour); !strings.Contains(c, "answered=pushed "+g) {
		t.Fatalf("a choice: %s", c)
	}
	body, _ := exec.Command("git", "-C", strings.TrimPrefix(url, "file://"), "log", "-1", "--format=%b", "answers").Output()
	if !strings.Contains(string(body), "建议 打 "+FullName(g)) || !strings.Contains(string(body), "\nstate pending=discard drawn=") || !strings.Contains(string(body), " hand=[") {
		t.Fatalf("the answer's advice: %q", body)
	}
	if c, _, _ := Once(url, "", g, time.Hour); !strings.Contains(c, "answered=already "+g) {
		t.Fatalf("the choice again: %s", c)
	}
	other := ""
	for _, x := range strings.Fields(l[strings.Index(l, "hand=[")+6 : strings.Index(l, "]")]) {
		if x != g {
			other = x
			break
		}
	}
	if c, _, _ := Once(url, "", other, time.Hour); !strings.Contains(c, "answered=pushed "+other) {
		t.Fatalf("another choice: %s", c)
	}
	if c, _, _ := Once(url, "", other, time.Hour); !strings.Contains(c, "answered=already "+other) {
		t.Fatalf("the other choice again: %s", c)
	}
}

// layer= is linux1's newest layer's line for the commit read, from the layers' branch — "-" until it
// is pushed there, and a line for another commit is not this one's: a hint beside greedy=, read
// with the rest of the repository, never waited for.
func TestTheStateLineSaysTheLayersLineForItsCommit(t *testing.T) {
	url, _, _ := pendingRepo(t, "")
	l, _, err := Once(url, "", "", time.Hour)
	if err != nil || field(l, "layer") != "-" {
		t.Fatalf("no layers' branch: %v %s", err, l)
	}
	bare := strings.TrimPrefix(url, "file://")
	git := func(a ...string) string {
		out, err := exec.Command("git", append([]string{"-C", bare, "-c", "user.name=t", "-c", "user.email=t@t"}, a...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", a, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	tree := git("hash-object", "-t", "tree", "-w", "/dev/null")
	other := git("commit-tree", tree, "-m", "0123456789abcdef0123456789abcdef01234567 2:9s")
	git("update-ref", "refs/heads/layers", other)
	if l, _, _ := Once(url, "", "", time.Hour); field(l, "layer") != "-" {
		t.Fatalf("another commit's line taken: %s", l)
	}
	c := git("commit-tree", tree, "-p", other, "-m", field(l, "sha")+" 3:5m")
	git("update-ref", "refs/heads/layers", c)
	l, _, err = Once(url, "", "", time.Hour)
	if err != nil || field(l, "layer") != "3:5m" || strings.Contains(l, "greedy=") {
		t.Fatalf("the layers' line: %v %s", err, l)
	}
}

// A choice is answered for a checkout too, pushed to its origin, as for a URL: 12/29 10:15-10:18 the
// kernel ran -choice in its checkout of each commit answered, 26 times, and nothing was pushed.
func TestAChoiceIsPushedFromACheckoutToItsOrigin(t *testing.T) {
	url, _, _ := pendingRepo(t, "")
	dir := filepath.Join(t.TempDir(), "checkout")
	if out, err := exec.Command("git", "clone", "-q", url, dir).CombinedOutput(); err != nil {
		t.Fatalf("clone: %v %s", err, out)
	}
	g := hint(t, dir)
	if c, _, err := Once(dir, "", g, time.Hour); err != nil || !strings.Contains(c, "answered=pushed "+g) {
		t.Fatalf("a choice in a checkout: %v %s", err, c)
	}
	subj, _ := exec.Command("git", "-C", strings.TrimPrefix(url, "file://"), "log", "-1", "--format=%s", "answers").Output()
	if !strings.HasSuffix(strings.TrimSpace(string(subj)), " "+g) {
		t.Fatalf("on the origin's answers branch: %q", subj)
	}
}

// aTile: a choice for the line's pending decision, as a test's conversation makes one — the first tile
// of the hand for a discard, pong for a claim; "-" with none pending.
func aTile(line string) string {
	switch field(line, "pending") {
	case "discard":
		if i := strings.Index(line, "hand=["); i >= 0 {
			if f := strings.Fields(line[i+len("hand=[") : i+strings.Index(line[i:], "]")]); len(f) > 0 {
				return f[0]
			}
		}
	case "claim":
		return "pong"
	}
	return "-"
}

// The state line has no greedy=: a tile of this program's on the line was the answer — 12/29 each of
// the hand's 26 answers was the line's greedy=.
func TestTheStateLineHasNoTileOfThisPrograms(t *testing.T) {
	url, _, _ := pendingRepo(t, "")
	l, _, err := Once(url, "", "", time.Hour)
	if err != nil || strings.Contains(l, "greedy=") || field(l, "pending") != "discard" || !strings.Contains(l, " played=") {
		t.Fatalf("the line: %v %s", err, l)
	}
}

// A read of the repository's URL fetches its capture's branch and its layers', not the others: a
// commit on answers since the last read is not fetched, and the read is at main's newest commit.
func TestAReadFetchesTheCaptureAndTheLayersOnly(t *testing.T) {
	url, work, _ := pendingRepo(t, "")
	if _, _, err := Once(url, "", "", time.Hour); err != nil {
		t.Fatal(err)
	}
	git := func(a ...string) string {
		out, err := exec.Command("git", append([]string{"-C", work, "-c", "user.name=t", "-c", "user.email=t@t"}, a...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", a, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git("commit", "-q", "--allow-empty", "-m", "an answer meanwhile")
	git("push", "-q", "-f", "origin", "HEAD:refs/heads/answers")
	ans := git("rev-parse", "HEAD")
	dir, head, err := Checkout(url)
	if err != nil {
		t.Fatal(err)
	}
	main, _ := exec.Command("git", "-C", strings.TrimPrefix(url, "file://"), "rev-parse", "main").Output()
	if head != strings.TrimSpace(string(main)) {
		t.Fatalf("read at %s, main is %s", head, main)
	}
	if out, err := exec.Command("git", "-C", dir, "cat-file", "-e", ans).CombinedOutput(); err == nil {
		t.Fatalf("the answers branch fetched too: %s", out)
	}
}

// The repository argument is the repository, and -capture one of its captures: a capture's directory
// given as the repository, or a group of a capture's segments given as the capture, is refused with
// what to give instead (12/30: "-capture s0038 fiddler-20261230-090013" read one group, an old hand).
func TestAReadIsOfTheRepositoryAndOneOfItsCaptures(t *testing.T) {
	url, work, _ := pendingRepo(t, "")
	if _, _, err := Once(url, "", "", time.Hour); err != nil {
		t.Fatal(err)
	}
	capDir := filepath.Join(work, "fiddler-20261218-134803")
	if _, _, err := Once(capDir, "s0000", "", time.Hour); err == nil || !strings.Contains(err.Error(), "not the repository: give") {
		t.Fatalf("a capture's directory as the repository: %v", err)
	}
	if _, _, err := Once(work, "s0000", "", time.Hour); err == nil || !strings.Contains(err.Error(), "no capture s0000 in the repository") || !strings.Contains(err.Error(), "fiddler-20261218-134803") {
		t.Fatalf("a group as the capture: %v", err)
	}
	if l, _, err := Once(work, "fiddler-20261218-134803", "", time.Hour); err != nil || field(l, "capture") != "fiddler-20261218-134803" {
		t.Fatalf("the capture named: %v %s", err, l)
	}
}

// An answer pushed says who pushed it: by: conversation unless -by says otherwise (kernel).
func TestAnAnswerSaysWhoPushedIt(t *testing.T) {
	defer func() { answerBy = "conversation" }()
	url, work, _ := pendingRepo(t, "")
	l, _, err := Once(url, "", "", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if c, _, _ := Once(url, "", aTile(l), time.Hour); !strings.Contains(c, "answered=pushed") {
		t.Fatalf("pushed: %s", c)
	}
	body := func() string {
		out, _ := exec.Command("git", "-C", strings.TrimPrefix(url, "file://"), "log", "-1", "--format=%B", "answers").Output()
		return string(out)
	}
	if b := body(); !strings.Contains(b, "\nby: conversation") {
		t.Fatalf("a conversation's: %s", b)
	}
	_ = work
}

// A read goes on from the state kept after the last one, and its line is the line read from the
// capture's first segment, segment after segment; a kept state that no longer matches the segments is
// not taken up.
func TestAReadGoesOnFromTheStateKeptAfterTheLast(t *testing.T) {
	defer func() { keepState = true }()
	url, work, rest := pendingRepo(t, "")
	capture := "fiddler-20261218-134803"
	git := func(a ...string) {
		t.Helper()
		if out, err := exec.Command("git", append([]string{"-C", work, "-c", "user.name=t", "-c", "user.email=t@t"}, a...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", a, err, out)
		}
	}
	strip := func(l string) string { // the commit's age moves between reads
		var out []string
		for _, f := range strings.Fields(l) {
			if !strings.HasPrefix(f, "age=") {
				out = append(out, f)
			}
		}
		return strings.Join(out, " ")
	}
	read := func(keep bool) string {
		t.Helper()
		keepState = keep
		l, _, err := Once(url, "", "", time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		return strip(l)
	}
	if len(rest) < 3 {
		t.Fatalf("too few segments after the decision: %d", len(rest))
	}
	dir, _, err := Checkout(url)
	if err != nil {
		t.Fatal(err)
	}
	read(true)
	if _, err := os.Stat(keptPath(dir, capture)); err != nil {
		t.Fatalf("no state kept: %v", err)
	}
	for _, p := range rest {
		b, _ := os.ReadFile(p)
		os.WriteFile(filepath.Join(work, capture, filepath.Base(p)), b, 0o644)
		git("add", ".")
		git("commit", "-q", "-m", "seg")
		git("push", "-q", "origin", "HEAD:main")
		on, whole := read(true), read(false)
		if on != whole {
			t.Fatalf("after %s:\n kept %s\nwhole %s", filepath.Base(p), on, whole)
		}
	}
	// a kept state whose last segment's bytes are not those there now is not taken up
	kb, _ := os.ReadFile(keptPath(dir, capture))
	var k kept
	json.Unmarshal(kb, &k)
	k.Sum = "0000"
	k.Hand.Deals = 99
	kb, _ = json.Marshal(k)
	os.WriteFile(keptPath(dir, capture), kb, 0o644)
	if on, whole := read(true), read(false); on != whole || field(on, "deal") == "99" {
		t.Fatalf("a kept state not matching taken up:\n%s\n%s", on, whole)
	}
}
