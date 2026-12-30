package claudeweb

import (
	"encoding/json"
	"log"
	"regexp"
	"strings"

	"google.golang.org/adk/v2/kernel"
)

// fddsAnswerRe: an answer for a commit of the capture's repository, wherever it is written — a
// line of the conversation's text ("**answer:** einsteinos fdds answer 07abd6d… pass"), or a
// command after `cd … &&` or inside a loop
// … and its plans, its next choices written ahead of its turn (kernel/fdds_plan.go): einsteinos fdds
// plan <sha> <discard>,<discard>,… [pong:<tile>,…]
// An answer's line may carry its next choices, next:<discard>,… if:<drawn>=<discard>,… pong:<tile>,…
// (kernel/fdds_plan.go).
var fddsAnswerRe = regexp.MustCompile("einsteinos fdds (?:answer [0-9a-f]{7,40} [^\\s`'\"*;&|)]+(?: next:[^\\s`'\"*;&|)]+)?(?: if:[^\\s`'\"*;&|)]+)?(?: pong:[^\\s`'\"*;&|)]*)?|plan [0-9a-f]{7,40} [^\\s`'\"*;&|)]+(?: pong:[^\\s`'\"*;&|)]*)?)")

// fddsAnswersIn runs, as the kernel's commands, the answers written in s by the live conversation
// (kernel.RoleFddsLive) and says how many it took: 12/18 01:11 a55753b4 wrote
// `einsteinos fdds answer 07abd6d… pass` as text, ended its round, and the kernel took none
func fddsAnswersIn(convID, role, s string) int { return fddsAnswersFrom(convID, role, s, "written") }

// fddsAnswersInCommand: the answers in a tool call's command, read from the command itself — not
// from its JSON, where a line break is "\n": 12/18 03:33:19 3c2437e0's `… answer d991f81… F` came
// to the kernel as "F\"
func fddsAnswersInCommand(convID, role, inputJSON string) int {
	var in struct {
		Command string `json:"command"`
		Code    string `json:"code"`
	}
	if json.Unmarshal([]byte(inputJSON), &in) != nil {
		return 0
	}
	return fddsAnswersFrom(convID, role, in.Command+"\n"+in.Code, "in a command")
}

// fddsTextScan takes the live conversation's written answers while its text streams in: each line as
// soon as it is whole, each answer once — not when the round is over, which for the round that reads
// the whole hand (kernel.LiveStream.Stream) is the hand's end.  12/29 the person: 每个决策可以不是一条
// 消息，远程能一直拉取新的情况.
type fddsTextScan struct {
	off   int             // the text read up to: lines before it were looked at
	taken map[string]bool // the answers taken in this round
}

// feed looks at the lines of text completed since the last call — all of it when final — and takes
// each answer in them not taken before; it says how many it took.  A text shorter than what was read
// (the round's text started again) is read from its start; an answer already taken is not run twice.
func (sc *fddsTextScan) feed(convID, role, text string, final bool) int {
	if role != kernel.RoleFddsLive {
		return 0
	}
	if len(text) < sc.off {
		sc.off = 0
	}
	end := len(text)
	if !final {
		i := strings.LastIndex(text[sc.off:], "\n")
		if i < 0 {
			return 0
		}
		end = sc.off + i + 1
	}
	part := text[sc.off:end]
	sc.off = end
	if sc.taken == nil {
		sc.taken = map[string]bool{}
	}
	n := 0
	for _, cmd := range fddsAnswerRe.FindAllString(part, -1) {
		if sc.taken[cmd] {
			continue
		}
		sc.taken[cmd] = true
		out := kernel.HandleEinsteinCommand(convID, cmd)
		log.Printf("[kernel-cmd] %s (written): %s → %s", truncate(convID, 8), cmd, truncate(out, 160))
		n++
	}
	return n
}

// blockEnd: a text block of the round ended — its last line ends with it, a line break put after it in
// the round's text b, and that line looked at now: 12/29 09:46:37 5d679c17 ended a block with "… 4a601a0…
// W", a tool call, and began the next with "einsteinos fdds answer b71761b…"; the two blocks met as
// "Weinsteinos", and the first answer waited for the next block's text, 20.4 s from its commit.
func (sc *fddsTextScan) blockEnd(convID, role string, b *strings.Builder) int {
	if b.Len() == 0 || strings.HasSuffix(b.String(), "\n") {
		return 0
	}
	b.WriteString("\n")
	return sc.feed(convID, role, b.String(), false)
}

func fddsAnswersFrom(convID, role, s, where string) int {
	if role != kernel.RoleFddsLive {
		return 0
	}
	n := 0
	for _, cmd := range fddsAnswerRe.FindAllString(s, -1) {
		out := kernel.HandleEinsteinCommand(convID, cmd)
		log.Printf("[kernel-cmd] %s (%s): %s → %s", truncate(convID, 8), where, cmd, truncate(out, 160))
		n++
	}
	return n
}
