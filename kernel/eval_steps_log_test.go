package kernel

import (
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Each step of the evaluation is logged: the reference's build and run, a reference with no
// number to compare with, the verdict, and the reuse of a reference measured before.
func TestEachStepOfTheEvaluationIsLogged(t *testing.T) {
	bootKernel()
	work := t.TempDir()
	ref := filepath.Join(work, "ref")
	os.MkdirAll(ref, 0o755)
	os.WriteFile(filepath.Join(ref, "README.md"), []byte("ref\n"), 0o644)
	git := func(dir string, args ...string) string {
		c := exec.Command("git", args...)
		c.Dir = dir
		c.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		out, err := c.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git(ref, "init", "-q")
	git(ref, "add", "-A")
	git(ref, "commit", "-qm", "c0")
	sha := git(ref, "rev-parse", "HEAD")
	oldFmt := refBareDirFmt
	defer func() { refBareDirFmt = oldFmt }()
	refBareDirFmt = filepath.Join(work, "ref_%[1]s_%[2]s.git")
	git(work, "clone", "-q", "--bare", ref, refBareDir("o/ref"))

	var buf syncBuf
	log.SetOutput(&buf)
	defer log.SetOutput(os.Stderr)
	short := shortSHA(sha)
	fn := evalIntegration(0, "o/ref", sha, "o/nodev", "uint2", nil, func(s string) string { return s })
	if k, _ := fn(t.TempDir(), nil); k != "" {
		t.Fatalf("a reference with no benchmark: gate %q", k)
	}
	for _, want := range []string{
		"eval: o/ref " + short + ": building the reference and running its 0 benchmark(s) here",
		"eval: o/ref " + short + ": the reference built and run in ",
		// 12/08 Fast-DDS: no benchmark the kernel can run — the unit is judged by its tests
		"eval: o/ref " + short + ": the reference has no number to compare with here",
		"the unit is judged by its tests alone",
		"eval: o/ref " + short + ": reference build=0 0 metric(s); port 0 metric(s); 0 compared",
	} {
		if !strings.Contains(buf.String(), want) {
			t.Fatalf("no %q in\n%s", want, buf.String())
		}
	}
	buf = syncBuf{}
	log.SetOutput(&buf)
	evalBaseFor("o/ref", sha, nil, nil)
	if !strings.Contains(buf.String(), "eval: o/ref "+short+": the reference was measured before — reused") {
		t.Fatalf("second verification:\n%s", buf.String())
	}
}
