// fddsgame is the hand as it stands at the newest segment PC1 pushed to the capture's repository,
// for the live fdds conversation to run in its sandbox and answer from — one command, in Go as the
// kernel is, not a reader the conversation writes (12/18 02:53-02:58 e6a5cacc and 1b6e800b spent
// 26 and 11 tool calls, 3 and 2 minutes, before their one answer, past its deadline).
//
//	fddsgame [-capture NAME] [-events] REPOSITORY
//
// It reads <REPOSITORY>/<capture>/seg*.saz in order (the newest capture when none is named), follows
// the hand (nnmj.Hand) and prints one line: the capture, the segments and events read, this player's
// seat, the decision pending and what it follows (seq, drawn, offer), the hand, the last discards on
// the table, an answer made at once (nnmj.Greedy) and whether the hand is settled.
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"google.golang.org/adk/v2/net/fiddler"
	"google.golang.org/adk/v2/net/nnmj"
)

func main() {
	capture := flag.String("capture", "", "the capture's directory in the repository (default: the newest)")
	events := flag.Bool("events", false, "print each event's line before the state")
	flag.Parse()
	if flag.NArg() != 1 {
		fmt.Fprintln(os.Stderr, "usage: fddsgame [-capture NAME] [-events] REPOSITORY")
		os.Exit(2)
	}
	repo := flag.Arg(0)
	if *capture == "" {
		*capture = newestCapture(repo)
		if *capture == "" {
			fmt.Fprintln(os.Stderr, "fddsgame: no <capture>/seg*.saz in", repo)
			os.Exit(1)
		}
	}
	recs, segs, err := fiddler.ReadSegments(filepath.Join(repo, *capture), *capture)
	if err != nil {
		fmt.Fprintln(os.Stderr, "fddsgame:", err)
		os.Exit(1)
	}
	line, evs := State(*capture, segs, recs)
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
