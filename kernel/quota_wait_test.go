package kernel

import (
	"testing"
	"time"
)

// 12/14 08:43:23 a wait of 47m39s; the verifications of 09:10:52 and 09:27:24 fell within it.
func TestQuotaWaitOver(t *testing.T) {
	quotaWaitMu.Lock()
	keep := quotaWaits
	quotaWaits = nil
	quotaWaitMu.Unlock()
	defer func() { quotaWaitMu.Lock(); quotaWaits = keep; quotaWaitMu.Unlock() }()
	at := func(h, m, s int) time.Time { return time.Date(2026, 12, 14, h, m, s, 0, time.UTC) }
	NoteQuotaWait(at(8, 43, 23), 30*time.Minute)
	NoteQuotaWait(at(9, 10, 0), 21*time.Minute) // meets the first: joined until 09:31
	w, ok := quotaWaitOver(at(9, 10, 52), at(9, 20, 58))
	if !ok || !w.From.Equal(at(8, 43, 23)) || !w.Until.Equal(at(9, 31, 0)) {
		t.Fatalf("%+v %v", w, ok)
	}
	if _, ok := quotaWaitOver(at(9, 20, 0), at(9, 40, 0)); ok {
		t.Fatal("past the wait's end: not covered")
	}
	NoteQuotaWait(at(10, 0, 0), 0)
	if _, ok := quotaWaitOver(at(10, 0, 0), at(10, 0, 1)); ok {
		t.Fatal("a wait of nothing is none")
	}
}
