package claudeweb

import "testing"

// 12/15 baloon: "view lean/ua96/WeightPackLoader.lean 99 102" waited here 1h42m and more
func TestATerminalEditorIsNotRunHere(t *testing.T) {
	for cmd, want := range map[string]string{
		"cd /home/claude/baloon-ua9684a588f && view lean/ua96/WeightPackLoader.lean 99 102": "view lean/ua96/WeightPackLoader.lean 99 102",
		"sudo vim /etc/hosts":            "sudo vim /etc/hosts",
		"EDITOR=x /usr/bin/vi a.cpp; ls": "EDITOR=x /usr/bin/vi a.cpp",
		"(nvim notes.md)":                "nvim notes.md",
		"git diff a b | vimdiff - x":     "vimdiff - x",
		"git log | less":                 "",
		"grep -n view src/*.cpp":         "",
		"echo vim; ls preview/":          "",
		"./preview.sh && cat view.lean":  "",
		"man ls | head":                  "",
	} {
		if got := terminalEditor(cmd); got != want {
			t.Errorf("%q: %q, want %q", cmd, got, want)
		}
	}
}
