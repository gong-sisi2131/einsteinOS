package claudeweb

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"google.golang.org/adk/v2/kernel"
)

// An fdds conversation (spawn_judge_fdds) fetches the capture PC1 pushed and reads it in its
// sandbox: nothing of it runs on this machine but `einsteinos …`, which is its answer to the kernel.
func TestAnFddsConversationRunsNothingHereButItsAnswer(t *testing.T) {
	kernelInitOnce.Do(kernel.Init)
	m := &Model{Shadow: &ShadowExecutor{WorkDir: t.TempDir(), Enabled: true}}
	conv := "c-fdds"
	convRoles.Store(conv, "spawn_judge_fdds")
	defer convRoles.Delete(conv)
	mark := filepath.Join(t.TempDir(), "cloned")
	m.shadowExecute(conv, "bash_tool", jsonCommand("touch "+mark))
	if _, err := os.Stat(mark); err == nil {
		t.Fatalf("an fdds conversation's command ran here")
	}
	if out := m.shadowExecute(conv, "bash_tool", jsonCommand("einsteinos fdds state")); !strings.Contains(out, "state") {
		t.Fatalf("einsteinos fdds state did not reach the kernel: %q", out)
	}
	if localFactsFor("spawn_judge_fdds") != "" {
		t.Fatalf("an fdds conversation is told of this machine")
	}
}
