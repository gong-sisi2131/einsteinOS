package claudeweb

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// a window with a controllable clock whose sleep advances the clock
func testWindow(limit int) (*apiWindow, *time.Time, *[]time.Duration) {
	clock := time.Unix(1_700_000_000, 0)
	var slept []time.Duration
	w := newAPIWindow(limit, 10*time.Minute)
	w.now = func() time.Time { return clock }
	w.sleep = func(d time.Duration) { slept = append(slept, d); clock = clock.Add(d) }
	return w, &clock, &slept
}

func TestWindowBlocksTheTenthRequestUntilTheOldestAgesOut(t *testing.T) {
	w, clock, slept := testWindow(3)
	for i := 0; i < 3; i++ {
		w.acquire()
		*clock = clock.Add(time.Minute)
	}
	if len(*slept) != 0 {
		t.Fatal("the first three must not wait")
	}
	w.acquire() // the oldest is 3 minutes old: wait ~7 minutes (+1s margin)
	if len(*slept) != 1 || (*slept)[0] < 7*time.Minute || (*slept)[0] > 7*time.Minute+5*time.Second {
		t.Fatalf("slept %v, want about 7m", *slept)
	}
}

func TestEveryAttemptThatReachedTheProxyHoldsASlotButOneThatNeverLeftIsRefunded(t *testing.T) {
	w, _, _ := testWindow(9)
	// a request that got a 429 and its retry that got a 5xx: two questions to the proxy
	w.acquire()
	w.acquire()
	// a TLS handshake timeout: nothing was sent
	slot := w.acquire()
	if !requestNeverSent(errors.New(`Post "https://x": net/http: TLS handshake timeout`)) {
		t.Fatal("a TLS handshake timeout never sent the request")
	}
	w.refund(slot)
	if got := w.used(); got != 2 {
		t.Fatalf("used=%d, want 2: retries that reached the server count, the unsent one does not", got)
	}
}

func TestRequestNeverSentIsConservative(t *testing.T) {
	for msg, want := range map[string]bool{
		"net/http: TLS handshake timeout":                                            true,
		"dial tcp 1.2.3.4:443: i/o timeout":                                          true,
		"dial tcp: lookup c.aimonkey.plus: no such host":                             true,
		"connect: connection refused":                                                true,
		"proxyconnect tcp: dial tcp 127.0.0.1:1080: connect: refused":                true,
		"context deadline exceeded (Client.Timeout exceeded while awaiting headers)": false, // sent, no answer yet
		"read tcp: connection reset by peer":                                         false,
		"unexpected EOF":                                                             false,
	} {
		if got := requestNeverSent(errors.New(msg)); got != want {
			t.Errorf("%q → %v want %v", msg, got, want)
		}
	}
	if requestNeverSent(nil) {
		t.Fatal("no error is not an unsent request")
	}
}

func TestWindowSurvivesARestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "api_window.json")
	w1, clock, _ := testWindow(3)
	w1.path = path
	for i := 0; i < 3; i++ {
		w1.acquire()
		*clock = clock.Add(30 * time.Second)
	}
	// "restart": a new process, same clock, empty memory
	w2, _, slept2 := testWindow(3)
	w2.now = func() time.Time { return *clock }
	w2.sleep = func(d time.Duration) { *slept2 = append(*slept2, d); *clock = clock.Add(d) }
	w2.path = path
	w2.acquire()
	if len(*slept2) != 1 {
		t.Fatalf("a fresh process must see the three requests the last one sent and wait; slept %v", *slept2)
	}
	if st, _ := os.Stat(path); st.Mode().Perm() != 0o600 {
		t.Fatalf("window file mode %v", st.Mode().Perm())
	}
}

func TestWindowDropsStaleEntriesOnLoadAndToleratesGarbage(t *testing.T) {
	path := filepath.Join(t.TempDir(), "w.json")
	w, clock, slept := testWindow(2)
	w.path = path
	old := clock.Add(-30 * time.Minute).UnixNano()
	os.WriteFile(path, []byte(fmt.Sprintf("[%d,%d]", old, old+1)), 0o600)
	w.acquire()
	w.acquire()
	if len(*slept) != 0 {
		t.Fatal("entries older than the window must not count")
	}
	os.WriteFile(path, []byte("not json"), 0o600)
	w2, _, _ := testWindow(2)
	w2.path = path
	w2.acquire() // must not panic or hang
}

