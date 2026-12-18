// Package fddsanswers watches the capture repository's answers branch: each answer pushed there — the
// advice fddsgame wrote under its decision — as a line with its time against its segment commit's and,
// for a discard, where the card is in the game window (net/mjlayout, mjlean's specification in Go).
// cmd/fddsmail mails the lines; cmd/fddspc1 shows them on PC1 with the window measured there.
package fddsanswers

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"google.golang.org/adk/v2/net/mjlayout"
)

// Branch is the answers branch
var Branch = "answers"

// Watcher holds the newest answers commit mailed so far.
type Watcher struct {
	Repo, Cache string
	Deadline    time.Duration
	Canvas      string         // the game window's canvas, W x H + titlebar, e.g. 1726x971+85 (FDDS_CANVAS)
	Live        func() string  // the window's canvas measured now (PC1); nil or "": the segment's, then Canvas
	Each        func(a Answer) // each answer as it is read, before the lines are sent (PC1's marker)
	NoTiming    bool           // no time against the segment commit (PC1: the line at once, no fetch for it)
	fetches     int            // the fetches made, for the tests
	Send        func(subject, body string) error
	last        string
	started     bool
}

// git runs a git command on the cache and is its standard output alone — git's warnings go to its
// standard error ("filtering not recognized by server") and are not the value read
func (w *Watcher) git(a ...string) (string, error) {
	if len(a) > 0 && a[0] == "fetch" {
		w.fetches++
	}
	cmd := exec.Command("git", append([]string{"--git-dir=" + w.Cache}, a...)...)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("git %s: %v: %s", a[0], err, strings.ReplaceAll(strings.TrimSpace(stderr.String()), w.Repo, "<repository>"))
	}
	return strings.TrimSpace(string(out)), nil
}

// Step reads the branch's newest commit and mails the answers that came since the last.
func (w *Watcher) Step() error {
	if _, err := os.Stat(w.Cache); err != nil {
		if out, err := exec.Command("git", "init", "-q", "--bare", w.Cache).CombinedOutput(); err != nil {
			return fmt.Errorf("git init: %v: %s", err, out)
		}
	}
	out, err := exec.Command("git", "ls-remote", w.Repo, "refs/heads/"+Branch).Output()
	if err != nil {
		return fmt.Errorf("ls-remote: %v", err)
	}
	f := strings.Fields(string(out))
	if len(f) == 0 {
		return nil // no answers branch yet
	}
	head := f[0]
	if w.started && head == w.last {
		return nil
	}
	if _, err := w.git("fetch", "-q", "--filter=blob:none", w.Repo, "+refs/heads/"+Branch+":refs/heads/"+Branch); err != nil {
		return err
	}
	if !w.started { // what is there when it starts is not mailed
		w.started, w.last = true, head
		return nil
	}
	log, err := w.git("log", "--reverse", "--format=%cI%x1f%B%x1e", w.last+".."+head)
	if err != nil {
		return err
	}
	w.last = head
	if !w.NoTiming { // the answered segment commits in one fetch, not one fetch an answer
		w.prefetch(log)
	}
	var lines []string
	first := ""
	for _, c := range strings.Split(log, "\x1e") {
		at, msg, ok := strings.Cut(strings.TrimSpace(c), "\x1f")
		if !ok {
			continue
		}
		line, ok := w.answerLine(at, msg)
		if !ok {
			continue
		}
		lines = append(lines, line)
		if first == "" { // the advice's first clause, or the choice
			first, _, _ = strings.Cut(line, "｜")
			first, _, _ = strings.Cut(first, "；")
		}
	}
	if len(lines) == 0 {
		return nil
	}
	return w.Send(fmt.Sprintf("fdds %s（%d 个决策）", first, len(lines)), strings.Join(lines, "\n")+"\n")
}

