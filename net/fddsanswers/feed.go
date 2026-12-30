package fddsanswers

// feed: the answers as the kernel takes them, read from its feed (kernel/fdds_feed.go, through
// `ssh -L` from PC1) — each a server-sent event with its commit, its choice and the state it was made
// for — as the Answer the branch's watcher gives, at once: not after the answer went to GitHub and was
// read back from it (12/30 01:28-01:29: 2.8-5.6 s to the branch, then the poll).

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// feedAnswer is the kernel's FddsFeedAnswer as it comes.
type feedAnswer struct {
	Sha     string   `json:"sha"`
	Choice  string   `json:"choice"`
	Seq     string   `json:"seq"`
	Kind    string   `json:"kind"`
	Pending string   `json:"pending"`
	Drawn   string   `json:"drawn"`
	Hand    []string `json:"hand"`
	Took    float64  `json:"took"`
}

// Feed reads the feed at url until ctx is done — again a second after it drops — and gives each
// answer to each, with the seconds the kernel took to send it; say hears of the feed opened, and of
// it lost once until it is open again (no tunnel up: one line, not one a second).
func Feed(ctx context.Context, url string, each func(Answer, float64), say func(string)) {
	failing := false // a failure said once, until the feed is open again
	for ctx.Err() == nil {
		opened := false
		err := feedOnce(ctx, url, each, func(s string) { opened = true; failing = false; say(s) })
		if ctx.Err() != nil {
			return
		}
		if !failing || opened {
			say(fmt.Sprintf("fddsanswers: the feed %s: %v; read again every second (the answers branch meanwhile)", url, err))
			failing = true
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Second):
		}
	}
}

func feedOnce(ctx context.Context, url string, each func(Answer, float64), say func(string)) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("status %s", resp.Status)
	}
	say("fddsanswers: the feed " + url + " is open: answers as the kernel takes them")
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 64*1024), 1<<20)
	for sc.Scan() {
		l, ok := strings.CutPrefix(sc.Text(), "data: ")
		if !ok {
			continue // a comment (": ping") or the blank line between events
		}
		var f feedAnswer
		if err := json.Unmarshal([]byte(l), &f); err != nil || f.Sha == "" || f.Choice == "" {
			continue
		}
		each(Answer{Sha: f.Sha, Choice: f.Choice, Seq: f.Seq, Kind: f.Kind, Pending: f.Pending, Drawn: f.Drawn, Hand: f.Hand, By: "kernel"}, f.Took) // the feed sends the kernel's only
	}
	if err := sc.Err(); err != nil {
		return err
	}
	return fmt.Errorf("closed")
}