func TestTwoProcessesShareOneWindowThroughTheFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "w.json")
	a, clock, _ := testWindow(2)
	a.path = path
	b, _, slept := testWindow(2)
	b.now = func() time.Time { return *clock }
	b.sleep = func(d time.Duration) { *slept = append(*slept, d); *clock = clock.Add(d) }
	b.path = path

	a.acquire()
	*clock = clock.Add(time.Second)
	a.acquire()
	*clock = clock.Add(time.Second)
	b.acquire() // b never sent anything itself, but a already used the budget
	if len(*slept) != 1 {
		t.Fatalf("the second process must wait for the first one's requests to age out; slept %v", *slept)
	}
}

// The proxy refused a request while the window still let requests out: from then on the window
// lets out what the proxy took, and gives one back per window without a refusal.
func TestARefusalFromTheProxyNarrowsTheWindowToWhatItTookAndQuietWidensItAgain(t *testing.T) {
	w, clock, slept := testWindow(9)
	for i := 0; i < 5; i++ { // the fifth is refused: the proxy took four of ours
		w.acquire()
		*clock = clock.Add(10 * time.Second)
	}
	w.throttled()
	if w.cap != 4 {
		t.Fatalf("the window lets %d out after a refusal with 5 of ours, want 4", w.cap)
	}
	before := len(*slept)
	w.acquire() // 5 held, 4 allowed: waits for the oldest to age out
	if len(*slept) == before {
		t.Fatalf("a request went out over what the proxy took")
	}
	// a quiet window: one more
	*clock = clock.Add(10 * time.Minute)
	w.acquire()
	if w.cap != 5 {
		t.Fatalf("after a window without a refusal the window lets %d out, want 5", w.cap)
	}
	// never past the configured limit
	*clock = clock.Add(2 * time.Hour)
	w.acquire()
	if w.cap != 9 {
		t.Fatalf("the window lets %d out after a long quiet, want 9", w.cap)
	}
}

// The slots in the file are one account's: the proxy counts per account. 11/19 the run was
// restarted with another account's cookie (share-session changed, the org id did not) and every
// fork of the new account first slept 4 to 5 minutes on the old account's nine requests
// ("9 requests in the last 10m0s, sleeping 4m40s" at 08:07:52).
func TestTheWindowCountsOnlyItsOwnAccountsRequests(t *testing.T) {
	path := filepath.Join(t.TempDir(), "api_window.json")
	oldCookie := "_ga=GA1.1.1; share-device=a65c26fb; share-session=1moa7ng1ejw81ddmo5vufnpvfa1tle59; lastActiveOrg=58cd53e2"
	newCookie := "_ga=GA1.1.2; share-device=a2fc5bdb; share-session=jxxwzk01cveq6gdmz0tpl1v27f14fvc5; lastActiveOrg=58cd53e2"
	if windowAccount(oldCookie) == windowAccount(newCookie) || windowAccount(oldCookie) == "" {
		t.Fatalf("two accounts not told apart: %q %q", windowAccount(oldCookie), windowAccount(newCookie))
	}
	if strings.Contains(windowAccount(newCookie), "jxxwzk01") {
		t.Fatal("the session itself is kept in the window file")
	}

	a, clock, _ := testWindow(9)
	a.path = path
	a.setAccount(windowAccount(oldCookie))
	for i := 0; i < 9; i++ {
		a.acquire()
	}
	b, _, slept := testWindow(9)
	b.now = func() time.Time { return *clock }
	b.sleep = func(d time.Duration) { *slept = append(*slept, d); *clock = clock.Add(d) }
	b.path = path
	b.setAccount(windowAccount(newCookie))
	b.acquire()
	if len(*slept) != 0 {
		t.Fatalf("the new account waited on the old account's requests: slept %v", *slept)
	}
	// the same account after a restart still sees what it sent
	c, _, slept2 := testWindow(9)
	c.now = func() time.Time { return *clock }
	c.sleep = func(d time.Duration) { *slept2 = append(*slept2, d); *clock = clock.Add(d) }
	c.path = path
	c.setAccount(windowAccount(newCookie))
	if n := c.used(); n != 1 {
		t.Fatalf("the same account after a restart sees %d of its requests, want 1", n)
	}
	// a file written before the account was recorded (11/19: a bare list) is no account's
	os.WriteFile(path, []byte(fmt.Sprintf("[%d,%d,%d]", clock.UnixNano(), clock.UnixNano()+1, clock.UnixNano()+2)), 0o600)
	d, _, _ := testWindow(9)
	d.now = func() time.Time { return *clock }
	d.path = path
	d.setAccount(windowAccount(newCookie))
	if n := d.used(); n != 0 {
		t.Fatalf("an account counted %d requests of a file that names no account", n)
	}
}

