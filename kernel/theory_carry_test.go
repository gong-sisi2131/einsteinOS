package kernel

import (
	"strings"
	"testing"
)

// commit 8's theory of einsteinOS, as stored: modules naming their reference files
const carryPrevTheory = "\n## FILE: /mnt/user-data/outputs/SchemaValidation.lean\n/-!\n# MODULE: schema_validation\nSOURCES: internal/jsonschema/validate.go\n-/\ntheorem objA_plain : True := trivial\n\n" +
	"\n## FILE: /mnt/user-data/outputs/AgentInvocation.lean\n/-!\n# MODULE: agent_invocation\nSOURCES: agent/agent.go, agent/invoke.go\n-/\ntheorem invoke_ok : True := trivial\n\n"

const (
	carryPrev = "9931072e5da6ffffffffffffffffffffffffffff"
	carryNext = "187cf61ab51fffffffffffffffffffffffffffff"
)

func withCarry(t *testing.T, prev, next map[string]string) {
	oldPrev, oldBlobs := previousTheoryFn, refBlobsFn
	previousTheoryFn = func(owner, name, sha string) (string, string, bool) { return carryPrev, carryPrevTheory, true }
	refBlobsFn = func(owner, name, sha string) (map[string]string, error) {
		if sha == carryPrev {
			return prev, nil
		}
		return next, nil
	}
	t.Cleanup(func() { previousTheoryFn, refBlobsFn = oldPrev, oldBlobs })
}

var carryHeavy = []string{"agent/agent.go", "agent/invoke.go", "internal/jsonschema/validate.go", "runner/runner.go"}

// A commit that changes no file a module names, and no heavy file, has the earlier commit's
// theory. 12/21 commit 9 (187cf61ab51f) added LICENSE to commit 8 and was theorized again from
// nothing: the planner dc824873 (76 tool calls) and five chunks over 45 files.
func TestACommitThatChangesNoSourceHasTheEarlierTheory(t *testing.T) {
	prev := map[string]string{"agent/agent.go": "a1", "agent/invoke.go": "i1", "internal/jsonschema/validate.go": "v1", "runner/runner.go": "r1"}
	next := map[string]string{"LICENSE": "l1"}
	for k, v := range prev {
		next[k] = v
	}
	withCarry(t, prev, next)
	got, ok := theoryCarriedWhole("gong-sisi2131", "einsteinOS", carryNext, carryHeavy)
	if !ok {
		t.Fatal("commit 9 is theorized again")
	}
	secs := theoryLeanSections(got)
	if len(secs) != 2 || secs[0].path != "AgentInvocation.lean" || secs[1].path != "SchemaValidation.lean" ||
		!strings.Contains(got, "theorem objA_plain") || !strings.Contains(got, "## FILE: "+TheoryOutputsDir+"/SchemaValidation.lean") {
		t.Fatalf("the carried theory is not commit 8's modules as the store renders them:\n%s", got)
	}
	// runner.go, unchanged and named by no module, is no file to theorize
	c, _ := theoryCarryFor("gong-sisi2131", "einsteinOS", carryNext, carryHeavy)
	if len(c.ToDo) != 0 || !c.Sources["agent/invoke.go"] {
		t.Fatalf("carry %+v", c)
	}
}

