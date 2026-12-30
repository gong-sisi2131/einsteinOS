// fddsgame is the hand as it stands at the newest segment PC1 pushed to the capture's repository,
// for the live fdds conversation to run in its sandbox and answer from — one command, in Go as the
// kernel is, not a reader the conversation writes (12/18 02:53-02:58 e6a5cacc and 1b6e800b spent
// 26 and 11 tool calls, 3 and 2 minutes, before their one answer, past its deadline).
//
//	fddsgame [-capture NAME] [-events] [-choice <a tile|pong|pass>] REPOSITORY
//
// REPOSITORY is the repository's URL as the prompt gives it (cloned into a cache on the first run,
// fetched and reset to its default branch on each run after) or a checkout of it.  It reads
// <capture>/seg*.saz in order (the newest capture when none is named), follows
// the hand (nnmj.Hand) and prints one line: the capture, the segments and events read, this player's
// seat, the decision pending and what it follows (seq, drawn, offer), the hand, the last discards on
// the table, a hint (nnmj.Greedy) the conversation may take or leave and this program never pushes,
// and whether the hand is settled.
package main

import (
	"crypto/sha256"
	"encoding/hex"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"google.golang.org/adk/v2/net/fiddler"
	"google.golang.org/adk/v2/net/nnmj"
)

func main() {
	capture := flag.String("capture", "", "the capture's directory in the repository (default: the newest)")
	events := flag.Bool("events", false, "print each event's line before the state")
	choice := flag.String("choice", "", "push this choice (a tile, pong or pass) for the pending decision (a repository URL only)")
	by := flag.String("by", "conversation", "who pushes the choice, written in it (by: <who>): kernel for the kernel's push, the one PC1 shows")
	deadline := flag.Duration("deadline", 10*time.Second, "an answer is pushed only while its commit is younger than this (LIFESPAN)")
	replay := flag.String("replay", "", "a game socket file (fiddler_tap's): write each decision of it — the state line, and what the player played — as a conversation's sample; no REPOSITORY")
	watch := flag.Duration("watch", 0, "read the newest commit every second for this long, writing a line for each decision as it comes (no answer is pushed)")
	flag.Parse()
	if *replay != "" {
		recs, err := ReadTap(*replay)
		if err != nil {
			fmt.Fprintln(os.Stderr, "fddsgame:", err)
			os.Exit(1)
		}
		fmt.Print(FormatReplay(Replay(strings.TrimSuffix(filepath.Base(*replay), filepath.Ext(*replay)), recs)))
		return
	}
	if flag.NArg() != 1 {
		fmt.Fprintln(os.Stderr, "usage: fddsgame [-capture NAME] [-events] [-choice <a tile|pong|pass>] [-deadline 10s] REPOSITORY")
		os.Exit(2)
	}
	if *watch > 0 {
		fmt.Println(Watch(os.Stdout, flag.Arg(0), *capture, *watch, *deadline, time.Second))
		return
	}
	answerBy = *by
	line, evs, err := Once(flag.Arg(0), *capture, *choice, *deadline)
	if err != nil {
		fmt.Fprintln(os.Stderr, "fddsgame:", err)
		os.Exit(1)
	}
	if *events {
		for _, e := range evs {
			fmt.Println(nnmj.Line(e))
		}
	}
	fmt.Println(line)
}

