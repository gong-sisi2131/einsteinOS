package nnmj

import (
	"context"
	"fmt"
	"io"
	"log"
	"os/exec"
	"strings"
	"sync"
	"time"

	"google.golang.org/adk/v2/net/fiddler"
)

var seatName = []string{"0号位", "1号位", "2号位", "3号位"}

func seat(e Event) string {
	s := num(e["seat"])
	if s >= 0 && s < 4 {
		return seatName[s]
	}
	return fmt.Sprintf("%d号位", s)
}

func clock(e Event) string {
	at, _ := e["at"].(string)
	if len(at) >= 23 {
		return at[11:23]
	}
	return at
}

func tiles(v any) string {
	l, _ := v.([]any)
	var s []string
	for _, x := range l {
		s = append(s, fmt.Sprint(x))
	}
	return strings.Join(s, " ")
}

// Line is an event as one readable line; "" for events not worth a line (sync, ready, ...).
func Line(e Event) string {
	c := clock(e)
	switch e["ev"] {
	case "game_start":
		return c + " 开局"
	case "deal":
		return fmt.Sprintf("%s 发牌: %s", c, tiles(e["hand"]))
	case "draw":
		if e["tile"] == "?" {
			return fmt.Sprintf("%s #%d %s 摸牌", c, num(e["seq"]), seat(e))
		}
		return fmt.Sprintf("%s #%d %s 摸 %s", c, num(e["seq"]), seat(e), e["tile"])
	case "discard":
		l := fmt.Sprintf("%s #%d %s 打 %s", c, num(e["seq"]), seat(e), e["tile"])
		if o, _ := e["offers"].([]any); len(o) > 0 {
			var k []string
			for _, x := range o {
				k = append(k, fmt.Sprint(x.(Event)["kind"]))
			}
			l += " (可: " + strings.Join(k, ",") + ")"
		}
		return l
	case "meld":
		return fmt.Sprintf("%s #%d %s %s %s (来自%s)", c, num(e["seq"]), seat(e), e["kind"], e["tile"], seatName[num(e["from"])&3])
	case "my_discard":
		return fmt.Sprintf("%s    我出 %s", c, e["tile"])
	case "my_claim":
		return fmt.Sprintf("%s    我选 %s", c, e["kind"])
	case "settle":
		var b strings.Builder
		fmt.Fprintf(&b, "%s 结算:", c)
		d, _ := e["delta"].([]any)
		h, _ := e["hands"].([]any)
		for s := 0; s < 4 && s < len(d) && s < len(h); s++ {
			fmt.Fprintf(&b, "\n  %s %+d  手牌 %s", seatName[s], num(d[s]), tiles(h[s]))
		}
		return b.String()
	case "player_left":
		return c + " 有人离桌"
	case "table_closed":
		return c + " 桌子关闭"
	}
	return ""
}

// Watcher reads fiddler records, writes each hand's events as lines to Out, and mails each hand:
// what is new every Every while it is played, and the whole hand once it is settled.
type Watcher struct {
	Out   io.Writer
	Mail  func(subject, body string) error // nil: no mail
	Every time.Duration                    // 0: only when the hand is settled

	mu      sync.Mutex
	table   *Table
	hand    []string // lines of the hand being played
	sent    int      // of them, mailed already
	hands   int
	lastBox time.Time
	mailers sync.WaitGroup
}

func (w *Watcher) Run(ctx context.Context, r io.Reader) error {
	w.table = NewTable()
	rd := fiddler.NewReader(r)
	stop := make(chan struct{})
	defer close(stop)
	if w.Mail != nil && w.Every > 0 {
		go func() {
			t := time.NewTicker(w.Every)
			defer t.Stop()
			for {
				select {
				case <-stop:
					return
				case <-t.C:
					w.flush(false)
				}
			}
		}()
	}
	for ctx.Err() == nil {
		rec, err := rd.Next()
		if err != nil {
			w.mailers.Wait()
			if err == io.EOF {
				return nil
			}
			return err
		}
		for _, e := range w.table.Feed(rec) {
			w.take(e)
		}
	}
	w.mailers.Wait()
	return ctx.Err()
}

func (w *Watcher) take(e Event) {
	l := Line(e)
	if l == "" {
		return
	}
	if w.Out != nil {
		fmt.Fprintln(w.Out, l)
	}
	w.mu.Lock()
	if e["ev"] == "deal" && len(w.hand) > 0 {
		w.hand, w.sent = nil, 0 // a hand that never settled (cut off): begin again
	}
	w.hand = append(w.hand, l)
	w.mu.Unlock()
	if e["ev"] == "settle" {
		w.flush(true)
	}
}

func (w *Watcher) flush(settled bool) {
	if w.Mail == nil {
		return
	}
	w.mu.Lock()
	var subject, body string
	switch {
	case settled:
		w.hands++
		subject = fmt.Sprintf("南宁麻将 第%d局 结束", w.hands)
		body = strings.Join(w.hand, "\n") + "\n"
		w.hand, w.sent = nil, 0
	case w.sent < len(w.hand):
		subject = fmt.Sprintf("南宁麻将 第%d局 进行中", w.hands+1)
		body = strings.Join(w.hand[w.sent:], "\n") + "\n"
		w.sent = len(w.hand)
	}
	w.mu.Unlock()
	if subject == "" {
		return
	}
	w.mailers.Add(1)
	go func() { // reading never waits on the mail server
		defer w.mailers.Done()
		if err := w.Mail(subject, body); err != nil {
			log.Printf("[nnmj] mail %q: %v", subject, err)
		}
	}()
}

// Tap runs fiddler_tap (path, args) and gives its stdout to fn; when it exits it is started again
// after a pause, until ctx ends.  Its stderr goes to the log.
func Tap(ctx context.Context, path string, args []string, fn func(io.Reader) error) {
	for ctx.Err() == nil {
		cmd := exec.CommandContext(ctx, path, args...)
		out, err := cmd.StdoutPipe()
		if err == nil {
			cmd.Stderr = log.Writer()
			err = cmd.Start()
		}
		if err == nil {
			if ferr := fn(out); ferr != nil {
				log.Printf("[nnmj] reading %s: %v", path, ferr)
			}
			err = cmd.Wait()
		}
		log.Printf("[nnmj] %s ended: %v; starting it again in 5s", path, err)
		select {
		case <-ctx.Done():
		case <-time.After(5 * time.Second):
		}
	}
}
