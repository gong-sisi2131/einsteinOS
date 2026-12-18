package main

import (
	"os/exec"
	"strings"
)

// answerBranch is the capture repository's branch the answers go to (kernel FddsSazAnswerBranch).
var answerBranch = "answers"

// field: a "name=value" word of the state line
func field(line, name string) string {
	for _, w := range strings.Fields(line) {
		if v, ok := strings.CutPrefix(w, name+"="); ok {
			return v
		}
	}
	return ""
}

// Answer puts the greedy answer of the state line for its commit on the answers branch at once —
// "<sha> <greedy>", a commit made with commit-tree in the checkout fddsgame already holds, pushed to
// the origin — so a decision is answered in the same tool call that reads it: 12/18 05:53:31-55
// c0b49e2b read greedy=9m at its second call and pushed it at its third, after 6-8 s of thinking
// and a second clone of the repository.  It says what it did: "<choice> pushed", or "-" when
// nothing is pending, "already" when the branch holds an answer for that commit.
func Answer(dir, line string) string {
	sha, greedy := field(line, "sha"), field(line, "greedy")
	if sha == "" || sha == "-" || greedy == "" || greedy == "-" || field(line, "settled") == "true" {
		return "-"
	}
	return answerPush(dir, sha+" "+greedy+"\n\n"+decisionKey(line)+"\n"+Advice(line, greedy)+"\n"+stateOf(line)) + " " + greedy
}

// decisionKey: the decision a commit's state is pending — capture, seq and kind — written in the
// answer's message body, so that a decision still pending in the next commits (other players'
// frames come between) is answered greedily once: 12/18 07:41:46-07:42:04 four commits with the
// same discard pending were each answered "6s", 07:42:26-07:43:05 four "8s"
func decisionKey(line string) string {
	// the hand's number in the capture with the seq, which starts again at 1 each hand: one capture holds
	// every hand played while Fiddler ran, and hand 2's seq 17 is not hand 1's
	return "decision " + field(line, "capture") + " " + field(line, "deal") + "." + field(line, "seq") + " " + field(line, "pending")
}

// answerPush commits msg on the answers branch as it is at the origin and pushes it; a push refused
// because the branch moved on meanwhile (another answer, the conversation's own commit) is made
// again on what is there, once.
func answerPush(dir, msg string) string {
	r := answerOnce(dir, msg)
	if r == "error:push" {
		r = answerOnce(dir, msg)
	}
	return r
}

// beforePush: a test's way to move the branch on between the fetch and the push
var beforePush = func() {}

func answerOnce(dir, msg string) string {
	git := func(a ...string) (string, error) {
		cmd := exec.Command("git", append([]string{"-C", dir}, a...)...)
		cmd.Env = append(cmd.Environ(), "GIT_AUTHOR_NAME=fddsgame", "GIT_AUTHOR_EMAIL=fddsgame@fdds",
			"GIT_COMMITTER_NAME=fddsgame", "GIT_COMMITTER_EMAIL=fddsgame@fdds")
		out, err := cmd.CombinedOutput()
		return strings.TrimSpace(string(out)), err
	}
	parent, tree := "", ""
	if _, err := git("fetch", "-q", "origin", "+refs/heads/"+answerBranch+":refs/remotes/origin/"+answerBranch); err == nil {
		parent, _ = git("rev-parse", "refs/remotes/origin/"+answerBranch)
		tree, _ = git("rev-parse", parent+"^{tree}")
	}
	if parent != "" { // one answer a commit, one greedy answer a decision
		sha := strings.Fields(msg)[0]
		_, key, _ := strings.Cut(msg, "\n\n")
		key, _, _ = strings.Cut(key, "\n")
		greedy := len(strings.Fields(key)) != 5 // a choice is judged by its decision and choice below
		if log, _ := git("log", "--format=%s", "-500", parent); greedy && answered(log, sha) {
			return "already"
		}
		if _, key, ok := strings.Cut(msg, "\n\n"); ok {
			key, _, _ = strings.Cut(key, "\n") // the decision line; the advice follows it
			log, _ := git("log", "--format=%s%x1f%b%x1e", "-500", parent)
			if decided(log, key) {
				return "already"
			}
		}
	}
	if tree == "" { // a branch not there yet: the empty tree
		tree, _ = git("hash-object", "-t", "tree", "-w", "--stdin")
	}
	args := []string{"commit-tree", tree, "-m", msg}
	if parent != "" {
		args = append(args, "-p", parent)
	}
	c, err := git(args...)
	if err != nil {
		return "error:commit-tree"
	}
	beforePush()
	if _, err := git("push", "-q", "origin", c+":refs/heads/"+answerBranch); err != nil {
		return "error:push"
	}
	return "pushed"
}

