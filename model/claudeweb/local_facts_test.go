package claudeweb

import (
	"regexp"
	"strings"
	"testing"
)

// 12/15 the line every conversation is told about the machine named "Go 1.26.6", unmeasured,
// and the only toolchain: it says what is measured — the GPU line probed at boot — and no tool's
// version
func TestTheMachineLineNamesNoToolchainItDidNotMeasure(t *testing.T) {
	if regexp.MustCompile(`\bGo \d`).MatchString(localExecFactsFmt) {
		t.Errorf("the machine line names a Go version no one measured: %q", localExecFactsFmt[:140])
	}
	if !strings.Contains(localExecFactsFmt, "%[1]s") {
		t.Error("the GPU line probed at boot is gone from the machine line")
	}
	for _, kept := range []string{"network access", "root.", "the kernel holds that machine's credentials"} {
		if !strings.Contains(localExecFactsFmt, kept) {
			t.Errorf("%q is gone from the machine line", kept)
		}
	}
}
