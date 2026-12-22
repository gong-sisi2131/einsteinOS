package kernel

import (
	"os"
	"path/filepath"
	"testing"
)

// The newest layer is the highest number committed — not one written and not kept (3, not in the
// commit), not the one a test would call better — with the hand's ref it was made up to.
func TestTheNewestCommittedLayerIsTheOneTaken(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "fdds_layers")
	if n, upto := fddsLayersNewest(dir); n != 0 || upto != "" {
		t.Fatalf("no repository: %d %q", n, upto)
	}
	if err := fddsLayersInit(dir); err != nil {
		t.Fatal(err)
	}
	if err := fddsLayersInit(dir); err != nil { // again: nothing changes
		t.Fatal(err)
	}
	if n, _ := fddsLayersNewest(dir); n != 0 {
		t.Fatalf("an empty repository has layer %d", n)
	}
	for _, l := range []struct{ n, upto string }{{"1", "aaa"}, {"2", "bbb"}, {"10", "ccc"}} {
		os.MkdirAll(filepath.Join(dir, l.n), 0o755)
		os.WriteFile(filepath.Join(dir, l.n, "upto"), []byte(l.upto+"\n"), 0o644)
		os.WriteFile(filepath.Join(dir, l.n, "infer"), []byte("#!/bin/sh\necho x\n"), 0o755)
	}
	gitT(t, dir, "add", "1", "2", "10")
	gitT(t, dir, "commit", "-qm", "layers")
	os.MkdirAll(filepath.Join(dir, "11"), 0o755) // written, not kept
	os.WriteFile(filepath.Join(dir, "11", "upto"), []byte("ddd\n"), 0o644)
	if n, upto := fddsLayersNewest(dir); n != 10 || upto != "ccc" {
		t.Fatalf("newest: %d %q, want 10 ccc", n, upto)
	}
}
