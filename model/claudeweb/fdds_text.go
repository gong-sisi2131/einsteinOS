package claudeweb

import (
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
func fddsAnswersIn(convID, role, s string) int {
	if role != kernel.RoleFddsLive {
		return 0
	}
	n := 0
	for _, cmd := range fddsAnswerRe.FindAllString(s, -1) {
		out := kernel.HandleEinsteinCommand(convID, cmd)
		log.Printf("[kernel-cmd] %s (written): %s → %s", truncate(convID, 8), cmd, truncate(out, 160))
		n++
	}
	return n
}