// answerLine: an answer commit ("<sha> <choice>", the decision and the advice under it) as its mail
// line — the advice, or the choice when it has none — with its time against its segment commit's
func (w *Watcher) answerLine(at, msg string) (string, bool) {
	subj, body, _ := strings.Cut(msg, "\n")
	words := strings.Fields(subj)
	if len(words) < 2 || len(words[0]) < 7 || strings.Trim(words[0], "0123456789abcdef") != "" {
		return "", false
	}
	sha, choice := words[0], words[len(words)-1]
	advice := choice
	for _, l := range strings.Split(body, "\n") {
		if strings.HasPrefix(strings.TrimSpace(l), "建议") {
			advice = strings.TrimSpace(l)
			break
		}
	}
	// the answer to its hook first, before anything that goes to the network: the marker on PC1 is
	// due now (12/18 20:46-20:51 it waited on a fetch of the segment commit a answer, 10-20 s each)
	if w.Each != nil {
		a := Answer{Sha: sha, Choice: choice, Pending: stateField(body, "pending"), Drawn: stateField(body, "drawn"), Hand: stateHand(body)}
		if ds := strings.Fields(firstWith(body, "decision ")); len(ds) >= 4 {
			a.Seq, a.Kind = ds[2], ds[3]
		}
		w.Each(a)
	}
	if w.NoTiming {
		if pos := w.place(body, choice, w.canvasFor(sha)); pos != "" {
			advice += "；" + pos
		}
		return advice, true
	}
	took := "?s ?"
	segAt, err := w.commitTime(sha)
	if err != nil {
		log.Printf("fddsmail: %s: %v", sha[:7], err)
	}
	if err == nil {
		if a, err := time.Parse(time.RFC3339, at); err == nil {
			d := a.Sub(segAt)
			verdict := "按时"
			if d > w.Deadline {
				verdict = "超时"
			}
			took = fmt.Sprintf("%ds %s", int(d.Round(time.Second).Seconds()), verdict)
		}
	}
	if pos := w.place(body, choice, w.canvasFor(sha)); pos != "" {
		advice += "；" + pos
	}
	return advice + "｜" + took, true
}

// place: where the card to play is on the screen — 从左数第N张 in the client's order, and its slot's
// centre on canvas: the game window's as PC1 measured it with the segment (canvas= in its commit), else
// FDDS_CANVAS (W x H + titlebar, e.g. 1726x971+85) — by net/mjlayout, mjlean's specification in Go;
// "" without a state line or a discard to place, or for a card not held
func (w *Watcher) place(body, choice, canvas string) string {
	var st string
	for _, l := range strings.Split(body, "\n") {
		if strings.HasPrefix(strings.TrimSpace(l), "state ") {
			st = strings.TrimSpace(l)
		}
	}
	if st == "" || !strings.Contains(st, "pending=discard") {
		return ""
	}
	drawn := "-"
	for _, f := range strings.Fields(st) {
		if v, ok := strings.CutPrefix(f, "drawn="); ok {
			drawn = v
		}
	}
	var hand []string
	if i := strings.Index(st, "hand=["); i >= 0 {
		if j := strings.Index(st[i:], "]"); j >= 0 {
			hand = strings.Fields(st[i+len("hand=[") : i+j])
		}
	}
	if canvas == "" {
		canvas = w.Canvas
	}
	var cv *mjlayout.Canvas3
	if cw, ch, tb, ok := canvasOf(canvas); ok {
		x, e1 := strconv.ParseFloat(cw, 64)
		y, e2 := strconv.ParseFloat(ch, 64)
		z, e3 := strconv.ParseFloat(tb, 64)
		if e1 == nil && e2 == nil && e3 == nil {
			cv = &mjlayout.Canvas3{W: x, H: y, Titlebar: z}
		}
	}
	p := mjlayout.PositionOf(hand, drawn, choice, cv)
	if p.Index == 0 {
		return ""
	}
	if p.Slot == nil {
		return fmt.Sprintf("从左数第%d张", p.Index)
	}
	return fmt.Sprintf("从左数第%d张 中心=(%.1f,%.1f)", p.Index, p.Slot.CX, p.Slot.CY)
}

// canvasOf: "1726x971+85" as its width, height and titlebar
func canvasOf(s string) (string, string, string, bool) {
	wh, tb, _ := strings.Cut(s, "+")
	cw, ch, ok := strings.Cut(wh, "x")
	if !ok || cw == "" || ch == "" {
		return "", "", "", false
	}
	if tb == "" {
		tb = "0"
	}
	return cw, ch, tb, true
}