// A refusal with fewer of ours than the proxy has already taken in one window is the shared
// count spent by others on the same car ("当前车队模型…提问频率过快"), not a smaller count for us:
// the window does not narrow on it. 11/19 the proxy took nine of ours before 12:00, then refused
// at 12:21:39 with five and at 12:25:48 with four, and the window went 8 → 4 → 3 — ten
// conversations sharing three requests in ten minutes, each waiting up to 5m50s.
func TestARefusalWithFewerThanTheProxyTookDoesNotNarrowTheWindow(t *testing.T) {
	w, clock, _ := testWindow(9)
	for i := 0; i < 8; i++ { // eight of ours answered in one window
		w.acquire()
		w.answered()
		*clock = clock.Add(10 * time.Second)
	}
	w.acquire()
	w.throttled() // 12:00:37: the ninth refused, nine of ours in the window
	if w.cap != 8 {
		t.Fatalf("a refusal at what the proxy took narrows to %d, want 8", w.cap)
	}
	*clock = clock.Add(11 * time.Minute) // they age out
	for i := 0; i < 5; i++ {
		w.acquire()
		*clock = clock.Add(10 * time.Second)
	}
	before := w.cap // a quiet window gave one back
	w.throttled()   // 12:21:39: refused with five of ours
	if w.cap != before {
		t.Fatalf("a refusal with five of ours, the proxy having taken eight, narrowed the window from %d to %d", before, w.cap)
	}
	for i := 0; i < 3; i++ {
		w.acquire()
		w.answered()
	}
	capNow := w.cap
	w.throttled() // refused with eight of ours: the proxy has answered eight before
	if w.cap != capNow {
		t.Fatalf("a refusal with as many as the proxy has answered narrowed the window from %d to %d", capNow, w.cap)
	}
}

// A refusal does not lower what the proxy has been measured to answer: 11/19 the window went
// 9 → 8 → 7 → 6 → 5 → 4 between 16:22:16 and 16:38:52, each refusal setting what the proxy
// "took" to one less than the refused count, so the next refusal at the narrowed window was
// always "at what it took" and narrowed it again.
func TestRefusalsAtTheWindowDoNotRatchetItDown(t *testing.T) {
	w, clock, _ := testWindow(9)
	for i := 0; i < 8; i++ {
		w.acquire()
		w.answered()
	}
	w.acquire()
	w.throttled() // 16:22:16: refused with nine, eight answered before → the window lets 8
	if w.cap != 8 {
		t.Fatalf("cap %d, want 8", w.cap)
	}
	for _, n := range []int{8, 7, 6, 5} { // 16:27:36, 16:31:52, 16:32:09, 16:38:52
		*clock = clock.Add(11 * time.Minute)
		for i := 0; i < n; i++ {
			w.acquire()
		}
		before := w.cap
		w.throttled()
		if w.cap != before || w.took != 8 {
			t.Fatalf("refused with %d of ours, the proxy having answered 8: window %d → %d, answered mark %d", n, before, w.cap, w.took)
		}
	}
}

// A refusal for requests too often narrows the window; one for a quota spent until a named time does
// not (12/30 03:52:25: the window narrowed to 1 by a spent quota, the next account waiting for it).
func TestASpentQuotaDoesNotNarrowTheWindow(t *testing.T) {
	often := `{"error":{"details":{"error_visibility":"user_facing"},"message":" 当前车队模型【claude-sonnet-4-6-low】提问频率过快，请重试或重新发起新对话。The current team's [claude-sonnet-4-6-low] count has reached the limit, please try again or start a new conversation.","type":"permission_error"}}`
	spent := `{"error":{"details":{"error_visibility":"user_facing"},"message":" 您的账号当前的使用次数已达上限: 已使用40，预占中0，合计占用40/40，本次需要1，剩余0，请2026-12-30 12:21:23后重试或购买更高使用量的套餐。|Your account's current usage count has reached the limit","type":"permission_error"}}`
	if !isProxyThrottle(often) || !throttlesWindow(often) {
		t.Fatalf("requests too often: throttle %v, narrows %v", isProxyThrottle(often), throttlesWindow(often))
	}
	if !isQuotaSpent(spent) || throttlesWindow(spent) || isQuotaSpent(often) {
		t.Fatalf("a spent quota: spent %v, narrows %v; too often taken as spent %v", isQuotaSpent(spent), throttlesWindow(spent), isQuotaSpent(often))
	}
}

