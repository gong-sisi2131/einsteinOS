package kernel

// branch_moved_ignored.go — a file git ignores is not one the branch changed.
//
// 12/16 14:11-14:49 moonds' unit uf2f42f4db3 (Fast-DDS commit 2) ran again six times, none
// counted as an attempt: "the branch changed files of this delta since the unit started:
// build/uf2f42f4db3/CMakeFiles/CMakeOutput.log". einsteinOS/dev-10eb409e5d never held a file
// under build/ (moonds' .gitignore has build/), in any commit. The kernel's clone did: the
// mirror is primed from the clone's working tree, ignored files and all (primeMirror), each
// conversation's build wrote build/ there, and each rejected tree the attempt parked
// (commitDelta) laid the delta, CMakeOutput.log with it, over the clone's working tree — git
// left it out of the commit, the file stayed changed on disk. branchMovedUnder reads the tip off
// that disk, so the attempt's own park was taken for another unit's commit, and each
// conversation, having ended at a done line with build.sh and test.sh passing, was thrown away.
// A file git ignores and does not track is not the branch's: it is dropped from what moved.

import (
	"bytes"
	"os/exec"
	"strings"
)

// withoutIgnored: moved without the paths git, in the clone at dir, ignores and does not track.
// When git cannot say (dir is no clone, git fails), moved is returned as it is.
func withoutIgnored(dir string, moved []string) []string {
	if len(moved) == 0 {
		return moved
	}
	c := exec.Command("git", "check-ignore", "-z", "--stdin")
	c.Dir = dir
	c.Stdin = strings.NewReader(strings.Join(moved, "\x00") + "\x00")
	out, err := c.Output()
	// exit 1: none of them is ignored; any other failure: git cannot say
	if err != nil {
		if ee, ok := err.(*exec.ExitError); !ok || ee.ExitCode() != 1 {
			return moved
		}
	}
	ignored := map[string]bool{}
	for _, p := range bytes.Split(out, []byte{0}) {
		if len(p) > 0 {
			ignored[string(p)] = true
		}
	}
	var kept []string
	for _, f := range moved {
		if !ignored[f] {
			kept = append(kept, f)
		}
	}
	return kept
}
