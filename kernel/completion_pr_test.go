package kernel

import "testing"

// 12/15 moonds#1 was opened for einsteinOS's commit 0 of 1959: a reference unfolded commit by commit
// opens its completion PR at its last commit only
func TestTheCompletionPRWaitsForTheReferencesLastCommit(t *testing.T) {
	var opened []string
	old := devCompletionPR
	devCompletionPR = func(pid int64, owner, repo, full, branch, sha string, v []string) { opened = append(opened, branch) }
	defer func() { devCompletionPR = old }()
	refBoundMu.Lock()
	saved := refBound
	refBound = map[int64]map[string]boundRef{2: {"gong-sisi2131/einsteinOS": {Idx: 0, SHA: "0c718652cb46", Total: 1959}}}
	refBoundMu.Unlock()
	defer func() { refBoundMu.Lock(); refBound = saved; refBoundMu.Unlock() }()
	step := &Step{Owner: "gong-sisi2131", Repo: "einsteinOS"}

	completionPR(2, step, "gong-sisi2131/einsteinOS", "einsteinOS/dev-0b193cd71a", nil)
	if len(opened) != 0 {
		t.Fatalf("commit 0 of 1959 opened a PR: %v", opened)
	}
	refBoundMu.Lock()
	refBound[2]["gong-sisi2131/einsteinOS"] = boundRef{Idx: 1958, SHA: "ad5cf5ab", Total: 1959}
	refBoundMu.Unlock()
	completionPR(2, step, "gong-sisi2131/einsteinOS", "einsteinOS/dev-last", nil)
	if len(opened) != 1 || opened[0] != "einsteinOS/dev-last" {
		t.Errorf("the last commit opens the PR: %v", opened)
	}
	// a run with no unfolding bound (one commit, the one given) opens it as before
	completionPR(9, &Step{Owner: "Niko1221", Repo: "Strata"}, "Niko1221/Strata", "einsteinOS/dev-one", nil)
	if len(opened) != 2 {
		t.Errorf("a run without an unfolding opens its PR: %v", opened)
	}
}