// commitTime: the segment commit's time, its commit object alone fetched (no tree, no file)
func (w *Watcher) commitTime(sha string) (time.Time, error) {
	s, err := w.git("log", "-1", "--format=%cI", sha)
	if err != nil {
		if _, err := w.git("fetch", "-q", "--filter=tree:0", "--depth=1", w.Repo, sha); err != nil {
			return time.Time{}, err
		}
		if s, err = w.git("log", "-1", "--format=%cI", sha); err != nil {
			return time.Time{}, err
		}
	}
	return time.Parse(time.RFC3339, s)
}

// CacheDir: where a repository's answers are fetched to
func CacheDir(repo string) string {
	base, err := os.UserCacheDir()
	if err != nil {
		base = os.TempDir()
	}
	sum := sha256.Sum256([]byte(repo))
	return filepath.Join(base, "fddsmail", hex.EncodeToString(sum[:6])+".git")
}

// Redact: the repository's URL without its token
func Redact(repo string) string {
	if i := strings.Index(repo, "@"); i >= 0 {
		if j := strings.Index(repo, "://"); j >= 0 && j < i {
			return repo[:j+3] + "<token>" + repo[i:]
		}
	}
	return repo
}

// segCanvas: the game window's canvas PC1's sender put in the segment commit's message (canvas=…);
// the commit was fetched for its time
func (w *Watcher) segCanvas(sha string) string {
	subj, err := w.git("log", "-1", "--format=%s", sha)
	if err != nil {
		return ""
	}
	for _, f := range strings.Fields(subj) {
		if v, ok := strings.CutPrefix(f, "canvas="); ok {
			return v
		}
	}
	return ""
}

// canvasFor: the game window's canvas to place an answer's card on — measured now (Live, on PC1), else
// as PC1 sent it with the segment, else "" (place falls back to Canvas, FDDS_CANVAS)
func (w *Watcher) canvasFor(sha string) string {
	if w.Live != nil {
		if c := w.Live(); c != "" {
			return c
		}
	}
	return w.segCanvas(sha)
}

// Answer is an answer as its commit has it: the segment commit it answers, the choice, the decision's
// seq and kind, and the hand as read (its state line)
type Answer struct {
	Sha, Choice, Seq, Kind, Pending, Drawn, Offer string
	Hand                                          []string
}

func firstWith(body, prefix string) string {
	for _, l := range strings.Split(body, "\n") {
		if l = strings.TrimSpace(l); strings.HasPrefix(l, prefix) {
			return l
		}
	}
	return ""
}

func stateField(body, name string) string {
	for _, f := range strings.Fields(firstWith(body, "state ")) {
		if v, ok := strings.CutPrefix(f, name+"="); ok {
			return v
		}
	}
	return ""
}

func stateHand(body string) []string {
	st := firstWith(body, "state ")
	if i := strings.Index(st, "hand=["); i >= 0 {
		if j := strings.Index(st[i:], "]"); j >= 0 {
			return strings.Fields(st[i+len("hand=[") : i+j])
		}
	}
	return nil
}

// prefetch: the segment commits the answers in log answer, the ones not in the cache, in one fetch
func (w *Watcher) prefetch(log string) {
	var want []string
	for _, c := range strings.Split(log, "\x1e") {
		_, msg, ok := strings.Cut(strings.TrimSpace(c), "\x1f")
		if !ok {
			continue
		}
		words := strings.Fields(strings.SplitN(msg, "\n", 2)[0])
		if len(words) < 2 || len(words[0]) != 40 || strings.Trim(words[0], "0123456789abcdef") != "" {
			continue
		}
		if _, err := w.git("cat-file", "-e", words[0]+"^{commit}"); err == nil {
			continue
		}
		want = append(want, words[0])
	}
	if len(want) > 0 {
		w.git(append([]string{"fetch", "-q", "--filter=tree:0", "--depth=1", w.Repo}, want...)...)
	}
}