// A changed file a module names drops that module, and the file is left to theorize; nothing
// is carried whole then.
func TestAChangedSourceDropsItsModule(t *testing.T) {
	prev := map[string]string{"agent/agent.go": "a1", "agent/invoke.go": "i1", "internal/jsonschema/validate.go": "v1", "runner/runner.go": "r1"}
	next := map[string]string{"agent/agent.go": "a1", "agent/invoke.go": "i2", "internal/jsonschema/validate.go": "v1", "runner/runner.go": "r1", "runner/new.go": "n1"}
	withCarry(t, prev, next)
	if _, ok := theoryCarriedWhole("r", "p", carryNext, append(carryHeavy, "runner/new.go")); ok {
		t.Fatal("a theory with a changed source is carried whole")
	}
	c, _ := theoryCarryFor("r", "p", carryNext, append(carryHeavy, "runner/new.go"))
	if len(c.Kept) != 1 || c.Kept[0].path != "SchemaValidation.lean" || strings.Join(c.Dropped, ",") != "AgentInvocation.lean" {
		t.Fatalf("kept %v dropped %v", c.Kept, c.Dropped)
	}
	if strings.Join(c.ToDo, ",") != "agent/agent.go,agent/invoke.go,runner/new.go" {
		t.Fatalf("to theorize %v", c.ToDo)
	}
	// a module that names no file is not carried
	if got := leanSectionSources("/-!\n# MODULE: x\n-/"); len(got) != 0 {
		t.Fatalf("sources %v", got)
	}
}

// ref_theorize takes the carried theory, and stores it as the commit's theory.
func TestRefTheorizeCarriesTheEarlierTheory(t *testing.T) {
	prev := map[string]string{"agent/agent.go": "a1", "agent/invoke.go": "i1", "internal/jsonschema/validate.go": "v1"}
	next := map[string]string{"LICENSE": "l1", "agent/agent.go": "a1", "agent/invoke.go": "i1", "internal/jsonschema/validate.go": "v1"}
	withCarry(t, prev, next)
	old := storedTheoryFn
	storedTheoryFn = func(repo, sha string) (string, string, bool) { return "", "", false }
	defer func() { storedTheoryFn = old }()
	got := ref_theorize(1, "gong-sisi2131", "einsteinOS", carryNext, "", 0, "LICENSE")
	if !strings.Contains(got, "theorem objA_plain") || !strings.Contains(got, "theorem invoke_ok") {
		t.Fatalf("ref_theorize: %q", got)
	}
	if !strings.Contains(theorem_get("gong-sisi2131/einsteinOS", carryNext), "theorem invoke_ok") {
		t.Fatal("the carried theory is not stored as the commit's")
	}
}

const carryNewAgent = "\n## FILE: /mnt/user-data/outputs/AgentInvocation.lean\n/-!\n# MODULE: agent_invocation\nSOURCES: agent/agent.go, agent/invoke.go\n-/\ntheorem invoke_retries : True := trivial\n\n"

func withPartStubs(t *testing.T) (*[][]string, *[]string) {
	oldT, oldS, oldST := theorizeFilesFn, storeComposedTheoryFn, storedTheoryFn
	var theorized [][]string
	var stored []string
	theorizeFilesFn = func(parent int64, owner, name, sha string, files []string, task string) string {
		theorized = append(theorized, append([]string{}, files...))
		return carryNewAgent
	}
	storeComposedTheoryFn = func(owner, name, sha, prevSHA, theory string) { stored = append(stored, theory) }
	storedTheoryFn = func(repo, sha string) (string, string, bool) { return "", "", false }
	t.Cleanup(func() { theorizeFilesFn, storeComposedTheoryFn, storedTheoryFn = oldT, oldS, oldST })
	return &theorized, &stored
}

// Only the files whose module changed are theorized; the commit's theory is the kept modules
// with the new ones, stored whole. Of einsteinOS' commits 8 to 59, 23 change one to three
// source files, and each was theorized over its 45 or so heavy files.
func TestOnlyTheChangedFilesAreTheorized(t *testing.T) {
	prev := map[string]string{"agent/agent.go": "a1", "agent/invoke.go": "i1", "internal/jsonschema/validate.go": "v1", "runner/runner.go": "r1"}
	next := map[string]string{"agent/agent.go": "a1", "agent/invoke.go": "i2", "internal/jsonschema/validate.go": "v1", "runner/runner.go": "r1"}
	withCarry(t, prev, next)
	theorized, stored := withPartStubs(t)
	got, ok := theoryCarriedPart(1, "gong-sisi2131", "einsteinOS", carryNext, carryHeavy, "task")
	if !ok || len(*theorized) != 1 || strings.Join((*theorized)[0], ",") != "agent/agent.go,agent/invoke.go" {
		t.Fatalf("theorized %v (ok %v)", *theorized, ok)
	}
	if !strings.Contains(got, "theorem objA_plain") || !strings.Contains(got, "theorem invoke_retries") || strings.Contains(got, "theorem invoke_ok") {
		t.Fatalf("the theory is not the kept module with the new one:\n%s", got)
	}
	if len(*stored) != 1 || (*stored)[0] != got {
		t.Fatalf("the whole theory is not stored: %d", len(*stored))
	}
	// through ref_theorize
	*theorized, *stored = nil, nil
	if got := ref_theorize(1, "gong-sisi2131", "einsteinOS", carryNext, "", 0, "invoke"); !strings.Contains(got, "theorem objA_plain") || len(*theorized) != 1 {
		t.Fatalf("ref_theorize: %d theorized\n%s", len(*theorized), got)
	}
}