// answered: whether the answers branch's log holds an answer for sha
func answered(log, sha string) bool {
	for _, l := range strings.Split(log, "\n") {
		if f := strings.Fields(l); len(f) > 1 && (strings.HasPrefix(f[0], sha) || strings.HasPrefix(sha, f[0]) && len(f[0]) >= 7) {
			return true
		}
	}
	return false
}

// Choose puts the conversation's own choice for the state line's commit on the answers branch, by
// the same commit-tree and push as the greedy answer — so the conversation neither clones the
// repository nor makes the branch itself: 12/18 06:29 88beca71 cloned main, made answers from it
// with checkout -b, was refused and rebased main's segments onto answers, and the branch carried
// thousands of them.  A commit with no decision pending is not answered ("- nothing pending"):
// 06:26 e160bb8e answered "a P" for a settled hand, 06:29 88beca71 "9m" for a discard already made.
func Choose(dir, line, choice string) string {
	sha, pending := field(line, "sha"), field(line, "pending")
	if sha == "" || sha == "-" || pending == "" || pending == "none" || field(line, "settled") == "true" {
		return "- nothing pending"
	}
	if !fits(line, pending, choice) {
		return "- not a choice of " + pending
	}
	return answerPush(dir, sha+" "+choice+"\n\n"+decisionKey(line)+" "+choice+"\n"+Advice(line, choice)+"\n"+stateOf(line)) + " " + choice
}

// fits: a discard is of a tile in the hand (or the one drawn), a claim is pong or pass — a choice for
// another decision than the pending one is not an answer to it
func fits(line, pending, choice string) bool {
	switch pending {
	case "claim":
		return choice == "pong" || choice == "pass"
	case "discard":
		if choice == field(line, "drawn") {
			return true
		}
		if i := strings.Index(line, "hand=["); i >= 0 {
			if j := strings.Index(line[i:], "]"); j > 0 {
				for _, t := range strings.Fields(line[i+len("hand=[") : i+j]) {
					if t == choice {
						return true
					}
				}
			}
		}
	}
	return false
}

// decided: whether the answers branch's log (subject \x1f body \x1e, commit after commit) holds the
// answer key stands for — a greedy key ("decision <capture> <seq> <kind>"): any answer to the
// decision; a choice's ("… <choice>"): that choice for it, greedy or chosen — 12/18 08:49:25-08:50:26
// the conversation confirmed five greedy answers with -choice and each was pushed again
func decided(log, key string) bool {
	f := strings.Fields(key)
	base, choice := key, ""
	if len(f) == 5 {
		base, choice = strings.Join(f[:4], " "), f[4]
	}
	for _, c := range strings.Split(log, "\x1e") {
		subj, body, _ := strings.Cut(strings.TrimSpace(c), "\x1f")
		body, _, _ = strings.Cut(strings.TrimSpace(body), "\n") // the decision line
		if body != base && !strings.HasPrefix(body, base+" ") {
			continue
		}
		if choice == "" {
			return true
		}
		if s := strings.Fields(subj); body == base+" "+choice || (body == base && len(s) > 1 && s[len(s)-1] == choice) {
			return true
		}
	}
	return false
}

// stateOf: the hand as the line has it, under the advice — "state pending=… drawn=… hand=[…]" — for
// the mailer to place the card on the screen (mjlean's mjpos: its place from the left in the client's
// order, its slot's centre)
func stateOf(line string) string {
	h := ""
	if i := strings.Index(line, "hand=["); i >= 0 {
		if j := strings.Index(line[i:], "]"); j >= 0 {
			h = line[i : i+j+1]
		}
	}
	return "state pending=" + field(line, "pending") + " drawn=" + field(line, "drawn") + " " + h
}
