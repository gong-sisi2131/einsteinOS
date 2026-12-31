package kernel

import (
	"encoding/json"
	"os"
	"path/filepath"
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

func TestFddsNoteScriptAnswer(t *testing.T) {
	conv := "test-live-conv-2"
	FddsLiveCommand(conv, "bash_tool", bashInput("cat > /tmp/decide.sh << 'EOF'\necho 4m\nEOF"))
	FddsLiveCommand(conv, "bash_tool", bashInput("bash /tmp/decide.sh"))
	FddsLiveToolOut(conv, `{"returncode":0,"stdout":"discard: 4m\n"}`)
	if s := fddsNoteScriptAnswer(conv, "abcdef0123", "5.27 discard", "4m"); s != "/tmp/decide.sh" {
		t.Fatalf("a script's answer not told: %q", s)
	}
	fddsScriptAnswers.mu.Lock()
	by := fddsScriptAnswers.by["5.27 discard"]
	fddsScriptAnswers.mu.Unlock()
	if by != "/tmp/decide.sh" {
		t.Fatalf("not kept by its decision: %q", by)
	}
	if s := fddsNoteScriptAnswer(conv, "abcdef0123", "5.40 discard", "3s"); s != "" {
		t.Fatalf("an answer its script did not print told a script's: %q", s)
	}
	FddsLiveCommand(conv, "bash_tool", bashInput("./fddsgame repo"))
	FddsLiveToolOut(conv, "sha=ab pending=discard hand=[4m 3s] settled=false\n")
	if s := fddsNoteScriptAnswer(conv, "abcdef0123", "5.48 discard", "4m"); s != "" {
		t.Fatalf("an answer after a read told a script's: %q", s)
	}
}

// the hand's data names the script a decision's conversation's answer came out of
func TestFddsOutcomesCarryTheScript(t *testing.T) {
	fddsScriptAnswers.mu.Lock()
	if fddsScriptAnswers.by == nil {
		fddsScriptAnswers.by = map[string]string{}
	}
	fddsScriptAnswers.by["9.31 discard"] = "/home/claude/decide.py"
	fddsScriptAnswers.mu.Unlock()
	outs := fddsWithBoth([]fddsOutcome{{Key: "9.31 discard", Answered: "9m", Played: "9m", AnswerS: 0.5, PlayedS: 7, ClosedS: -1}, {Key: "9.39 discard", Answered: "4m", Played: "4m", AnswerS: 0.3, PlayedS: 9.4, ClosedS: -1}})
	if got, want := fddsOutcomesText(outs), `[["9.31 discard","9m","9m",0.5,7.0,null,"","","/home/claude/decide.py"],["9.39 discard","4m","4m",0.3,9.4,null,"","",""]]`; got != want {
		t.Fatalf("got %s\nwant %s", got, want)
	}
}

// 12/31 03:41 66684a67's first call read the sample and it was not there: told once, counted
func TestFddsLiveSampleNotThere(t *testing.T) {
	old := FddsSazSamplePath
	FddsSazSamplePath = "/root/einsteinos-fiddler/cmd/fddsgame/testdata/1215_decisions.txt"
	defer func() { FddsSazSamplePath = old }()
	before := FddsLiveNoSample()
	conv := "test-live-conv-3"
	view, _ := json.Marshal(map[string]string{"path": "/mnt/user-data/uploads/1215_decisions.txt"})
	FddsLiveCommand(conv, "view", string(view))
	FddsLiveToolOut(conv, "Path not found: /mnt/user-data/uploads/1215_decisions.txt")
	FddsLiveCommand(conv, "bash_tool", bashInput("ls /mnt/user-data/uploads/1215_decisions.txt"))
	FddsLiveToolOut(conv, `{"returncode":2,"stderr":"ls: cannot access '/mnt/user-data/uploads/1215_decisions.txt': No such file or directory"}`)
	if got := FddsLiveNoSample() - before; got != 1 {
		t.Fatalf("told %d times, want once", got)
	}
	other := "test-live-conv-4"
	FddsLiveCommand(other, "view", string(view))
	FddsLiveToolOut(other, "sha=TESTSHA1 capture=1215_game pending=discard")
	if got := FddsLiveNoSample() - before; got != 1 {
		t.Fatalf("a sample read told missing")
	}
}

// the sample at its checkout's commit on the decoder's repository, when that commit is on a remote
// branch; "-" otherwise
func TestFddsSampleURL(t *testing.T) {
	dir := t.TempDir()
	origin := t.TempDir()
	gitT(t, origin, "init", "-q", "--bare")
	gitT(t, dir, "init", "-q")
	gitT(t, dir, "config", "user.email", "t@t")
	gitT(t, dir, "config", "user.name", "t")
	if err := os.MkdirAll(filepath.Join(dir, "cmd/fddsgame/testdata"), 0o755); err != nil {
		t.Fatal(err)
	}
	sample := filepath.Join(dir, "cmd/fddsgame/testdata/1215_decisions.txt")
	os.WriteFile(sample, []byte("x\n"), 0o644)
	gitT(t, dir, "add", ".")
	gitT(t, dir, "commit", "-qm", "s")
	dec := "https://raw.githubusercontent.com/gong-sisi2131/einsteinOS/7583f60baf80bbc19b156f0b33a909ccf385a1bc/fddsgame"
	if got := fddsSampleURL(sample, dec); got != "-" {
		t.Fatalf("a commit on no remote branch: %q", got)
	}
	gitT(t, dir, "remote", "add", "origin", origin)
	gitT(t, dir, "push", "-q", "origin", "HEAD:refs/heads/pc1-live-continue")
	gitT(t, dir, "fetch", "-q", "origin")
	head := gitT(t, dir, "rev-parse", "HEAD")
	want := "https://raw.githubusercontent.com/gong-sisi2131/einsteinOS/" + head + "/cmd/fddsgame/testdata/1215_decisions.txt"
	if got := fddsSampleURL(sample, dec); got != want {
		t.Fatalf("got %q want %q", got, want)
	}
	if got := fddsSampleURL(sample, "/root/fddsgame"); got != "-" {
		t.Fatalf("a decoder not on GitHub: %q", got)
	}
}

func TestFddsRepoName(t *testing.T) {
	for in, want := range map[string]string{
		"git@github.com:gong-sisi2131/dds_einsteinOS.git":                          "github.com/gong-sisi2131/dds_einsteinOS",
		"https://x-access-token:ghp_x@github.com/gong-sisi2131/dds_einsteinOS.git": "github.com/gong-sisi2131/dds_einsteinOS",
		"": "-",
	} {
		if got := fddsRepoName(in); got != want {
			t.Errorf("%q: %q want %q", in, got, want)
		}
	}
}
