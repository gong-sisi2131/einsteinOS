package kernel

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// 12/19 03:20:53 unit uea98d2ee32's review (baf5ce62) cloned into the unit's mirror, which the
// attempt had registered at its start with the base before the unit's work; the mirror was
// primed again from that base, and at 03:24:03 the review — three reads, sed, ls and grep — was
// a FAIL for changing the unit's files: the seven its pushed tree held, its port map, build.sh
// and test.sh "removed". A clone the review makes gives it the tree it reviews.
func TestAReviewsCloneIntoItsMirrorGivesItTheTreeItReviews(t *testing.T) {
	clone, mirror := t.TempDir(), filepath.Join(t.TempDir(), "moonds-uea98d2ee32")
	git := func(args ...string) string {
		c := exec.Command("git", append([]string{"-c", "user.name=k", "-c", "user.email=k@k"}, args...)...)
		c.Dir = clone
		out, err := c.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	put := func(dir, p, s string) {
		os.MkdirAll(filepath.Dir(filepath.Join(dir, p)), 0o755)
		os.WriteFile(filepath.Join(dir, p), []byte(s), 0o644)
	}
	git("init", "-q")
	put(clone, "CMakeLists.txt", "project(moonds)\n")
	git("add", "-A")
	git("commit", "-q", "-m", "base")
	base := git("rev-parse", "HEAD")
	RegisterMirrorTip(mirror, clone, base) // the attempt, at its start
	defer UnregisterMirrorTip(mirror)
	put(clone, "src/jsonschema/json_pointer.cc", "// the unit's\n") // its tree, pushed
	git("add", "-A")
	git("commit", "-q", "-m", "unit uea98d2ee32")
	reclone := "rm -rf " + mirror + " && git clone https://github.com/chen-daqi312/moonds.git " + mirror
	os.RemoveAll(mirror)
	ReprimeClonedMirror(reclone, "/")
	if _, err := os.Stat(filepath.Join(mirror, "src/jsonschema/json_pointer.cc")); err == nil {
		t.Fatal("primed from the base: the unit's file should be missing here, as on the pod")
	}
	if _, ok := reviewMirrorTip(mirror, clone); !ok {
		t.Fatal("no tip for the review's mirror")
	}
	os.RemoveAll(mirror)
	ReprimeClonedMirror(reclone, "/")
	if b, err := os.ReadFile(filepath.Join(mirror, "src/jsonschema/json_pointer.cc")); err != nil || string(b) != "// the unit's\n" {
		t.Fatalf("the review's clone did not give it the tree it reviews: %q %v", b, err)
	}
}
