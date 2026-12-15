package kernel

// ref_cursor.go — after one pr_pipeline completes, the next reference commit.
//
// The smallest stored unit is one pr_pipeline: theory for one reference commit, then every
// dev unit verified on the real machine and reviewed. On 2026/11/03 that completed for
// commit 0 of Niko1221/Strata ("2437 remaining") and the kernel stopped: ref_bind_at could
// already start from any index ("start=N"), but nothing asked it to. Now ref_bind_at records
// which commit it bound, and when the dev step completes the kernel queues ref_bind for the
// next commit and a dev step for it — the cursor moves only after a complete pipeline.

import (
	"fmt"
	"log"
	"strings"
	"sync"
)

type boundRef struct {
	Idx   int    // index of the bound commit in the reference's history
	SHA   string // its sha
	Total int    // commits in the history
}

var (
	refBoundMu sync.Mutex
	refBound   = map[int64]map[string]boundRef{} // pid → owner/repo → the commit ref_bind bound
)

func recordRefBound(pid int64, repo string, b boundRef) {
	refBoundMu.Lock()
	defer refBoundMu.Unlock()
	if refBound[pid] == nil {
		refBound[pid] = map[string]boundRef{}
	}
	refBound[pid][repo] = b
}

func refBoundOf(pid int64, repo string) (boundRef, bool) {
	refBoundMu.Lock()
	defer refBoundMu.Unlock()
	b, ok := refBound[pid][repo]
	return b, ok
}

const refCursorLogFmt = "ref_cursor: %[1]s pipeline complete for commit %[2]d (%[3]s); next: commit %[4]d of %[5]d (%[6]d remaining after it)"

// advanceAfterPipeline queues the next commit's pipeline (ref_bind start=idx+1, then the
// dev step) and reports whether there was one.
func advanceAfterPipeline(pid int64, owner, repo string) bool {
	full := owner + "/" + repo
	b, ok := refBoundOf(pid, full)
	if !ok {
		log.Printf("ref_cursor: %s pipeline complete, but no bound commit is recorded — not advancing", full)
		return false
	}
	next := b.Idx + 1
	if next >= b.Total {
		log.Printf("ref_cursor: %s pipeline complete for the last commit (%d of %d)", full, b.Idx, b.Total)
		return false
	}
	log.Printf(refCursorLogFmt, full, b.Idx, short_sha(b.SHA), next, b.Total, b.Total-next-1)
	saveCursor(func(st *cursorState) { st.Next[full] = next })
	pr_push_step(pid, &Step{Kind: STEP_REF_BIND, Owner: owner, Repo: repo, Command: fmt.Sprintf("start=%d", next)})
	pr_push_step(pid, &Step{Kind: STEP_DEV_FROM_THEOREMS, Owner: owner, Repo: repo})
	return true
}

// ---- the base a new dev branch starts from --------------------------------------------------

// A dev branch that does not exist yet is created from a base. It was always "main" — but
// the previous commit's verified code is on the previous pipeline's dev branch (its PR into
// main is opened, not merged), so commit N+1 would have started without commit N's code.
// The base is now the dev branch of the last completed pipeline for that dev repo.
var (
	devBasesMu sync.Mutex
	devBases   = map[string]string{} // dev repo → branch of its last completed pipeline
)

// devDefaultBase is where a dev repo's first pipeline starts.
var devDefaultBase = "main"

func recordCompletedBranch(devRepo, branch string) {
	ref := refOfDevBranch(branch)
	devBasesMu.Lock()
	defer devBasesMu.Unlock()
	devBases[devRepo] = branch
	if ref != "" {
		if devBasesByRef[devRepo] == nil {
			devBasesByRef[devRepo] = map[string]string{}
		}
		devBasesByRef[devRepo][ref] = branch
	}
	saveCursor(func(st *cursorState) {
		st.Bases[devRepo] = branch
		if ref != "" {
			if st.BasesByRef[devRepo] == nil {
				st.BasesByRef[devRepo] = map[string]string{}
			}
			st.BasesByRef[devRepo][ref] = branch
		}
	})
	log.Printf("ref_cursor: %s: the next pipeline of %s starts from %s", devRepo, map[bool]string{true: ref, false: "this dev repo"}[ref != ""], branch)
}

