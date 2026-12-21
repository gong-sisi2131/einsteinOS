package kernel

import (
	"strings"
	"sync"
	"testing"
	"time"
)

// A stream's pool is started before its activity: N conversations, each with the sample in its
// sandbox and the priming message by .format; none of it of any game.
func TestALiveStreamStartsItsPoolWithTheSampleAndThePrimingMessage(t *testing.T) {
	var mu sync.Mutex
	var prompts []string
	var files [][]ForkFile
	end := map[int64]chan struct{}{}
	s := &LiveStream{
		Name: "bus", Role: "live_test", N: 3, Deadline: 10 * time.Second,
		Sample: []ForkFile{{Name: "sample.bin", Data: []byte("abc")}},
		Prime:  "prime {name} {n} deadline={deadline} src={source}",
		Fields: func() map[string]string { return map[string]string{"source": "x://y"} },
		ForkFn: func(p string, f []ForkFile) (int64, error) {
			mu.Lock()
			defer mu.Unlock()
			prompts, files = append(prompts, p), append(files, f)
			pid := int64(len(prompts))
			end[pid] = make(chan struct{})
			return pid, nil
		},
		WaitFn: func(pid int64) { mu.Lock(); c := end[pid]; mu.Unlock(); <-c },
	}
	forks := func() int { mu.Lock(); defer mu.Unlock(); return len(prompts) }
	waitFor := func(f func() bool) {
		for i := 0; i < 200 && !f(); i++ {
			time.Sleep(5 * time.Millisecond)
		}
	}
	s.Ensure()
	waitFor(func() bool { return forks() == 3 })
	s.Ensure() // nothing missing: nothing started
	time.Sleep(20 * time.Millisecond)
	if forks() != 3 {
		t.Fatalf("started %d, want 3", forks())
	}
	for i, p := range prompts {
		if p != "prime bus 3 deadline=10s src=x://y" || len(files[i]) != 1 || files[i][0].Name != "sample.bin" || string(files[i][0].Data) != "abc" {
			t.Fatalf("conversation %d: %q %v", i, p, files[i])
		}
	}
	// one ends: the next Ensure starts the one missing, and only that
	mu.Lock()
	close(end[2])
	mu.Unlock()
	waitFor(func() bool { return strings.Contains(s.Stat(), "2 of 3") })
	s.Ensure()
	waitFor(func() bool { return forks() == 4 })
	if forks() != 4 || !strings.Contains(s.Stat(), "3 of 3 conversations, 4 started") {
		t.Fatalf("after one ended: %d forks, %s", forks(), s.Stat())
	}
	mu.Lock()
	for pid, c := range end {
		if pid != 2 {
			close(c)
		}
	}
	mu.Unlock()
	waitFor(func() bool { return strings.Contains(s.Stat(), "0 of 3") })
}

// A stream is found by its role: what asks, when a conversation's round is over, which stream it
// belongs to.
func TestALiveStreamIsFoundByItsRole(t *testing.T) {
	s := &LiveStream{Name: "n", Role: "live_role_x"}
	RegisterLiveStream(s)
	if got, ok := LiveStreamOf("live_role_x"); !ok || got != s {
		t.Fatalf("not found")
	}
	if _, ok := LiveStreamOf("another"); ok {
		t.Fatalf("found a stream of no role")
	}
}
