package claudeweb

import (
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
