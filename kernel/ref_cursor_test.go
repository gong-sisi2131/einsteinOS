package kernel

import (
	"strings"
	"testing"
)

// 11/03: commit 0 of 2438 completed ("2437 remaining") and nothing came next.
func TestTheCursorMovesOnlyAfterACompletePipeline(t *testing.T) {
	const pid = 77001
	if advanceAfterPipeline(pid, "Niko1221", "Strata") {
		t.Fatal("nothing bound: nothing to advance from")
	}
	recordRefBound(pid, "Niko1221/Strata", boundRef{Idx: 0, SHA: "01529aaa82b9f5c5", Total: 2438})
	before, _ := PRStepCount(pid)
	if !advanceAfterPipeline(pid, "Niko1221", "Strata") {
		t.Fatal("2437 commits remain")
	}
	prStepsMu.Lock()
	steps := append([]*Step{}, prSteps[pid][before:]...)
	prStepsMu.Unlock()
	if len(steps) != 2 || steps[0].Kind != STEP_REF_BIND || steps[0].Command != "start=1" || steps[1].Kind != STEP_DEV_FROM_THEOREMS {
		t.Fatalf("queued %+v", steps)
	}
	if got := ref_bind_cursor(pid, "Niko1221", "Strata"); got != 1 {
		t.Fatalf("cursor %d", got)
	}
	// the last commit: nothing more
	recordRefBound(pid, "Niko1221/Strata", boundRef{Idx: 2437, SHA: "ffff", Total: 2438})
	if advanceAfterPipeline(pid, "Niko1221", "Strata") {
		t.Fatal("past the last commit")
	}
}

// commit 1's dev branch starts from commit 0's completed branch, not from main (where
// commit 0's verified code is not: its PR is opened, not merged)
func TestTheNextCommitsDevBranchStartsFromTheLastCompletedOne(t *testing.T) {
	_, clone := fetchFixture(t) // remote: main + einsteinOS/theory
	gitT(t, clone, "checkout", "-q", "-b", "einsteinOS/dev-commit0")
	write(t, clone, "include/baloon/f16_conversion.hpp", "// verified in commit 0's pipeline\n")
	gitT(t, clone, "add", "-A")
	gitT(t, clone, "commit", "-q", "-m", "unit 1 verified")
	gitT(t, clone, "push", "-q", "origin", "einsteinOS/dev-commit0")
	gitT(t, clone, "checkout", "-q", "main")

	const devRepo = "o/next-base"
	if devNewBranchBase(devRepo) != "main" {
		t.Fatal("first pipeline: main")
	}
	recordCompletedBranch(devRepo, "einsteinOS/dev-commit0")
	if err := gitUseBranchFromRemote(clone, "einsteinOS/dev-commit1", devNewBranchBase(devRepo)); err != nil {
		t.Fatal(err)
	}
	if cur := gitT(t, clone, "branch", "--show-current"); cur != "einsteinOS/dev-commit1" {
		t.Fatalf("on %q", cur)
	}
	if out := gitT(t, clone, "show", "HEAD:include/baloon/f16_conversion.hpp"); out != "// verified in commit 0's pipeline" {
		t.Fatalf("commit 0's code missing from commit 1's branch: %q", out)
	}
	// other dev repos are not affected
	if devNewBranchBase("o/other") != "main" {
		t.Fatal("base leaked across dev repos")
	}
}

// 12/18 12:38–16:43 einsteinOS 304a4290b38e's theory was blocked four times (0/46 files
// covered, every chunk junk while the only account answered with pages); each time the dev step
// after it ran on the commit bound before — 7ce10f9b63d6, completed at 04:27 — planned 0 units,
// "completed" it again, made the empty dev-40f97beaf9 the next base and queued commit 7 anew,
// until the run's 20 steps were spent. A blocked commit is not developed, not completed and
// moves no base: its ref_bind is queued again, and the dev step after it.
func TestADevStepAfterABlockedTheoryCompletesNothing(t *testing.T) {
	const pid = 77002
	recordRefBound(pid, "gong-sisi2131/einsteinOS", boundRef{Idx: 6, SHA: "7ce10f9b63d6", Total: 1959})
	recordRefBound(pid, "gong-sisi2131/einsteinOS", boundRef{Idx: 7, SHA: "304a4290b38e", Total: 1959,
		Blocked: "theory coverage gate BLOCKED gong-sisi2131/einsteinOS@304a4290b38e: 0/46 files covered (0% < 50% required)"})
	devBasesMu.Lock()
	bases := len(devBases)
	devBasesMu.Unlock()
	before, _ := PRStepCount(pid)
	_, err := dev_from_theorems(pid, &Step{Kind: STEP_DEV_FROM_THEOREMS, Owner: "gong-sisi2131", Repo: "einsteinOS"})
	if err == nil || !strings.Contains(err.Error(), "304a4290b38e") || !strings.Contains(err.Error(), "0/46") {
		t.Fatalf("the dev step after a blocked theory: %v", err)
	}
	prStepsMu.Lock()
	steps := append([]*Step{}, prSteps[pid][before:]...)
	prStepsMu.Unlock()
	if len(steps) != 2 || steps[0].Kind != STEP_REF_BIND || steps[0].Command != "start=7" || steps[1].Kind != STEP_DEV_FROM_THEOREMS {
		t.Fatalf("queued %+v", steps)
	}
	devBasesMu.Lock()
	defer devBasesMu.Unlock()
	if len(devBases) != bases {
		t.Fatalf("a base moved: %v", devBases)
	}
}
