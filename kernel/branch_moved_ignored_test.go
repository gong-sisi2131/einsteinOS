package kernel

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// 12/16 14:11-14:49 moonds' uf2f42f4db3: build/uf2f42f4db3/CMakeFiles/CMakeOutput.log, under
// moonds' ignored build/, changed in the kernel's clone by the attempt's own park, was taken six
// times for another unit's commit
func TestAnIgnoredFileTheCloneChangedIsNotTheBranchMoving(t *testing.T) {
	tip, mirror := t.TempDir(), t.TempDir()
	git := func(args ...string) {
		c := exec.Command("git", append([]string{"-c", "user.name=k", "-c", "user.email=k@k"}, args...)...)
		c.Dir = tip
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	put := func(dir, p, s string) {
		os.MkdirAll(filepath.Dir(filepath.Join(dir, p)), 0o755)
		os.WriteFile(filepath.Join(dir, p), []byte(s), 0o644)
	}
	log := "build/uf2f42f4db3/CMakeFiles/CMakeOutput.log"
	git("init", "-q")
	put(tip, ".gitignore", "build/\nCMakeFiles/\n")
	put(tip, "include/eprosimartps/rtps_messages.h", "v1")
	git("add", ".")
	git("commit", "-q", "-m", "base")
	put(tip, log, "the clone's build, when the mirror was primed")
	base := fileDigest{}
	for _, p := range []string{"include/eprosimartps/rtps_messages.h", log} {
		d, _ := digestFile(filepath.Join(tip, p))
		base[p] = d
	}
	// the attempt's own park lays the delta over the clone; the build log is left changed there
	put(tip, log, "laid over the clone by the park at 14:10:37")
	// and another unit's commit changes a tracked file of the delta
	put(tip, "include/eprosimartps/rtps_messages.h", "v2 by another unit")
	git("commit", "-q", "-am", "another unit")

	put(mirror, log, "the conversation's build at 14:11:21")
	put(mirror, "include/eprosimartps/rtps_messages.h", "v1 edited here")
	delta := []string{log, "include/eprosimartps/rtps_messages.h"}

	if got := branchMovedUnder(tip, mirror, base, delta, nil); len(got) != 2 {
		t.Fatalf("on disk both differ: %v", got)
	}
	if got := strings.Join(withoutIgnored(tip, branchMovedUnder(tip, mirror, base, delta, nil)), ","); got != "include/eprosimartps/rtps_messages.h" {
		t.Errorf("only the tracked file another unit changed moved; got %q", got)
	}
	// a tracked file under an ignored pattern is the branch's
	put(tip, "CMakeFiles/kept.txt", "x")
	git("add", "-f", "CMakeFiles/kept.txt")
	git("commit", "-q", "-m", "tracked though ignored")
	if got := withoutIgnored(tip, []string{"CMakeFiles/kept.txt"}); len(got) != 1 {
		t.Errorf("a tracked file is not dropped: %v", got)
	}
	// where git cannot say, nothing is dropped
	if got := withoutIgnored(t.TempDir(), []string{log}); len(got) != 1 {
		t.Errorf("outside a clone nothing is dropped: %v", got)
	}
}
