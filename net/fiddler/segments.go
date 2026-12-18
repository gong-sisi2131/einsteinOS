package fiddler

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// ReadSegments reads a capture as PC1 pushes it to the capture's repository (fiddler_dds
// send_segments.ps1 -GitRepo): <dir>/seg<N>.saz, each holding only what changed since the push
// before — the game socket's new frames, not the hand from its deal — read in their order as one
// stream of records, so a reader (nnmj.Table, which passes over a frame it has had) gets the whole
// hand: a segment alone is a few frames without their context.  It says how many segments it read.
func ReadSegments(dir, capture string) ([]any, int, error) {
	names, err := filepath.Glob(filepath.Join(dir, "seg*.saz"))
	if err != nil {
		return nil, 0, err
	}
	sort.Strings(names) // seg%06d: the name's order is the push order
	var out []any
	for _, n := range names {
		b, err := os.ReadFile(n)
		if err != nil {
			return nil, 0, err
		}
		recs, err := ReadSaz(strings.NewReader(string(b)), int64(len(b)), capture)
		if err != nil {
			return nil, 0, fmt.Errorf("%s: %w", filepath.Base(n), err)
		}
		out = append(out, recs...)
	}
	return out, len(names), nil
}
