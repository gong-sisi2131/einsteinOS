package claudeweb

import (
	"testing"
	"time"
)

// 12/24 02:18 five theory files Axle was asked to check for up to 120s were cut at 15s and 20s.
func TestAnAxleRequestIsWaitedForAsLongAsItAsksAxleFor(t *testing.T) {
	g, long := axleGuard(`{"content":"theorem x : True := trivial","timeout_seconds":120}`, 15*time.Second)
	if !long || g != 150*time.Second {
		t.Errorf("guard %v %v, want 150s", g, long)
	}
	for _, p := range []string{`{"content":"x"}`, `not json`, `{"timeout_seconds":0}`} {
		if g, long := axleGuard(p, 15*time.Second); long || g != 15*time.Second {
			t.Errorf("%s: guard %v %v, want the base", p, g, long)
		}
	}
}
