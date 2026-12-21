package main

import (
	"context"
	"net"
	"net/http"
	"testing"
	"time"

	"google.golang.org/adk/v2/net/ghfast"
)

// hang is GitHub not answering: a request waits until it is given up.
type hang struct{}

func (hang) RoundTrip(r *http.Request) (*http.Response, error) {
	<-r.Context().Done()
	return nil, r.Context().Err()
}

// /healthz answers while the first connection to GitHub is still being made.
func TestHealthzAnswersWhileTheConnectionIsBeingMade(t *testing.T) {
	r, err := ghfast.NewRelay("https://u:ghp_x@github.com/o/r", ghfast.Options{Transport: hang{}})
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// start in the background: what is held is the time to the first answer, not start's return
	go start(ctx, r, ln, 0, func(string) {})
	c := &http.Client{Timeout: 300 * time.Millisecond}
	deadline := time.Now().Add(2 * time.Second)
	for {
		resp, err := c.Get("http://" + ln.Addr().String() + "/healthz")
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode != 200 {
				t.Fatalf("status %d", resp.StatusCode)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("no answer within 2 s while the connection is being made: %v", err)
		}
		time.Sleep(20 * time.Millisecond)
	}
}
