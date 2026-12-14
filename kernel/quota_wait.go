package kernel

// quota_wait.go — when a conversation of this process waited for its account's quota.
//
// 12/14 08:43:23 to 09:31 a conversation of uintegration6801c77ff6f7 waited for its account's
// quota ("rate limit wait, 47m39s remaining"); the verifications of 09:10:52 and 09:27:24 gave the
// same smoke failure on the same tree, and nothing the kernel wrote set the wait beside them.

import (
	"sort"
	"sync"
	"time"
)

// quotaWait: a wait for an account's quota, from when until when.
type quotaWait struct{ From, Until time.Time }

var (
	quotaWaitMu sync.Mutex
	quotaWaits  []quotaWait
)

// quotaWaitsKept: how many waits are kept, the newest.
const quotaWaitsKept = 64

// NoteQuotaWait: a conversation begins waiting d for its account's quota at from (claudeweb).
func NoteQuotaWait(from time.Time, d time.Duration) {
	if d <= 0 {
		return
	}
	quotaWaitMu.Lock()
	defer quotaWaitMu.Unlock()
	quotaWaits = append(quotaWaits, quotaWait{from, from.Add(d)})
	if n := len(quotaWaits); n > quotaWaitsKept {
		quotaWaits = append([]quotaWait(nil), quotaWaits[n-quotaWaitsKept:]...)
	}
}

// quotaWaitOver: the waits, joined where they meet, that cover the whole of [from, to] — the
// joined wait, and whether one does.
func quotaWaitOver(from, to time.Time) (quotaWait, bool) {
	quotaWaitMu.Lock()
	ws := append([]quotaWait(nil), quotaWaits...)
	quotaWaitMu.Unlock()
	sort.Slice(ws, func(i, j int) bool { return ws[i].From.Before(ws[j].From) })
	var cur quotaWait
	for i, w := range ws {
		if i == 0 || w.From.After(cur.Until) {
			if !cur.From.IsZero() && !cur.From.After(from) && !cur.Until.Before(to) {
				return cur, true
			}
			cur = w
			continue
		}
		if w.Until.After(cur.Until) {
			cur.Until = w.Until
		}
	}
	if !cur.From.IsZero() && !cur.From.After(from) && !cur.Until.Before(to) {
		return cur, true
	}
	return quotaWait{}, false
}
