package fddsanswers

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// The feed's answers come as the branch watcher's Answer, a comment or a broken line passed over, and
// the feed read again after it drops.
func TestTheFeedGivesTheKernelsAnswersAsTheyCome(t *testing.T) {
	conns := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conns++
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, ": the answers as they are taken\n\n")
		fmt.Fprint(w, "data: {broken\n\n")
		fmt.Fprintf(w, "data: {\"sha\":\"4b1c663%d\",\"choice\":\"4m\",\"seq\":\"1.65\",\"kind\":\"discard\",\"pending\":\"discard\",\"drawn\":\"4m\",\"hand\":[\"4m\",\"F\"],\"took\":5.2}\n\n", conns)
		w.(http.Flusher).Flush()
	}))
	defer srv.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	got := make(chan Answer, 4)
	go Feed(ctx, srv.URL, func(a Answer, took float64) {
		if took != 5.2 {
			t.Errorf("took %v", took)
		}
		got <- a
	}, func(string) {})
	for i := 1; i <= 2; i++ {
		select {
		case a := <-got:
			if a.Sha != fmt.Sprintf("4b1c663%d", i) || a.Choice != "4m" || a.Seq != "1.65" || a.Pending != "discard" || a.Drawn != "4m" || len(a.Hand) != 2 || a.By != "kernel" {
				t.Fatalf("answer %d: %+v", i, a)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("answer %d not given (the feed read again after it dropped)", i)
		}
	}
}
