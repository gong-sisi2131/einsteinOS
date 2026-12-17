package kernel

// fdds_conv: a settled hand is reviewed by a conversation the kernel starts and holds to a hard
// deadline — FddsConvDeadline, 10 s from the fork, its bash commands included.  Not a conversation
// that works until it is done: the review is cut, its process group killed, when the deadline
// comes, and the digest says it was cut; what it answered in time goes into the digest (mail).
//
// The conversation is a judge (role spawn_judge_fdds: a leaf, as termination.go and conv_tree.go
// treat spawn_judge*): it is given the hand's lines and the replay check's result and answers once.
// It reviews a hand that is over — this player's own discards and claims against what the
// settlement showed — and is never asked about a hand still being played.

import (
	"fmt"
	"strings"
	"time"

	"google.golang.org/adk/v2/include"
)

// FddsConvDeadline bounds a review from fork to answer.
var FddsConvDeadline = 10 * time.Second

// FddsReview, when true, has each settled hand reviewed before its digest goes out.
var FddsReview bool

// the kernel's own primitives; replaced in tests
var (
	fddsForkFn = func(prompt string) (int64, error) { return ForkWithRole(prompt, ".", "spawn_judge_fdds") }
	fddsWaitFn = func(pid int64) { Wait(pid) }
	fddsKillFn = func(pid int64) { Kill(pid, int64(include.SIGKILL)) }
	fddsResFn  = GetResult
)

func fddsReviewPrompt(hand []string, check []string) string {
	verdict := "PASS"
	if len(check) > 0 {
		verdict = "FAIL: " + strings.Join(check, "; ")
	}
	var b strings.Builder
	fmt.Fprintf(&b, "[FDDS REVIEW — answer within %s of being started; the kernel cuts you at that moment]\n", FddsConvDeadline)
	b.WriteString("A hand of 南宁麻将 that is over, as einsteinOS's fdds device decoded it off Fiddler's capture ")
	b.WriteString("(tiles: 1-9m/s/p, E S W N C F P; seats 0-3; this player's own actions are the lines \"我出\" / \"我选\").\n")
	fmt.Fprintf(&b, "The kernel's replay of the hand against its settlement: %s\n\n", verdict)
	for _, l := range hand {
		b.WriteString(l + "\n")
	}
	b.WriteString("\nIn at most 8 lines: how the hand went for this player, which of their discards or claims ")
	b.WriteString("shaped the result, and anything in the decoded events that looks wrong. No preamble.\n")
	return b.String()
}

// fddsReviewHand runs one review under the deadline: its answer, how long it took, and whether it
// was cut.
func fddsReviewHand(hand []string, check []string) (answer string, took time.Duration, cut bool, err error) {
	start := time.Now()
	pid, err := fddsForkFn(fddsReviewPrompt(hand, check))
	if err != nil {
		return "", time.Since(start), false, err
	}
	done := make(chan struct{})
	go func() { fddsWaitFn(pid); close(done) }()
	left := FddsConvDeadline - time.Since(start)
	select {
	case <-done:
	case <-time.After(left):
		fddsKillFn(pid)
		cut = true
	}
	return strings.TrimSpace(fddsResFn(pid)), time.Since(start), cut, nil
}

// fddsDigestBody is a settled hand's digest: its lines, then the review.
func fddsDigestBody(hand []string, check []string) string {
	body := strings.Join(hand, "\n") + "\n"
	if len(check) > 0 {
		body += "\n重放校验: FAIL\n  " + strings.Join(check, "\n  ") + "\n"
	} else {
		body += "\n重放校验: PASS\n"
	}
	if !FddsReview {
		return body
	}
	ans, took, cut, err := fddsReviewHand(hand, check)
	switch {
	case err != nil:
		body += fmt.Sprintf("\n复盘: 未能开始 (%v)\n", err)
	case cut:
		body += fmt.Sprintf("\n复盘: %s 到点截断", FddsConvDeadline)
		if ans != "" {
			body += "，截断前的回答:\n" + ans + "\n"
		} else {
			body += "，没有回答\n"
		}
	default:
		body += fmt.Sprintf("\n复盘 (%.1f s):\n%s\n", took.Seconds(), ans)
	}
	return body
}
