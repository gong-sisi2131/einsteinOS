package kernel

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// 12/15 moonds is unfolded from Fast-DDS's first commit, whose API is not Cyber's: Cyber's acceptance
// holds at the reference's last commit only
func TestAnAcceptanceHoldsAtTheReferencesLastCommitOnly(t *testing.T) {
	refBoundMu.Lock()
	saved := refBound
	refBound = map[int64]map[string]boundRef{7: {"eProsima/Fast-DDS": {Idx: 41, SHA: "aaaa1111", Total: 4200}}}
	refBoundMu.Unlock()
	defer func() { refBoundMu.Lock(); refBound = saved; refBoundMu.Unlock() }()
	if refAtLastCommit("eProsima/Fast-DDS", "aaaa1111") {
		t.Error("commit 41 of 4200 is not the last")
	}
	refBoundMu.Lock()
	refBound[7]["eProsima/Fast-DDS"] = boundRef{Idx: 4199, SHA: "ebca8835", Total: 4200}
	refBoundMu.Unlock()
	if !refAtLastCommit("eProsima/Fast-DDS", "ebca88350000") {
		t.Error("commit 4199 of 4200 is the last")
	}
	if refAtLastCommit("eProsima/Fast-DDS", "bbbb2222") {
		t.Error("a commit of no binding is not the bound unfolding's last")
	}
	if !refAtLastCommit("gong-sisi2131/einsteinOS", "ad5cf5ab") {
		t.Error("a reference with no unfolding bound has one commit, the one given")
	}
}

func accGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	c := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@t"}, args...)...)
	if out, err := c.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

// the dev repo's base branch says what a unit is held to; the unit's workspace does not
func TestTheAcceptanceIsTakenFromTheBaseBranchNotTheWorkspace(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	ws := t.TempDir()
	accGit(t, ws, "init", "-q", "-b", devDefaultBase)
	p := filepath.Join(ws, acceptancePath("eProsima/Fast-DDS"))
	os.MkdirAll(filepath.Dir(p), 0o755)
	os.WriteFile(p, []byte("#!/bin/bash\necho held to the base\nexit 3\n"), 0o755)
	accGit(t, ws, "add", "-A")
	accGit(t, ws, "commit", "-q", "-m", "acceptance")
	accGit(t, ws, "checkout", "-q", "-b", "einsteinOS/dev-x")
	os.WriteFile(p, []byte("#!/bin/bash\nexit 0\n"), 0o755) // a unit's workspace softens it
	accGit(t, ws, "commit", "-q", "-am", "softened")
	if got := acceptanceText(ws, "eProsima/Fast-DDS"); !strings.Contains(got, "exit 3") {
		t.Errorf("the acceptance read is the workspace's, not the base branch's: %q", got)
	}
	if acceptanceText(ws, "gong-sisi2131/einsteinOS") != "" {
		t.Error("a reference with no acceptance in the dev repo has none")
	}
}

// run for real: the integration unit's test.sh runs the acceptance last, with the build directory,
// and fails when it fails
func TestTheIntegrationScriptRunsTheAcceptanceLastAndFailsWithIt(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("no bash")
	}
	bin := t.TempDir() // ctest that registers and passes every test asked for
	os.WriteFile(filepath.Join(bin, "ctest"), []byte("#!/bin/bash\nfor a; do [ \"$a\" = -N ] && { echo 'Total Tests: 1'; exit 0; }; done\nexit 0\n"), 0o755)
	tests := []RefTest{{Name: "BlackboxTests_DDS_PIM.Discovery.x"}}
	for _, c := range []struct {
		acceptance string
		wantExit   int
		wantOut    string
	}{
		{"[ -d \"$1\" ] || { echo no build dir; exit 2; }\necho held; exit 0\n", 0, "held"},
		{"echo two of 81 regress; exit 1\n", 1, "NOT ACCEPTED: env/acceptance/eProsima__Fast-DDS.sh"},
	} {
		acceptanceGitFn = func(ws, ref, path string) ([]byte, error) { return []byte(c.acceptance), nil }
		script := withAcceptance(integrationScript("eProsima/Fast-DDS", "ebca8835", tests), acceptanceChunk(t.TempDir(), "eProsima/Fast-DDS", "ebca8835"))
		if i, j := strings.Index(script, "== acceptance"), strings.LastIndex(script, "ctest --test-dir"); i < j {
			t.Fatalf("the acceptance runs before the reference's tests:\n%s", script)
		}
		dir := t.TempDir()
		os.WriteFile(filepath.Join(dir, "test.sh"), []byte(script), 0o755)
		cmd := exec.Command("bash", "test.sh")
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"), "EINSTEINOS_BUILD_DIR="+dir)
		out, _ := cmd.CombinedOutput()
		if cmd.ProcessState.ExitCode() != c.wantExit || !strings.Contains(string(out), c.wantOut) {
			t.Errorf("acceptance %q: exit %d, want %d; output:\n%s", c.acceptance, cmd.ProcessState.ExitCode(), c.wantExit, out)
		}
	}
	acceptanceGitFn = func(ws, ref, path string) ([]byte, error) {
		return exec.Command("git", "-C", ws, "show", ref+":"+path).Output()
	}
}