// ---- one dev repo, several references ------------------------------------------------------
//
// 12/10 chen-daqi312/moonds is developed against two references, einsteinOS (the system, Go)
// and eProsima/Fast-DDS (its communication layer, C++), each unfolded commit by commit. The
// queue takes them in turn — a completed pipeline appends the next commit of its reference
// behind the other's steps — and the base a new dev branch started from was the dev repo's last
// completed pipeline, whichever reference it was: commit N+1 of einsteinOS would have started
// from Fast-DDS's commit-M branch, or not, by which finished first. The base is now per
// reference: a reference's next commit starts from its own last completed pipeline, its first
// from main. A dev repo that has no base recorded per reference (one stored before this, with
// one reference) keeps its one base.

var (
	devBasesByRef  = map[string]map[string]string{} // dev repo → reference → branch (under devBasesMu)
	devBranchRefMu sync.Mutex
	devBranchRef   = map[string]string{} // dev branch → the reference it develops
)

// registerDevBranch records which reference a dev branch develops (devBranchFor names it).
func registerDevBranch(branch, ref string) {
	devBranchRefMu.Lock()
	defer devBranchRefMu.Unlock()
	devBranchRef[branch] = ref
}

// refOfDevBranch: the reference a dev branch, or a unit's wip or -cont branch of it, develops
// ("" if no dev branch of this process is it or its prefix).
func refOfDevBranch(branch string) string {
	devBranchRefMu.Lock()
	defer devBranchRefMu.Unlock()
	if r, ok := devBranchRef[branch]; ok {
		return r
	}
	best, ref := 0, ""
	for b, r := range devBranchRef {
		if len(b) > best && strings.HasPrefix(branch, b+"-wip-") {
			best, ref = len(b), r
		}
	}
	return ref
}

// devNewBranchBaseFor: the branch the dev branch `branch` of devRepo is created from, if it
// does not exist yet — its reference's last completed pipeline.
func devNewBranchBaseFor(devRepo, branch string) string {
	ref := refOfDevBranch(branch)
	if ref == "" {
		return devNewBranchBase(devRepo)
	}
	devBasesMu.Lock()
	byRef := devBasesByRef[devRepo]
	devBasesMu.Unlock()
	if len(byRef) == 0 {
		byRef = storedBasesByRef(devRepo)
	}
	if b := byRef[ref]; b != "" {
		return b
	}
	if len(byRef) > 0 { // bases are kept per reference here, and this one has none yet
		return devDefaultBase
	}
	return devNewBranchBase(devRepo)
}

// devNewBranchBase: the branch a new dev branch of devRepo is created from.
func devNewBranchBase(devRepo string) string {
	devBasesMu.Lock()
	defer devBasesMu.Unlock()
	if b := devBases[devRepo]; b != "" {
		return b
	}
	if b := storedBase(devRepo); b != "" {
		return b
	}
	return devDefaultBase
}

// ---- the completion PR, at a reference's last commit -------------------------------------------
//
// 12/15 08:42 moonds' first pipeline, einsteinOS's commit 0 of 1959, opened chen-daqi312/moonds#1:
// a pipeline opened its dev branch's completion PR whenever it completed, and unfolded commit by
// commit a reference gives a dev branch for each commit — einsteinOS's 1959 and Fast-DDS's 6074 would
// have been as many PRs. The work of a commit is its dev branch, where the next commit starts; the PR
// is the reference's end: its last commit, or the one commit a run without an unfolding was given.

const completionPRWaitsFmt = "dev_from_theorems: %[1]s commit %[2]d of %[3]d complete — the completion PR waits for its last commit; the work is %[4]s"

// refPipelineAtLast: whether the pipeline pid runs for full is its reference's last commit (or no
// unfolding is bound for it), and where it is.
func refPipelineAtLast(pid int64, full string) (last bool, idx, total int) {
	b, ok := refBoundOf(pid, full)
	if !ok {
		return true, 0, 1
	}
	return b.Idx >= b.Total-1, b.Idx, b.Total
}

// completionPR opens the dev branch's completion PR at the reference's last commit only.
func completionPR(pid int64, step *Step, repo, branch string, verdicts []string) {
	full := step.Owner + "/" + step.Repo
	if last, idx, total := refPipelineAtLast(pid, full); !last {
		log.Printf(completionPRWaitsFmt, full, idx, total, branch)
		return
	}
	devCompletionPR(pid, step.Owner, step.Repo, repo, branch, step.SHA, verdicts)
}
