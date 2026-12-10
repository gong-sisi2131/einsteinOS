package kernel

import (
	"path/filepath"
	"testing"
)

func isolateCursor(t *testing.T) {
	old := cursorPath
	p := filepath.Join(t.TempDir(), "cursor.json")
	cursorPath = func() string { return p }
	devBasesMu.Lock()
	oldBases, oldByRef := devBases, devBasesByRef
	devBases, devBasesByRef = map[string]string{}, map[string]map[string]string{}
	devBasesMu.Unlock()
	devBranchRefMu.Lock()
	oldRefs := devBranchRef
	devBranchRef = map[string]string{}
	devBranchRefMu.Unlock()
	t.Cleanup(func() {
		cursorPath = old
		devBasesMu.Lock()
		devBases, devBasesByRef = oldBases, oldByRef
		devBasesMu.Unlock()
		devBranchRefMu.Lock()
		devBranchRef = oldRefs
		devBranchRefMu.Unlock()
	})
}

// 12/10 moonds is developed against einsteinOS and Fast-DDS, each commit by commit, the queue
// taking them in turn: each reference's next commit starts from its own last completed pipeline,
// never from the other's, whichever finished last.
func TestEachReferenceOfADevRepoStartsFromItsOwnLastCompletedPipeline(t *testing.T) {
	isolateCursor(t)
	const dev, os, dds = "chen-daqi312/moonds", "gong-sisi2131/einsteinOS", "eProsima/Fast-DDS"
	os0, dds0 := devBranchFor(os, "ad5cf5ab0000", 1), devBranchFor(dds, "ebca88350000", 1)
	if b := devNewBranchBaseFor(dev, os0); b != "main" {
		t.Fatalf("einsteinOS's first commit: %s", b)
	}
	recordCompletedBranch(dev, os0)
	if b := devNewBranchBaseFor(dev, dds0); b != "main" {
		t.Errorf("Fast-DDS's first commit started from einsteinOS's branch %s", b)
	}
	recordCompletedBranch(dev, dds0)
	os1 := devBranchFor(os, "ad5cf5ab0001", 1)
	if b := devNewBranchBaseFor(dev, os1); b != os0 {
		t.Errorf("einsteinOS's commit 1 starts from %s, not its commit 0 %s (Fast-DDS completed last)", b, os0)
	}
	if b := devNewBranchBaseFor(dev, devWipBranch(os1, "u1")); b != os0 {
		t.Errorf("a unit's wip branch of einsteinOS's commit 1: %s", b)
	}
	if b := devNewBranchBaseFor(dev, devContBranch(os1, "u1")); b != os0 {
		t.Errorf("a unit's -cont branch of einsteinOS's commit 1: %s", b)
	}
	if b := devNewBranchBaseFor(dev, devBranchFor(dds, "ebca88350001", 1)); b != dds0 {
		t.Errorf("Fast-DDS's commit 1 starts from %s, not its commit 0 %s", b, dds0)
	}
	// a new process: what is in memory is gone, the dev step names its branch again
	devBasesMu.Lock()
	devBases, devBasesByRef = map[string]string{}, map[string]map[string]string{}
	devBasesMu.Unlock()
	devBranchRefMu.Lock()
	devBranchRef = map[string]string{}
	devBranchRefMu.Unlock()
	if b := devNewBranchBaseFor(dev, devBranchFor(os, "ad5cf5ab0001", 1)); b != os0 {
		t.Errorf("after a restart einsteinOS's commit 1 starts from %s", b)
	}
}

// a dev repo whose one base was stored before bases were kept per reference (baloon against
// Strata) goes on from it
func TestADevRepoWithOneStoredBaseKeepsIt(t *testing.T) {
	isolateCursor(t)
	saveCursor(func(st *cursorState) { st.Bases["zeng-bin3123/baloon"] = "einsteinOS/dev-c880662efd" })
	if b := devNewBranchBaseFor("zeng-bin3123/baloon", devBranchFor("Niko1221/Strata", "01529aaa82b9", 1)); b != "einsteinOS/dev-c880662efd" {
		t.Errorf("baloon's next commit starts from %s", b)
	}
	if b := devNewBranchBaseFor("zeng-bin3123/baloon", "einsteinOS/state"); b != "einsteinOS/dev-c880662efd" {
		t.Errorf("a branch of no reference keeps the dev repo's base: %s", b)
	}
}
