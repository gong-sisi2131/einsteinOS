package kernel

import (
	"testing"
)

// 12/11 the integration unit's tree passed every gate at 11:26:51 and was pushed; its verdict and
// review waited on its five parts from 11:34:11 until 12:00:16.
func TestAnAttemptWhoseTreeWasPushedDoesNotWaitForTheConversationsBelowIt(t *testing.T) {
	calls := 0
	wait := func() bool { calls++; return true }
	if waited, _ := attemptWaitsBelow(true, wait); waited || calls != 0 {
		t.Fatalf("pushed: waited=%v, %d wait(s)", waited, calls)
	}
	if waited, ended := attemptWaitsBelow(false, wait); !waited || !ended || calls != 1 {
		t.Fatalf("not pushed: waited=%v ended=%v, %d wait(s)", waited, ended, calls)
	}
}
