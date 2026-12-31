package main

// kept: the table and hand as they were after the last segment a read followed, kept in the clone's
// .git beside the cache, and taken up by the next read, which follows only the segments after it —
// not the capture from its first segment at every read: 12/31 a capture of 12000 segments was
// followed whole at every read, 7-10 s a read, a decision's answer 14-16 s after it.  The person,
// 12/31: 预热阶段已经给了充足的时间了。后续continue就可以了 — the lobby's first read follows the capture
// once, the hand's reads go on from it.

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"

	"google.golang.org/adk/v2/net/fiddler"
	"google.golang.org/adk/v2/net/nnmj"
)

// keptVersion: the kept state's form — one kept by another form is not taken up.
const keptVersion = 1

// keepState: reads keep their state and go on from it; off for -events, which prints every event.
var keepState = true

// kept is the state set down after a read: the capture, the last segment followed (its number, how
// many segments up to it, its bytes' sha256), and the table and hand then.
type kept struct {
	Version int
	Capture string
	Last    int
	Count   int
	Sum     string
	Table   nnmj.TableSave
	Hand    nnmj.HandSave
}

// keptPath: where a repository's kept state of a capture is, "" for none (no .git to keep it in).
func keptPath(repo, capture string) string {
	git := filepath.Join(repo, ".git")
	if fi, err := os.Stat(git); err != nil || !fi.IsDir() {
		return ""
	}
	return filepath.Join(git, "fddsgame-kept-"+capture+".json")
}

func fileSum(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

// follow follows a capture's segments to its newest: from the kept state when it matches what is
// there (the capture, the form, its last segment's bytes and the count up to it), from the first
// segment otherwise; the hand, the segments in all and the events followed in this read.  The state
// after is kept again — set down at the newest of the last few segments with no message
// half-assembled.
func follow(repo, capture string) (*nnmj.Hand, int, []nnmj.Event, error) {
	names, err := fiddler.SegmentFiles(filepath.Join(repo, capture))
	if err != nil || len(names) == 0 {
		return nil, len(names), nil, err
	}
	tb, h, start := nnmj.NewTable(), nnmj.NewHand(), 0
	path := ""
	if keepState {
		path = keptPath(repo, capture)
	}
	if path != "" {
		if b, err := os.ReadFile(path); err == nil {
			var k kept
			if json.Unmarshal(b, &k) == nil && k.Version == keptVersion && k.Capture == capture && k.Count >= 1 && k.Count <= len(names) &&
				fiddler.SegmentNumber(names[k.Count-1]) == k.Last && fileSum(names[k.Count-1]) == k.Sum {
				tb, h, start = nnmj.RestoreTable(k.Table), nnmj.RestoreHand(k.Hand), k.Count
			}
		}
	}
	var evs []nnmj.Event
	var save *kept
	for i := start; i < len(names); i++ {
		recs, err := fiddler.ReadSegment(names[i], capture)
		if err != nil {
			return nil, len(names), nil, err
		}
		for _, r := range recs {
			for _, e := range tb.Feed(r) {
				h.Follow(e)
				evs = append(evs, e)
			}
		}
		if path != "" && i >= len(names)-5 { // the last few: set down where no message is open
			if ts, ok := tb.Save(); ok {
				save = &kept{Version: keptVersion, Capture: capture, Last: fiddler.SegmentNumber(names[i]), Count: i + 1, Sum: fileSum(names[i]), Table: ts, Hand: h.Save()}
			}
		}
	}
	if save != nil {
		if b, err := json.Marshal(save); err == nil {
			tmp := path + ".tmp"
			if os.WriteFile(tmp, b, 0o644) == nil {
				os.Rename(tmp, path)
			}
		}
	}
	return h, len(names), evs, nil
}
