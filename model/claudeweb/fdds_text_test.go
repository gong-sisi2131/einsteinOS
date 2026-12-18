package claudeweb

import (
	"encoding/json"
	"strings"
	"testing"

	"google.golang.org/adk/v2/kernel"
)

// The live conversation's answer written as text (12/18 01:11 a55753b4, round 1) reaches the kernel;
// another role's text runs nothing.
func TestTheLiveConversationsWrittenAnswerReachesTheKernel(t *testing.T) {
	kernelInitOnce.Do(kernel.Init)
	text := "**state:** einsteinos fdds state\n\n**answer:** einsteinos fdds answer 07abd6d96ce8ae19ec993e81dca09750e6ebe46c pass\n"
	if n := fddsAnswersIn("c-live", kernel.RoleFddsLive, text); n != 1 {
		t.Fatalf("answers taken from the text: %d", n)
	}
	if n := fddsAnswersIn("c-judge", "spawn_judge_fdds", text); n != 0 {
		t.Fatalf("a judge's text ran %d commands", n)
	}
	m := fddsAnswerRe.FindAllString("cd /tmp/r && for s in a; do einsteinos fdds answer 1234567abc 5m; done", -1)
	if len(m) != 1 || !strings.HasSuffix(m[0], " 5m") {
		t.Fatalf("in a loop: %q", m)
	}
}

// An answer the live conversation runs inside a longer command (after `cd … &&`, in a loop) reaches
// the kernel; the command itself is still not run here.
func TestTheLiveConversationsChainedAnswerReachesTheKernel(t *testing.T) {
	kernelInitOnce.Do(kernel.Init)
	m := &Model{Shadow: &ShadowExecutor{WorkDir: t.TempDir(), Enabled: true}}
	conv := "c-live-chain"
	convRoles.Store(conv, kernel.RoleFddsLive)
	defer convRoles.Delete(conv)
	before := kernel.FddsSazStatForTest()
	m.shadowExecute(conv, "bash_tool", jsonCommand("cd /tmp/r && git pull -q && einsteinos fdds answer abcdef1234 pass"))
	if kernel.FddsSazStatForTest() == before {
		t.Fatalf("the chained answer did not reach the kernel")
	}
}

// An answer in a command is read from the command, not its JSON: a line break after it is not part
// of the answer (12/18 03:33:19 "F\\" for F).
func TestAnAnswerInACommandIsReadFromTheCommand(t *testing.T) {
	kernelInitOnce.Do(kernel.Init)
	var got []string
	in := `{"command":"cd /tmp/r && einsteinos fdds answer d991f8164949074f6061bbb966115a2713804ea5 F\necho done"}`
	var cmd struct{ Command string }
	json.Unmarshal([]byte(in), &cmd)
	got = fddsAnswerRe.FindAllString(cmd.Command, -1)
	if len(got) != 1 || !strings.HasSuffix(got[0], " F") {
		t.Fatalf("from the command: %q", got)
	}
	if n := fddsAnswersInCommand("c-live", kernel.RoleFddsLive, in); n != 1 {
		t.Fatalf("answers taken: %d", n)
	}
	if raw := fddsAnswerRe.FindAllString(in, -1); len(raw) == 1 && strings.HasSuffix(raw[0], " F") {
		t.Fatalf("the JSON reads the same, the test shows nothing")
	}
}
