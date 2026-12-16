package claudeweb

// shadow_editor.go — a terminal editor is not run here.
//
// 12/15 23:05:27 baloon's unit ua9684a588f ran "cd /home/claude/baloon-ua9684a588f && view
// lean/ua96/WeightPackLoader.lean 99 102" (a file read as a command): in the sandbox view does not
// exist; here it is vim's, which, its stdin not a terminal (/dev/null), reads its keys from stderr
// — the kernel's pipe — and waits on it for ever. "still running after 1h42m0s" at 00:47: the
// conversation's round, and the run, waited with it. kernel.Wait kills nothing (a build may run
// long), so the editor is not started: the sandbox's result stands, as for a package install.
// less, more and man print what they show when their output is not a terminal, and top or nano
// say they have none and exit: only vim's family waits.

import (
	"path/filepath"
	"strings"
)

// terminalEditorNotRunFmt: %[1]s the command.
const terminalEditorNotRunFmt = "[shadow] not run here: it starts a terminal editor, which here waits for keys no one types (%[1]s) (the sandbox's result stands)"

var terminalEditors = map[string]bool{"vi": true, "vim": true, "view": true, "vimdiff": true, "rvim": true, "rview": true, "nvim": true, "vim.tiny": true, "vim.basic": true}

// terminalEditor: the first command of a shell line that starts vim or one of its family — after
// VAR=… assignments, env, command, sudo, exec and an opening parenthesis, as packageInstall reads
// them; "" when none does.
func terminalEditor(command string) string {
	for _, seg := range shellCommands(command) {
		for _, piece := range strings.Split(seg, "|") {
			w := strings.Fields(strings.TrimLeft(strings.TrimSpace(piece), "({ "))
			for len(w) > 0 && (envAssignRe.MatchString(w[0]+" ") || w[0] == "env" || w[0] == "command" || w[0] == "sudo" || w[0] == "exec") {
				w = w[1:]
			}
			if len(w) > 0 && terminalEditors[filepath.Base(w[0])] {
				return strings.TrimRight(strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(piece), "({ ")), ")} ")
			}
		}
	}
	return ""
}
