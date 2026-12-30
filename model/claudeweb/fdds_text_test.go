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

// The live conversation's answer is taken as soon as its line is whole, while the round goes on — not
// at its end — and once: the text that streams on after it, and the round's end, take it no second
// time; an answer on the last line, with no line break after it, is taken at the end.
func TestTheLiveConversationsAnswerIsTakenAsItStreams(t *testing.T) {
	kernelInitOnce.Do(kernel.Init)
	var sc fddsTextScan
	text := "read the state line\neinsteinos fdds answer 1234567abcdef 7m"
	if n := sc.feed("c-live-s", kernel.RoleFddsLive, text, false); n != 0 {
		t.Fatalf("taken before its line was whole: %d", n)
	}
	text += "\nreading on"
	if n := sc.feed("c-live-s", kernel.RoleFddsLive, text, false); n != 1 {
		t.Fatalf("taken when its line was whole: %d", n)
	}
	text += " ...\neinsteinos fdds answer 1234567abcdef 7m\nand einsteinos fdds answer 89abcde0123 pong"
	if n := sc.feed("c-live-s", kernel.RoleFddsLive, text, false); n != 0 {
		t.Fatalf("the same answer again, or an unfinished line: %d", n)
	}
	if n := sc.feed("c-live-s", kernel.RoleFddsLive, text, true); n != 1 || len(sc.taken) != 2 {
		t.Fatalf("at the end: %d, %d taken in all", n, len(sc.taken))
	}
	var judge fddsTextScan
	if n := judge.feed("c-judge", "spawn_judge_fdds", text, true); n != 0 {
		t.Fatalf("another role's text ran %d", n)
	}
}

// A text block's end is its last line's end: the answer on it is taken when the block ends, and the
// next block's first line does not run into it (12/29 09:46:37 "… W" and "einsteinos fdds answer …"
// met as "Weinsteinos").
func TestATextBlocksEndEndsItsAnswerLine(t *testing.T) {
	kernelInitOnce.Do(kernel.Init)
	var sc fddsTextScan
	var b strings.Builder
	b.WriteString("read it\neinsteinos fdds answer 4a601a0bf17b5fe66f4ed37100ef71f450f05fe9 W")
	if n := sc.feed("c-live-b", kernel.RoleFddsLive, b.String(), false); n != 0 {
		t.Fatalf("taken before the block ended: %d", n)
	}
	if n := sc.blockEnd("c-live-b", kernel.RoleFddsLive, &b); n != 1 {
		t.Fatalf("taken at the block's end: %d", n)
	}
	b.WriteString("einsteinos fdds answer b71761b32913d4683134969f4f91f20f494cd291 7m") // the next block, after a tool call
	sc.blockEnd("c-live-b", kernel.RoleFddsLive, &b)
	var got []string
	for k := range sc.taken {
		got = append(got, k)
	}
	for _, k := range got {
		if strings.Contains(k, "Weinsteinos") {
			t.Fatalf("two blocks met: %q", got)
		}
	}
	if len(got) != 2 {
		t.Fatalf("taken: %q", got)
	}
	if n := sc.blockEnd("c-live-b", kernel.RoleFddsLive, &b); n != 0 {
		t.Fatalf("a block's end with nothing new took %d", n)
	}
}

// The live conversation's requests go with no thinking — each of its steps is due within a commit's
// deadline (12/29 3e989014: 22 s a step with thinking); another role's as they came.
func TestTheLiveConversationsRequestsGoWithNoThinking(t *testing.T) {
	convRoles.Store("c-live-t", kernel.RoleFddsLive)
	convRoles.Store("c-layer-t", "fdds_layer")
	defer convRoles.Delete("c-live-t")
	defer convRoles.Delete("c-layer-t")
	live := &CompletionRequest{ThinkingMode: webThinkingMode}
	thinkingFor("c-live-t", live)
	other := &CompletionRequest{ThinkingMode: webThinkingMode}
	thinkingFor("c-layer-t", other)
	if live.ThinkingMode != "off" || other.ThinkingMode != webThinkingMode {
		t.Fatalf("live %q, layer %q", live.ThinkingMode, other.ThinkingMode)
	}
}

// The live conversation's plan written in its text is taken as it streams, as an answer is: its sha,
// its discards and its pong: (kernel/fdds_plan.go).
func TestTheLiveConversationsPlanIsTakenAsItStreams(t *testing.T) {
	kernelInitOnce.Do(kernel.Init)
	m := fddsAnswerRe.FindAllString("next: einsteinos fdds plan 7db589f F,9m,4m pong:W,E\nand einsteinos fdds plan 7db589f 9m\n", -1)
	if len(m) != 2 || m[0] != "einsteinos fdds plan 7db589f F,9m,4m pong:W,E" || m[1] != "einsteinos fdds plan 7db589f 9m" {
		t.Fatalf("plans: %q", m)
	}
	if m := fddsAnswerRe.FindString("einsteinos fdds answer 7db589f 9m"); m != "einsteinos fdds answer 7db589f 9m" {
		t.Fatalf("an answer: %q", m)
	}
}

// An answer's line with its next choices is taken whole as it streams: next: and pong: with it.
func TestAnAnswersNextChoicesAreTakenWithIt(t *testing.T) {
	m := fddsAnswerRe.FindAllString("einsteinos fdds answer fad86dd 1m next:5p,9s pong:W\neinsteinos fdds answer fad86dd 1m next:5p\neinsteinos fdds answer fad86dd 1m\n", -1)
	if len(m) != 3 || m[0] != "einsteinos fdds answer fad86dd 1m next:5p,9s pong:W" || m[1] != "einsteinos fdds answer fad86dd 1m next:5p" || m[2] != "einsteinos fdds answer fad86dd 1m" {
		t.Fatalf("answers: %q", m)
	}
}

// An answer's line with if: is taken whole: next:, if: and pong: with it.
func TestAnAnswersIfIsTakenWithIt(t *testing.T) {
	m := fddsAnswerRe.FindString("einsteinos fdds answer 9ef2456 1p next:4m,W if:1p=1p,5s=9s pong:8m\n")
	if m != "einsteinos fdds answer 9ef2456 1p next:4m,W if:1p=1p,5s=9s pong:8m" {
		t.Fatalf("%q", m)
	}
}