// A layer's request leaves one slot for the game's and waits while one of the game's waits; the
// game's takes the last slot.
func TestALayersRequestLeavesASlotForTheGame(t *testing.T) {
	now := time.Unix(1000, 0)
	w := newAPIWindow(3, 5*time.Minute)
	w.now = func() time.Time { return now }
	slept := 0
	w.sleep = func(d time.Duration) { slept++; now = now.Add(d) }
	w.acquireAs(true)
	w.acquireAs(true) // 2 of 3: one left for the game
	if slept != 0 || w.used() != 2 {
		t.Fatalf("two layer requests: used %d, slept %d", w.used(), slept)
	}
	w.acquireAs(false) // the game takes the last slot at once
	if slept != 0 || w.used() != 3 {
		t.Fatalf("the game's request: used %d, slept %d", w.used(), slept)
	}
	w2 := newAPIWindow(3, 5*time.Minute)
	w2.now = func() time.Time { return now }
	w2.acquireAs(true)
	w2.acquireAs(true)
	w2.sleep = func(d time.Duration) { slept++; now = now.Add(d) }
	before := slept
	w2.acquireAs(true) // a third layer request waits for a slot to come back, not taking the game's
	if slept == before {
		t.Fatalf("a layer's request took the game's slot")
	}
	w3 := newAPIWindow(3, 5*time.Minute)
	w3.now = func() time.Time { return now }
	w3.liveWaiting = 1 // a request of the game's waiting
	looked := 0
	w3.sleep = func(d time.Duration) {
		looked++
		if looked == 2 {
			w3.mu.Lock()
			w3.liveWaiting = 0
			w3.mu.Unlock()
		}
		now = now.Add(d)
	}
	w3.acquireAs(true)
	if looked < 2 {
		t.Fatalf("a layer's request did not wait while the game's waited: looked %d", looked)
	}
}

// A request's Low is not sent to the proxy.
func TestARequestsLowIsNotSent(t *testing.T) {
	b, _ := json.Marshal(&CompletionRequest{Low: true, Prompt: "p"})
	if strings.Contains(string(b), "Low") || strings.Contains(string(b), "low") {
		t.Fatalf("%s", b)
	}
}

// A layer's request waits while a hand is being played, and goes when it is over; the game's does not
// wait for it.
func TestALayersRequestWaitsWhileAHandIsPlayed(t *testing.T) {
	old := gameBusy
	defer func() { gameBusy = old }()
	busy := true
	gameBusy = func() bool { return busy }
	now := time.Unix(1000, 0)
	w := newAPIWindow(3, 5*time.Minute)
	w.now = func() time.Time { return now }
	waited := 0
	w.sleep = func(d time.Duration) {
		waited++
		if waited == 3 {
			busy = false
		}
		now = now.Add(d)
	}
	w.acquireAs(false)
	if waited != 0 {
		t.Fatalf("the game's request waited for the hand")
	}
	w.acquireAs(true)
	if waited != 3 || w.used() != 2 {
		t.Fatalf("a layer's request in a hand: waited %d, used %d", waited, w.used())
	}
}

// A live stream's message refused for asking too often is handed on when another account's
// conversation takes it; a spent quota, or a request with no hand-on, is not.
func TestARefusedLiveMessageIsHandedOn(t *testing.T) {
	often := `{"error":{"message":" 当前车队模型【claude-sonnet-4-6-low】提问频率过快，请重试或重新发起新对话。","type":"permission_error"}}`
	spent := `{"error":{"message":" 您的账号当前的使用次数已达上限: 已使用40，预占中0，合计占用40/40，本次需要1，剩余0，请2026-12-30 12:21:23后重试","type":"permission_error"}}`
	taken := 0
	req := &CompletionRequest{HandOn: func() bool { taken++; return true }}
	if !handedOn(often, req) || taken != 1 {
		t.Fatalf("too often: not handed on (%d)", taken)
	}
	if handedOn(spent, req) || taken != 1 {
		t.Fatalf("a spent quota handed on (%d)", taken)
	}
	if handedOn(often, &CompletionRequest{}) || handedOn(often, &CompletionRequest{HandOn: func() bool { return false }}) {
		t.Fatalf("handed on with no conversation to take it")
	}
}
