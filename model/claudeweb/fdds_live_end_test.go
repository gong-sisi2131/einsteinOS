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

// The live fdds conversation's round over is its end: the answer it wrote is the kernel's and it is
// sent no further message (12/18 01:11 a55753b4 was sent 这一轮没有工具调用 three times).
func TestTheLiveConversationIsSentNothingAfterItsRound(t *testing.T) {
	for _, stop := range []string{"end_turn", "user_canceled"} {
		t.Run(stop, func(t *testing.T) { liveRoundEnds(t, stop) })
	}
}

// liveRoundEnds: a round ended by stop is the live conversation's end (user_canceled: 12/18
// 03:43:39 1d7b8f4e, stopped in the web, was sent a Continue and went on)
func liveRoundEnds(t *testing.T, stop string) {
	kernelInitOnce.Do(kernel.Init)
	var mu sync.Mutex
	completions := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if !strings.HasSuffix(r.URL.Path, "/completion") {
			w.WriteHeader(200)
			return
		}
		completions++
		w.Header().Set("Content-Type", "text/event-stream")
		for _, ev := range []struct{ name, data string }{
			{"content_block_start", `{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`},
			{"content_block_delta", `{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"**answer:** einsteinos fdds answer 07abd6d96ce8ae19ec993e81dca09750e6ebe46c pass"}}`},
			{"content_block_stop", `{"type":"content_block_stop","index":0}`},
			{"message_delta", `{"type":"message_delta","delta":{"stop_reason":"` + stop + `"}}`},
			{"message_stop", `{"type":"message_stop"}`},
		} {
			w.Write([]byte("event: " + ev.name + "\ndata: " + ev.data + "\n\n"))
		}
	}))
	defer srv.Close()
	oldWin := apiWin
	apiWin = newAPIWindow(1000, time.Minute)
	t.Cleanup(func() { apiWin = oldWin })

	m := NewModel(NewClient(ClientConfig{BaseURL: srv.URL, OrgID: "org1", Cookie: "c=1"}), "claude-sonnet-4-6", "low")
	m.Shadow = &ShadowExecutor{WorkDir: t.TempDir(), Enabled: true}
	kernel.SetForkRole(kernel.RoleFddsLive)
	before := kernel.FddsSazStatForTest()
	done := make(chan struct{})
	go func() {
		m.completionLoop(context.Background(), "conv-live-1", m.newCompletionRequest("saz live"), false,
			func(*model.LLMResponse, error) bool { return true }, true)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		t.Fatalf("the live conversation was not ended after its round")
	}
	mu.Lock()
	defer mu.Unlock()
	if completions != 1 {
		t.Fatalf("the live conversation was sent %d messages after its round", completions-1)
	}
	if kernel.FddsSazStatForTest() == before {
		t.Fatalf("its written answer did not reach the kernel")
	}
}
