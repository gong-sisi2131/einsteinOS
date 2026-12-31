package kernel

import (
	"encoding/json"
	"reflect"
	"testing"
)

func bashInput(cmd string) string {
	b, _ := json.Marshal(map[string]string{"command": cmd})
	return string(b)
}

// 12/31 03:41-03:44: the two conversations' own scripts, as their calls wrote and ran them.
func TestFddsScriptsWrittenAndRan(t *testing.T) {
	w1 := bashInput("cat > /tmp/decide.sh << 'EOF'\n#!/bin/bash\n# Read current state\nEOF\nchmod +x /tmp/decide.sh")
	if got := fddsScriptsWritten("bash_tool", w1); !reflect.DeepEqual(got, []string{"/tmp/decide.sh"}) {
		t.Fatalf("written %v", got)
	}
	w2 := bashInput("cat > /home/claude/decide.py << 'PYEOF'\n#!/usr/bin/env python3\n\"\"\"Mahjong decision engine.\"\"\"\nPYEOF")
	if got := fddsScriptsWritten("bash_tool", w2); !reflect.DeepEqual(got, []string{"/home/claude/decide.py"}) {
		t.Fatalf("written %v", got)
	}
	cf, _ := json.Marshal(map[string]string{"path": "/home/claude/x.py", "file_text": "print(1)"})
	if got := fddsScriptsWritten("create_file", string(cf)); !reflect.DeepEqual(got, []string{"/home/claude/x.py"}) {
		t.Fatalf("create_file %v", got)
	}
	scripts := []string{"/tmp/decide.sh", "/home/claude/decide.py"}
	for cmd, want := range map[string]string{
		"cd /home/claude && echo \"$STATE\" | python3 decide.py":     "/home/claude/decide.py",
		"/tmp/decide.sh $(./fddsgame repo)":                          "/tmp/decide.sh",
		"cd /tmp && ./decide.sh":                                     "/tmp/decide.sh",
		"cd /home/claude && ./fddsgame -deadline 10s repo 2>&1":      "",
		"cat > /tmp/decide.sh << 'EOF'\npython3 decide.py\nEOF":      "",               // written, not run
		"cat > /tmp/decide.sh << 'EOF'\nx\nEOF\nbash /tmp/decide.sh": "/tmp/decide.sh", // written, then run
		"git -C /tmp/repo log --oneline -5":                          "",
	} {
		if got := fddsScriptRan(bashInput(cmd), scripts); got != want {
			t.Errorf("%q ran %q, want %q", cmd, got, want)
		}
	}
}

func TestFddsOutputChose(t *testing.T) {
	if !fddsOutputChose("best discard: 4m\n", "4m") {
		t.Fatal("a script's printed choice not seen")
	}
	if fddsOutputChose("sha=ab12 pending=discard hand=[1m 4m 5p P W] settled=false\n", "4m") {
		t.Fatal("a state line's tile taken for a choice")
	}
	if !fddsOutputChose(`{"returncode":0,"stdout":"sha=ab hand=[4m P]\nchoice=P\n"}`, "P") {
		t.Fatal("the sandbox's JSON, its \\n, not read by line")
	}
	if fddsOutputChose("14m 4mm", "4m") {
		t.Fatal("a part of a word taken for the choice")
	}
}

func TestFddsLiveCommandKeepsScriptsAndLastRun(t *testing.T) {
	conv := "test-live-conv-1"
	FddsLiveCommand(conv, "bash_tool", bashInput("cat > /home/claude/decide.py << 'PYEOF'\nprint('4m')\nPYEOF"))
	FddsLiveCommand(conv, "bash_tool", bashInput("cd /home/claude && echo \"$S\" | python3 decide.py"))
	FddsLiveToolOut(conv, "best: 4m\n")
	fddsLiveTools.mu.Lock()
	c := fddsLiveTools.conv[conv]
	got := []string{c.lastRan, c.lastOut}
	fddsLiveTools.mu.Unlock()
	if !reflect.DeepEqual(got, []string{"/home/claude/decide.py", "best: 4m\n"}) {
		t.Fatalf("kept %v", got)
	}
	FddsLiveCommand(conv, "bash_tool", bashInput("./fddsgame repo"))
	fddsLiveTools.mu.Lock()
	ran := fddsLiveTools.conv[conv].lastRan
	fddsLiveTools.mu.Unlock()
	if ran != "" {
		t.Fatalf("a read taken for its script: %q", ran)
	}
}
