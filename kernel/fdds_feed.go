package kernel

// fdds_feed: each answer the kernel takes goes at once to whoever listens on this machine's loopback
// (PC1, through `ssh -L` to it) — its commit, its choice, and the state it was made for read from the
// live mirror (fdds_live.go): what fddspc1 places its disc by — before it is put on the answers
// branch, which goes on behind it for the record.  12/30 01:28-01:29 the answers were on the branch
// 2.8-5.6 s after they were taken, and on PC1's screen after its poll; the person, 12/30:
// 我最想的还是每一次决策都很快到达.

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"google.golang.org/adk/v2/net/nnmj"
)

// FddsFeedAddr: where the feed listens — a loopback address only (127.0.0.1:8867); "" no feed.
var FddsFeedAddr = "127.0.0.1:8867"

// FddsFeedAnswer is one answer as the feed sends it, a JSON object a line.
type FddsFeedAnswer struct {
	Sha     string   `json:"sha"`
	Choice  string   `json:"choice"`
	Seq     string   `json:"seq"`  // <deal>.<seq>, as the answer's decision line writes it
	Kind    string   `json:"kind"` // discard or claim
	Pending string   `json:"pending"`
	Drawn   string   `json:"drawn"`
	Hand    []string `json:"hand"`
	Took    float64  `json:"took"` // seconds from the commit's read here to the answer sent
}

var fddsFeed struct {
	mu     sync.Mutex
	subs   map[chan []byte]bool
	addr   string // where it listens, once it does
	sent   int
	sentAt map[string]time.Time // "<deal>.<seq> <kind>" -> when its first answer was sent to PC1
}

// fddsFeedHandFn: the hand at a commit (a test's own).
var fddsFeedHandFn = fddsLiveHand

// FddsFeedStart listens on FddsFeedAddr, a loopback address, and serves /answers as server-sent
// events, one per answer, a comment every 15 s to keep the line open.
func FddsFeedStart() error {
	if FddsFeedAddr == "" {
		return nil
	}
	host, _, err := net.SplitHostPort(FddsFeedAddr)
	if err != nil {
		return err
	}
	if ip := net.ParseIP(host); host != "localhost" && (ip == nil || !ip.IsLoopback()) {
		return fmt.Errorf("the feed listens on a loopback address only, not %s", FddsFeedAddr)
	}
	ln, err := net.Listen("tcp", FddsFeedAddr)
	if err != nil {
		return err
	}
	fddsFeed.mu.Lock()
	fddsFeed.addr = ln.Addr().String()
	fddsFeed.mu.Unlock()
	mux := http.NewServeMux()
	mux.HandleFunc("/answers", fddsFeedServe)
	mux.HandleFunc("/segments", fddsDirectServe) // PC1's segments straight here (fdds_direct.go)
	go http.Serve(ln, mux)
	log.Printf("[fdds_feed] the answers sent as they are taken on http://%s/answers (PC1: ssh -N -L %s:%s tokyo)", ln.Addr(), portOf(ln.Addr().String()), ln.Addr())
	return nil
}

func portOf(addr string) string {
	_, p, _ := net.SplitHostPort(addr)
	return p
}

func fddsFeedServe(w http.ResponseWriter, r *http.Request) {
	fl, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "no streaming", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	ch := make(chan []byte, 16)
	fddsFeed.mu.Lock()
	if fddsFeed.subs == nil {
		fddsFeed.subs = map[chan []byte]bool{}
	}
	fddsFeed.subs[ch] = true
	n := len(fddsFeed.subs)
	fddsFeed.mu.Unlock()
	log.Printf("[fdds_feed] %s listens (%d listening)", r.RemoteAddr, n)
	defer func() {
		fddsFeed.mu.Lock()
		delete(fddsFeed.subs, ch)
		fddsFeed.mu.Unlock()
	}()
	fmt.Fprint(w, ": the answers as they are taken\n\n")
	fl.Flush()
	tick := time.NewTicker(15 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case b := <-ch:
			fmt.Fprintf(w, "data: %s\n\n", b)
			fl.Flush()
		case <-tick.C:
			fmt.Fprint(w, ": ping\n\n")
			fl.Flush()
		}
	}
}

