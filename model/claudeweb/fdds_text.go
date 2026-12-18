package claudeweb

import (
	"encoding/json"
	"log"
	"regexp"

	"google.golang.org/adk/v2/kernel"
)

// fddsAnswerRe: an answer for a commit of the capture's repository, wherever it is written — a
// line of the conversation's text ("**answer:** einsteinos fdds answer 07abd6d… pass"), or a
// command after `cd … &&` or inside a loop
var fddsAnswerRe = regexp.MustCompile("einsteinos fdds answer [0-9a-f]{7,40} [^\\s`'\"*;&|)]+")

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
