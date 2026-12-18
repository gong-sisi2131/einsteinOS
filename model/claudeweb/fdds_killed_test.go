package claudeweb

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"google.golang.org/adk/v2/kernel"
	"google.golang.org/adk/v2/model"
)

// The live fdds conversation killed here (its context done) is stopped there: stop_response, and no
// message after.
func TestAKilledLiveConversationIsStoppedThere(t *testing.T) {
	kernelInitOnce.Do(kernel.Init)
	var mu sync.Mutex
	completions, stops := 0, 0
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/stop_response"):
			mu.Lock()
			stops++
			mu.Unlock()
			w.WriteHeader(200)
		case strings.HasSuffix(r.URL.Path, "/completion"):
			mu.Lock()
			completions++
			mu.Unlock()
			w.Header().Set("Content-Type", "text/event-stream")
			fl := w.(http.Flusher)
			for i := 0; i < 50; i++ { // a round thinking on, an event every 50 ms
				select {
				case <-release:
					return
				case <-time.After(50 * time.Millisecond):
				}
				w.Write([]byte("event: ping\ndata: {}\n\n"))
				fl.Flush()
			}
		default:
			w.WriteHeader(200)
		}
	}))
	defer srv.Close()
	defer close(release)
	oldWin := apiWin
	apiWin = newAPIWindow(1000, time.Minute)
	t.Cleanup(func() { apiWin = oldWin })
	m := NewModel(NewClient(ClientConfig{BaseURL: srv.URL, OrgID: "org1", Cookie: "c=1"}), "claude-sonnet-4-6", "low")
	m.Shadow = &ShadowExecutor{WorkDir: t.TempDir(), Enabled: true}
	kernel.SetForkRole(kernel.RoleFddsLive)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		m.completionLoop(ctx, "conv-live-killed", m.newCompletionRequest("saz live"), false,
			func(*model.LLMResponse, error) bool { return true }, true)
		close(done)
	}()
	time.Sleep(300 * time.Millisecond)
	cancel() // SIGKILL here
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatalf("not ended after its kill")
	}
	mu.Lock()
	defer mu.Unlock()
	if stops != 1 || completions != 1 {
		t.Fatalf("stop_response %d, completions %d", stops, completions)
	}
}
