package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Answers pushed after the watcher starts are mailed, one mail a step, each line the advice and the
// answer's time against its segment commit's; what was there at its start, and commits that are not
// answers, are not.
func TestAnswersPushedAreMailedWithTheirAdviceAndTime(t *testing.T) {
	tmp := t.TempDir()
	origin, pc1 := filepath.Join(tmp, "o.git"), filepath.Join(tmp, "pc1")
	run := func(env []string, dir string, a ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@t"}, a...)...)
		cmd.Env = append(os.Environ(), env...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", a, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	exec.Command("git", "init", "-q", "--bare", origin).Run()
	run(nil, origin, "config", "uploadpack.allowFilter", "true")
	run(nil, origin, "config", "uploadpack.allowAnySHA1InWant", "true")
	exec.Command("git", "clone", "-q", origin, pc1).Run()
	at := func(s string) []string { return []string{"GIT_COMMITTER_DATE=" + s, "GIT_AUTHOR_DATE=" + s} }
	run(at("2026-12-18T08:48:57Z"), pc1, "commit", "-q", "--allow-empty", "-m", "fiddler-x s0000/seg000017.saz canvas=1920x1000+80")
	seg := run(nil, pc1, "rev-parse", "HEAD")
	run(nil, pc1, "push", "-q", "origin", "HEAD:refs/heads/main")
	run(nil, pc1, "checkout", "-q", "--orphan", "answers")
	run(at("2026-12-18T08:40:00Z"), pc1, "commit", "-q", "--allow-empty", "-m", "answers: the workflow")
	run(nil, pc1, "push", "-q", "origin", "answers")

	var mails []string
	w := &Watcher{Repo: "file://" + origin, Cache: filepath.Join(tmp, "cache.git"), Deadline: 10 * time.Second,
		Send: func(s, b string) error { mails = append(mails, s+"\n"+b); return nil }}
	if err := w.Step(); err != nil || len(mails) != 0 {
		t.Fatalf("start: %v %q", err, mails)
	}
	run(at("2026-12-18T08:49:03Z"), pc1, "commit", "-q", "--allow-empty", "-m", seg+" N",
		"-m", "decision c 17 discard\n建议 打 北风；摸到 四条；手牌 字 北风")
	run(at("2026-12-18T08:49:30Z"), pc1, "commit", "-q", "--allow-empty", "-m", "not an answer")
	run(at("2026-12-18T08:49:40Z"), pc1, "commit", "-q", "--allow-empty", "-m", seg+" pong")
	run(nil, pc1, "push", "-q", "origin", "answers")
	if err := w.Step(); err != nil {
		t.Fatal(err)
	}
	want := "fdds 建议 打 北风（2 个决策）\n建议 打 北风；摸到 四条；手牌 字 北风｜6s 按时\npong｜43s 超时\n"
	if len(mails) != 1 || mails[0] != want {
		t.Fatalf("mails: %q", mails)
	}
	if err := w.Step(); err != nil || len(mails) != 1 {
		t.Fatalf("nothing new, yet mailed: %v %q", err, mails)
	}
	if c := w.segCanvas(seg); c != "1920x1000+80" {
		t.Fatalf("the segment's canvas: %q", c)
	}
}

// With mjpos the line says where the card is, from the answer's state line and the canvas.
func TestTheCardIsPlacedByMjpos(t *testing.T) {
	tmp := t.TempDir()
	fake := filepath.Join(tmp, "mjpos")
	os.WriteFile(fake, []byte("#!/bin/sh\necho \"从左数第4张 args=$*\"\n"), 0o755)
	w := &Watcher{Mjpos: fake, Canvas: "1726x971+85"}
	body := "decision c 17 discard\n建议 打 九条\nstate pending=discard drawn=8s hand=[1m 9s 8s]\n"
	got := w.place(body, "9s", "")
	if got != "从左数第4张 args=-hand 1m 9s 8s -drawn 8s -choice 9s -w 1726 -h 971 -titlebar 85" {
		t.Fatalf("place: %q", got)
	}
	// the canvas PC1 measured with the segment comes before FDDS_CANVAS
	if got := w.place(body, "9s", "1920x1000+80"); got != "从左数第4张 args=-hand 1m 9s 8s -drawn 8s -choice 9s -w 1920 -h 1000 -titlebar 80" {
		t.Fatalf("place on the segment's canvas: %q", got)
	}
	if w.place("decision c 39 claim\nstate pending=claim drawn=- hand=[E E]\n", "pong", "") != "" {
		t.Fatalf("a claim placed")
	}
	if (&Watcher{}).place(body, "9s", "") != "" {
		t.Fatalf("placed without mjpos")
	}
}
