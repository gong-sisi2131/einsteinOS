package kernel

import (
	"context"

	"google.golang.org/adk/v2/include"
	"testing"
	"time"
)

// Kill(pid, SIGKILL) cancels the context PidCtx gives for the pid.
func TestKillCancelsThePidsContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	metaMu.Lock()
	taskMeta[987654] = &TaskMeta{Ctx: ctx, Cancel: cancel, Done: make(chan struct{})}
	metaMu.Unlock()
	defer func() { metaMu.Lock(); delete(taskMeta, 987654); metaMu.Unlock() }()
	got := PidCtx(987654)
	Kill(987654, int64(include.SIGKILL))
	select {
	case <-got.Done():
	case <-time.After(time.Second):
		t.Fatalf("the pid's context not cancelled by its kill")
	}
	if PidCtx(123456789) != context.Background() {
		t.Fatalf("no task, not Background")
	}
}
