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
// the table, an answer made at once (nnmj.Greedy) and whether the hand is settled.
package main

import (
	"crypto/sha256"
	"encoding/hex"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"google.golang.org/adk/v2/net/fiddler"
	"google.golang.org/adk/v2/net/nnmj"
)

func main() {
	capture := flag.String("capture", "", "the capture's directory in the repository (default: the newest)")
	events := flag.Bool("events", false, "print each event's line before the state")
	answer := flag.Bool("answer", true, "push the greedy answer of a pending decision to the answers branch (a repository URL only)")
	choice := flag.String("choice", "", "push this choice (a tile, pong or pass) for the pending decision instead of the greedy one")
	flag.Parse()
	if flag.NArg() != 1 {
		fmt.Fprintln(os.Stderr, "usage: fddsgame [-capture NAME] [-events] REPOSITORY")
		os.Exit(2)
	}
	dir := flag.Arg(0)
	repo, head, err := Checkout(dir)
	if err != nil {
		fmt.Fprintln(os.Stderr, "fddsgame:", err)
		os.Exit(1)
	}
	if *capture == "" {
		*capture = newestCapture(repo)
		if *capture == "" {
			fmt.Fprintln(os.Stderr, "fddsgame: no <capture>/seg*.saz in", repo)
			os.Exit(1)
		}
	}
	recs, segs, err := fiddler.ReadSegments(filepath.Join(repo, *capture), *capture)
	if err == nil && segs == 0 {
		err = fmt.Errorf("no seg*.saz in %s", filepath.Join(repo, *capture))
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "fddsgame:", err)
		os.Exit(1)
	}
	line, evs := State(*capture, segs, recs)
	line = "sha=" + head + " " + line
	switch {
	case *choice != "" && dir != repo:
		line += " answered=" + Choose(repo, line, *choice)
	case *answer && dir != repo:
		line += " answered=" + Answer(repo, line)
	}
	if *events {
		for _, e := range evs {
			fmt.Println(nnmj.Line(e))
		}
	}
	fmt.Println(line)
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

// State follows the records' hand and is its one line, with the events.
func State(capture string, segs int, recs []any) (string, []nnmj.Event) {
	tb := nnmj.NewTable()
	h := nnmj.NewHand()
	var evs []nnmj.Event
	for _, r := range recs {
		for _, e := range tb.Feed(r) {
			h.Follow(e)
			evs = append(evs, e)
		}
	}
	seen := h.Seen
	if len(seen) > 8 {
		seen = seen[len(seen)-8:]
	}
	pending := h.Pending
	if pending == "" {
		pending = "none"
	}
	return fmt.Sprintf("capture=%s segments=%d events=%d seat=%d pending=%s seq=%d drawn=%s offer=%s hand=[%s] seen=[%s] greedy=%s settled=%v",
		capture, segs, len(evs), h.MySeat, pending, h.Seq, dash(h.Drawn), dash(h.Offer), h.Text(), strings.Join(seen, " "), dash(nnmj.Greedy(h)), h.Settled), evs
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
		for _, a := range [][]string{{"fetch", "-q", "origin"}, {"reset", "-q", "--hard", "origin/HEAD"}} {
			if out, err := exec.Command("git", append([]string{"-C", dir}, a...)...).CombinedOutput(); err != nil {
				return "", "", fmt.Errorf("git %s: %v: %s", a[0], err, strings.TrimSpace(redact(string(out), arg)))
			}
		}
	}
	return dir, gitHead(dir), nil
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