// Once reads the repository at its newest commit and, given a choice, answers its pending decision
// with it: the state line (sha=… age=… …, and answered=… with a choice) and the events.
func Once(arg, capture, choice string, deadline time.Duration) (string, []nnmj.Event, error) {
	repo, head, err := Checkout(arg)
	if err != nil {
		return "", nil, err
	}
	// the repository itself, and a capture of it — not a capture's directory given as the repository,
	// nor a group of a capture's segments (s0038) as the capture: 12/30 10:35-10:50 "-capture s0038
	// fiddler-20261230-090013" read one group of 100 segments, an old or broken hand, and its
	// conversation ended its round thinking no hand was on; "-capture s0042" read a decision pending
	// in the lobby
	if err := isTheRepository(repo, arg); err != nil {
		return "", nil, err
	}
	if capture != "" {
		if fi, err := os.Stat(filepath.Join(repo, capture)); strings.ContainsAny(capture, `/\`) || err != nil || !fi.IsDir() {
			return "", nil, fmt.Errorf("no capture %s in the repository: its captures are its fiddler-<date>-<time> directories, the newest %s (leave -capture out for it)", capture, dash(newestCapture(repo)))
		}
	}
	if capture == "" {
		if capture = newestCapture(repo); capture == "" {
			return "", nil, fmt.Errorf("no <capture>/seg*.saz in %s", repo)
		}
	}
	recs, segs, err := fiddler.ReadSegments(filepath.Join(repo, capture), capture)
	if err == nil && segs == 0 {
		err = fmt.Errorf("no seg*.saz in %s", filepath.Join(repo, capture))
	}
	if err != nil {
		return "", nil, err
	}
	line, evs := State(capture, segs, recs, layerOf(repo, head))
	age := time.Since(commitTime(repo))
	line = fmt.Sprintf("sha=%s age=%.1fs %s", head, age.Seconds(), line)
	// a choice is answered whether the repository is a URL (cloned here) or a checkout (pushed to its
	// origin): 12/29 10:15-10:18 the kernel ran -choice in its checkout of each commit answered, 26
	// times, and nothing was pushed — a checkout was read, never answered
	if choice == "" {
		return line, evs, nil
	}
	return line + " answered=" + Respond(repo, line, choice, age, deadline), evs, nil
}

// Respond answers the line's decision with the choice given — and only with it: the decision is the
// conversation's, and what this program computes (greedy=) is a hint it may read, not an answer it
// pushes (12/21 PC1 showed nine answers, every one nnmj.Greedy's and none the conversation's: the
// answers branch's bodies carry no choice).  Not when its commit is older than the deadline: as
// DDS's LIFESPAN, a sample past its lifespan is not delivered, an answer to a decision the player
// has had the time to make no answer to it (12/18 06:26-06:29 the conversations answered decisions
// made or settled seconds before).
func Respond(repo, line, choice string, age, deadline time.Duration) string {
	if field(line, "pending") == "none" || field(line, "settled") == "true" {
		return "-"
	}
	if age > deadline {
		return fmt.Sprintf("- expired %.1fs", age.Seconds())
	}
	return Choose(repo, line, choice)
}

// Watch is a reader that stays: it reads the newest commit every `every` for `d` — KEEP_LAST(1), the
// commits between two reads passed over, not queued — writes the state line of each new commit with
// a decision pending to w, with " expired" after it when the commit is older than the deadline, and
// is a summary of the watch.  It pushes no answer: the decision is the conversation's, and 12/18
// 07:11-07:14 2d4e6f40 ran fddsgame every 10-15 s, between its tool calls, and the player's
// decisions, two or three seconds each, came and went between its runs; two of a hand's were seen.
func Watch(w io.Writer, arg, capture string, d, deadline, every time.Duration) string {
	end := time.Now().Add(d)
	reads, seen, expired, failed := 0, 0, 0, 0
	last := ""
	for time.Now().Before(end) {
		line, _, err := Once(arg, capture, "", deadline)
		reads++
		switch {
		case err != nil:
			failed++
			fmt.Fprintln(w, "fddsgame:", err)
		case field(line, "sha") != last:
			last = field(line, "sha")
			if field(line, "pending") == "none" || field(line, "settled") == "true" {
				break
			}
			seen++
			if age, _ := strconv.ParseFloat(strings.TrimSuffix(field(line, "age"), "s"), 64); time.Duration(age*float64(time.Second)) > deadline {
				expired++
				line += " expired"
			}
			fmt.Fprintln(w, line)
		}
		time.Sleep(every)
	}
	return fmt.Sprintf("watch: %s, %d reads, %d decisions seen, %d expired (older than %s), %d failed; last sha=%s", d, reads, seen, expired, deadline, failed, last)
}

// commitTime: when the checkout's HEAD was committed (PC1's clock, as the answers' Action reads it)
func commitTime(dir string) time.Time {
	out, err := exec.Command("git", "-C", dir, "log", "-1", "--format=%ct", "HEAD").Output()
	if err != nil {
		return time.Now()
	}
	sec, _ := strconv.ParseInt(strings.TrimSpace(string(out)), 10, 64)
	return time.Unix(sec, 0)
}

// newestCapture: the capture directories are fiddler-<yyyymmdd-hhmmss>, so the last by name
func newestCapture(repo string) string {
	ms, _ := filepath.Glob(filepath.Join(repo, "*", "seg*.saz"))
	grouped, _ := filepath.Glob(filepath.Join(repo, "*", "*", "seg*.saz")) // <capture>/<group>/seg<N>.saz
	for _, g := range grouped {
		ms = append(ms, filepath.Dir(g))
	}
	var caps []string
	for _, m := range ms {
		caps = append(caps, filepath.Base(filepath.Dir(m)))
	}
	sort.Strings(caps)
	if len(caps) == 0 {
		return ""
	}
	return caps[len(caps)-1]
}

// State follows the records' hand and is its one line, with the events; layer is the newest layer's
// line for the commit ("-": none).
func State(capture string, segs int, recs []any, layer string) (string, []nnmj.Event) {
	tb := nnmj.NewTable()
	h := nnmj.NewHand()
	var evs []nnmj.Event
	for _, r := range recs {
		for _, e := range tb.Feed(r) {
			h.Follow(e)
			evs = append(evs, e)
		}
	}
	return line(capture, segs, len(evs), h, layer), evs
}

// line is the hand as the state line: what the conversation reads, whichever way the hand was
// followed to where it is (State, Replay).  greedy= and layer= are hints beside each other — this
// program's tile, and the line of linux1's newest layer for the commit (layer=<n>:<line>, "-" while
// linux1 has not pushed it) — neither an answer, neither waited for.
func line(capture string, segs, events int, h *nnmj.Hand, layer string) string {
	seen := h.Seen
	if len(seen) > 8 {
		seen = seen[len(seen)-8:]
	}
	pending := h.Pending
	if pending == "" {
		pending = "none"
	}
	// no greedy=: a tile of this program's on the line was the answer — 12/29 10:15-10:18 each of the
	// hand's 26 answers taken was the line's greedy=, the conversation, with no thinking, copying it;
	// the person, 12/21: 本地程序不做决策
	return fmt.Sprintf("capture=%s segments=%d events=%d deal=%d seat=%d pending=%s seq=%d drawn=%s offer=%s hand=[%s] seen=[%s] played=%s after=%s layer=%s settled=%v",
		capture, segs, events, h.Deals, h.MySeat, pending, h.Seq, dash(h.Drawn), dash(h.Offer), h.Text(), strings.Join(seen, " "), dash(h.Played), h.AfterText(), dash(layer), h.Settled)
}

func dash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

// Checkout is the directory the repository is read from and the commit it is at: a URL (12/18
// 03:31 3c2437e0 gave fddsgame the repository's URL as its prompt gives it, four times, and read
// "segments=0" each time before writing a reader of its own) is cloned into a cache once and fetched
// and reset to its default branch on every run after; a local directory is read as it is.
func Checkout(arg string) (string, string, error) {
	if !strings.Contains(arg, "://") && !strings.HasPrefix(arg, "git@") {
		return arg, gitHead(arg), nil
	}
	base, err := os.UserCacheDir()
	if err != nil {
		base = os.TempDir()
	}
	sum := sha256.Sum256([]byte(arg))
	dir := filepath.Join(base, "fddsgame", hex.EncodeToString(sum[:6]))
	if _, err := os.Stat(filepath.Join(dir, ".git")); err != nil {
		os.RemoveAll(dir)
		if out, err := exec.Command("git", "clone", "-q", arg, dir).CombinedOutput(); err != nil {
			return "", "", fmt.Errorf("git clone: %v: %s", err, strings.TrimSpace(redact(string(out), arg)))
		}
	} else {
		// the capture's branch and the layers' only — not answers, hand and logs, which move as often
		// in a hand and are not read here (12/30 01:27-01:29: a read a tool call, 2-3 s each); the
		// layers' as a pattern, so a repository with none is fetched too
		fetch := []string{"fetch", "-q", "--no-tags", "origin", "+refs/heads/main:refs/remotes/origin/main", "+refs/heads/" + layerBranch + "*:refs/remotes/origin/" + layerBranch + "*"}
		for _, a := range [][]string{fetch, {"reset", "-q", "--hard", "origin/main"}} {
			if out, err := exec.Command("git", append([]string{"-C", dir}, a...)...).CombinedOutput(); err != nil {
				return "", "", fmt.Errorf("git %s: %v: %s", a[0], err, strings.TrimSpace(redact(string(out), arg)))
			}
		}
	}
	return dir, gitHead(dir), nil
}

// layerBranch is the capture repository's branch linux1 pushes its layers' lines to (kernel
// FddsLayerBranch), one empty commit a line: "<sha> <n>:<line>".
var layerBranch = "layers"

// layerOf is the layers' line for commit sha — "<n>:<line>" from the newest commit of the layers'
// branch that names it, as fetched with the rest (origin/layers, or the branch itself in a checkout
// read as it is) — or "-": linux1 has not pushed it, and the conversation does not wait for it.
func layerOf(dir, sha string) string {
	for _, ref := range []string{"refs/remotes/origin/" + layerBranch, "refs/heads/" + layerBranch} {
		out, err := exec.Command("git", "-C", dir, "log", "-300", "--format=%s", ref, "--").Output()
		if err != nil {
			continue
		}
		for _, l := range strings.Split(string(out), "\n") {
			if f := strings.Fields(l); len(f) == 2 && f[0] == sha {
				return f[1]
			}
		}
		return "-"
	}
	return "-"
}

func gitHead(dir string) string {
	out, err := exec.Command("git", "-C", dir, "rev-parse", "HEAD").Output()
	if err != nil {
		return "-"
	}
	return strings.TrimSpace(string(out))
}

// redact: git's messages carry the URL, token and all
func redact(s, url string) string { return strings.ReplaceAll(s, url, "<repository>") }

// isTheRepository: a local repository argument is the repository's top, not a directory in it (a
// capture's) — said with the top to give instead.  A URL's clone is always its top.
func isTheRepository(repo, arg string) error {
	if strings.Contains(arg, "://") || strings.HasPrefix(arg, "git@") {
		return nil
	}
	out, err := exec.Command("git", "-C", repo, "rev-parse", "--show-toplevel").Output()
	if err != nil {
		return nil // not a git checkout: as it was read before
	}
	top, _ := filepath.EvalSymlinks(strings.TrimSpace(string(out)))
	abs, _ := filepath.Abs(repo)
	if here, err := filepath.EvalSymlinks(abs); err == nil {
		abs = here
	}
	if top != "" && top != abs {
		return fmt.Errorf("%s is a directory in the repository %s, not the repository: give %s (its newest capture is read when -capture is left out)", repo, top, top)
	}
	return nil
}
