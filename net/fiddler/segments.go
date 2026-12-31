package fiddler

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// ReadSegments reads a capture as PC1 pushes it to the capture's repository (fiddler_dds
// send_segments.ps1 -GitRepo): <dir>/seg<N>.saz, each holding only what changed since the push
// before — the game socket's new frames, not the hand from its deal — read in their order as one
// stream of records, so a reader (nnmj.Table, which passes over a frame it has had) gets the whole
// hand: a segment alone is a few frames without their context.  It says how many segments it read.
func ReadSegments(dir, capture string) ([]any, int, error) {
	names, err := SegmentFiles(dir)
	if err != nil {
		return nil, 0, err
	}
	var out []any
	for _, n := range names {
		recs, err := ReadSegment(n, capture)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, recs...)
	}
	return out, len(names), nil
}

// SegmentFiles: a capture's segment files in their order — <dir>/seg<N>.saz or, as the sender now
// writes them, <dir>/<group>/seg<N>.saz in small groups (each push then rewrites a tree of a few
// entries, not the capture's thousands: 12/18 PC1, a segment pushed into a capture of 6887 files took
// 4.0 s, an empty commit 2.8 s), by N.  A reader may follow them one by one and go on after the last
// it followed (cmd/fddsgame's state kept between reads).
func SegmentFiles(dir string) ([]string, error) {
	flat, err := filepath.Glob(filepath.Join(dir, "seg*.saz"))
	if err != nil {
		return nil, err
	}
	grouped, err := filepath.Glob(filepath.Join(dir, "*", "seg*.saz"))
	if err != nil {
		return nil, err
	}
	names := append(flat, grouped...)
	sort.Slice(names, func(i, j int) bool { return segNum(names[i]) < segNum(names[j]) }) // the push order
	return names, nil
}

// SegmentNumber: the N of a segment file seg<N>.saz.
func SegmentNumber(path string) int { return segNum(path) }

// ReadSegment: one segment file's records.
func ReadSegment(path, capture string) ([]any, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	recs, err := ReadSaz(strings.NewReader(string(b)), int64(len(b)), capture)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", filepath.Base(path), err)
	}
	return recs, nil
}

// segNum: the N of seg<N>.saz
func segNum(path string) int {
	n, _ := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(filepath.Base(path), "seg"), ".saz"))
	return n
}