// fddsFeedPublishFn sends an answer the kernel took to the feed's listeners (a test's own).
var fddsFeedPublishFn = func(sha, choice string) { go fddsFeedPublish(sha, choice) }

// fddsFeedPublish reads the hand at the answer's commit from the mirror and sends the answer with it
// to every listener; with none listening, nothing is read.
func fddsFeedPublish(sha, choice string) {
	fddsFeed.mu.Lock()
	n := len(fddsFeed.subs)
	fddsFeed.mu.Unlock()
	if n == 0 {
		return
	}
	t0 := time.Now()
	h, full, err := fddsFeedHandFn(sha)
	if err != nil {
		log.Printf("[fdds_feed] %s %s: not sent, the hand not read: %v", short7(sha), choice, fddsTail(err.Error(), 160))
		return
	}
	a := fddsFeedAnswerOf(full, choice, h)
	if readAt := fddsSazReadAt(full); !readAt.IsZero() {
		a.Took = fddsSazNow().Sub(readAt).Seconds()
	}
	sent := fddsFeedSend(a)
	log.Printf("[fdds_feed] %s %s: sent to %d listener(s), %.1fs after its commit was read (the hand read in %.2fs)", short7(full), choice, sent, a.Took, time.Since(t0).Seconds())
}

// fddsFeedSend sends an answer to every listener of the feed, keeping when its decision's first
// answer was sent; it says to how many.
func fddsFeedSend(a FddsFeedAnswer) int {
	b, _ := json.Marshal(a)
	fddsFeed.mu.Lock()
	defer fddsFeed.mu.Unlock()
	sent := 0
	for ch := range fddsFeed.subs {
		select {
		case ch <- b:
			sent++
		default: // a listener that does not read does not hold the others up
		}
	}
	fddsFeed.sent++
	if sent > 0 { // when this decision's answer reached PC1's feed first: what its disc was shown by
		if fddsFeed.sentAt == nil {
			fddsFeed.sentAt = map[string]time.Time{}
		}
		if k := a.Seq + " " + a.Kind; fddsFeed.sentAt[k].IsZero() {
			fddsFeed.sentAt[k] = time.Now()
		}
	}
	return sent
}

// fddsFeedAnswerOf: the feed's answer for a commit, its choice and the hand there.
func fddsFeedAnswerOf(sha, choice string, h *nnmj.Hand) FddsFeedAnswer {
	return FddsFeedAnswer{Sha: sha, Choice: choice, Seq: fmt.Sprintf("%d.%d", h.Deals, h.Seq), Kind: h.Pending,
		Pending: h.Pending, Drawn: h.Drawn, Hand: strings.Fields(h.Text())}
}

// fddsSazReadAt: when this machine read the commit (the hand's ref or main), zero for none.
func fddsSazReadAt(sha string) time.Time {
	s := &fddsSaz
	s.mu.Lock()
	defer s.mu.Unlock()
	_, at := fddsSazReadLocked(sha)
	return at
}

// fddsFeedStop is for tests: the listeners let go.
func fddsFeedStop(ctx context.Context) {
	fddsFeed.mu.Lock()
	fddsFeed.subs = nil
	fddsFeed.mu.Unlock()
}

// fddsFeedSentAt: when each decision's first answer was sent to a listener of the feed, by
// "<deal>.<seq> <kind>" (a copy).
func fddsFeedSentAt() map[string]time.Time {
	fddsFeed.mu.Lock()
	defer fddsFeed.mu.Unlock()
	m := make(map[string]time.Time, len(fddsFeed.sentAt))
	for k, v := range fddsFeed.sentAt {
		m[k] = v
	}
	return m
}

// fddsFeedListening: someone listens on the feed.
func fddsFeedListening() bool {
	fddsFeed.mu.Lock()
	defer fddsFeed.mu.Unlock()
	return len(fddsFeed.subs) > 0
}