// A restart reads the commit's stored theory; one that holds only the theorized files gets the
// kept modules back, and a stored theory of every file is read as it is.
func TestARestartKeepsTheKeptModules(t *testing.T) {
	prev := map[string]string{"agent/agent.go": "a1", "agent/invoke.go": "i1", "internal/jsonschema/validate.go": "v1"}
	next := map[string]string{"agent/agent.go": "a1", "agent/invoke.go": "i2", "internal/jsonschema/validate.go": "v1"}
	withCarry(t, prev, next)
	_, stored := withPartStubs(t)
	got := theoryWithKept("r", "p", carryNext, carryHeavy, carryNewAgent)
	if !strings.Contains(got, "theorem objA_plain") || !strings.Contains(got, "theorem invoke_retries") || len(*stored) != 1 {
		t.Fatalf("the kept module is not put back (%d stored):\n%s", len(*stored), got)
	}
	whole := carryPrevTheory
	if got := theoryWithKept("r", "p", carryNext, carryHeavy, whole); got != whole {
		t.Fatalf("a stored theory of every file is changed:\n%s", got)
	}
}

// ref_theorize, restarted on a commit whose stored theory holds only its theorized files, gives
// the commit's whole theory.
func TestRefTheorizeRestartedKeepsTheKeptModules(t *testing.T) {
	prev := map[string]string{"agent/agent.go": "a1", "agent/invoke.go": "i1", "internal/jsonschema/validate.go": "v1"}
	next := map[string]string{"agent/agent.go": "a1", "agent/invoke.go": "i2", "internal/jsonschema/validate.go": "v1"}
	withCarry(t, prev, next)
	theorized, _ := withPartStubs(t)
	storedTheoryFn = func(repo, sha string) (string, string, bool) { return carryNewAgent, "d", true }
	got := ref_theorize(1, "gong-sisi2131", "einsteinOS", carryNext, "", 0, "invoke")
	if !strings.Contains(got, "theorem objA_plain") || !strings.Contains(got, "theorem invoke_retries") || len(*theorized) != 0 {
		t.Fatalf("restart: %d theorized\n%s", len(*theorized), got)
	}
}

// A theory one conversation made is stored as the commit's theory. 12/21 Fast-DDS' commit 6
// theory (2159957a, 8 files) was not stored, and a restart would theorize the commit again.
func TestALeafTheoryIsStored(t *testing.T) {
	theorized, stored := withPartStubs(t)
	got := theorizeLeafStored(1, "eProsima", "Fast-DDS", carryNext, []string{"src/cpp/CDRMessage.cpp"}, "task")
	if len(*theorized) != 1 || len(*stored) != 1 || (*stored)[0] != got {
		t.Fatalf("theorized %d, stored %d", len(*theorized), len(*stored))
	}
	theorizeFilesFn = func(parent int64, owner, name, sha string, files []string, task string) string { return "no files" }
	*stored = nil
	theorizeLeafStored(1, "eProsima", "Fast-DDS", carryNext, []string{"a.cpp"}, "task")
	if len(*stored) != 0 {
		t.Fatal("a theory with no .lean file is stored")
	}
}
