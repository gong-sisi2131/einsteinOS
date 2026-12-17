package kernel

// fdds: the Fiddler line, a device of the kernel.
//
// Fiddler on the capturing machine seals what it captured every 200 ms (5 Hz, fiddler_dds
// fdds_5hz.js); the bridge puts it on the DDS topics fiddler/session and fiddler/ws; fiddler_tap, a
// reader of those topics, writes them as records to its stdout.  That stdout is this device's line:
// a reader goroutine — the interrupt side — takes each record as it comes, decodes the game's
// messages (net/nnmj) and queues the events.  The bottom half runs on the kernel's own clock: a
// timer of HZ/FddsHz jiffies (200 ms at 5 Hz), armed again each time it fires, takes what queued
// since the last tick and hands it, as one frame, to every process that opened the device — each
// has an agent pipe (agent_pipe.go) and reads frames off it at its own pace, so a slow reader holds
// up neither the line nor the other readers.  A tick with nothing new sends nothing.
//
// fiddler_tap runs in a process group of its own, tracked (proc_registry.go): the signal handler
// that kills the kernel's isolated children kills it too.  It is started again when it exits.
//
// When a hand is settled, its lines and the replay check (nnmj.Check) are given to FddsDigest
// (claudeweb: a mail, net/mail) — once a hand, not at 5 Hz: a mailbox is not a line that takes five
// messages a second; with FddsReview a conversation reviews the hand first, within 10 s
// (fdds_conv.go).

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"

	"google.golang.org/adk/v2/include"
	"google.golang.org/adk/v2/net/fiddler"
	"google.golang.org/adk/v2/net/nnmj"
)

// FddsHz is the device's frame rate: Fiddler's sealing rate.
const FddsHz = 5

// FddsMailTicks: while a hand is played, what is new is given to FddsDigest every this many ticks
// (25: 5 s); 0 only when it is settled.
var FddsMailTicks uint64 = 25

// FddsFrame is what a reader of the device gets each tick that had something new.
type FddsFrame struct {
	Tick    uint64       `json:"tick"`    // the device's ticks since it was attached
	Jiffies int64        `json:"jiffies"` // the kernel clock when it was cut
	Events  []nnmj.Event `json:"events"`
}

type fddsDevice struct {
	mu       sync.Mutex
	attached bool
	table    *nnmj.Table
	queue    []nnmj.Event // since the last tick
	readers  map[int64]bool
	hand     []string     // the lines of the hand being played
	handEvs  []nnmj.Event // and its events, for the replay check
	mailed   int          // lines of the hand already given to FddsDigest
	tick     uint64
	frames   uint64
	events   uint64
	records  uint64
	hands    uint64
	tapRuns  uint64
	lastErr  string
	stopTick bool
}

var fdds = fddsDevice{readers: map[int64]bool{}}

// FddsDigest, when set, is given each settled hand: a subject and its lines.
var FddsDigest func(subject, body string) error

// FddsOpen opens the device: an agent pipe that gets every frame from now on.
func FddsOpen() int64 {
	id := CreateAgentPipe()
	fdds.mu.Lock()
	fdds.readers[id] = true
	fdds.mu.Unlock()
	return id
}

// FddsRead takes the next frame of a reader, waiting for one; false once the reader is closed.
func FddsRead(id int64) (FddsFrame, bool) {
	m, ok := AgentPipeRead(id)
	if !ok {
		return FddsFrame{}, false
	}
	var f FddsFrame
	if err := json.Unmarshal([]byte(m.Payload), &f); err != nil {
		return FddsFrame{}, false
	}
	return f, true
}

// FddsClose closes a reader.
func FddsClose(id int64) {
	fdds.mu.Lock()
	delete(fdds.readers, id)
	fdds.mu.Unlock()
	AgentPipeClose(id)
}

// FddsAttachReader makes r the device's line and arms the 5 Hz clock: the interrupt side reads
// records off r until it ends.  It returns when r ends.
func FddsAttachReader(r io.Reader) error {
	fdds.mu.Lock()
	if fdds.table == nil {
		fdds.table = nnmj.NewTable()
	}
	arm := !fdds.attached
	fdds.attached = true
	fdds.stopTick = false
	fdds.mu.Unlock()
	if arm {
		AddTimer(include.HZ/FddsHz, fddsTick)
	}
	rd := fiddler.NewReader(r)
	for {
		rec, err := rd.Next()
		if err != nil {
			if err == io.EOF {
				return nil
			}
			return err
		}
		evs := fddsTable().Feed(rec)
		fdds.mu.Lock()
		fdds.records++
		fdds.queue = append(fdds.queue, evs...)
		fdds.mu.Unlock()
	}
}

func fddsTable() *nnmj.Table {
	fdds.mu.Lock()
	defer fdds.mu.Unlock()
	return fdds.table
}

// the bottom half, on the kernel clock
func fddsTick() {
	fdds.mu.Lock()
	if fdds.stopTick {
		fdds.attached = false
		fdds.mu.Unlock()
		return
	}
	fdds.tick++
	evs := fdds.queue
	fdds.queue = nil
	var readers []int64
	for id := range fdds.readers {
		readers = append(readers, id)
	}
	var settled, progress []string
	var settledEvs []nnmj.Event
	for _, e := range evs {
		if e["ev"] == "deal" && len(fdds.handEvs) > 0 {
			fdds.hand, fdds.handEvs, fdds.mailed = nil, nil, 0 // a hand cut off before its settlement
		}
		if l := nnmj.Line(e); l != "" {
			fdds.hand = append(fdds.hand, l)
		}
		fdds.handEvs = append(fdds.handEvs, e)
		if e["ev"] == "settle" {
			fdds.hands++
			settled, settledEvs = fdds.hand, fdds.handEvs
			fdds.hand, fdds.handEvs, fdds.mailed = nil, nil, 0
		}
	}
	if settled == nil && FddsMailTicks > 0 && fdds.tick%FddsMailTicks == 0 && fdds.mailed < len(fdds.hand) {
		progress = append([]string(nil), fdds.hand[fdds.mailed:]...)
		fdds.mailed = len(fdds.hand)
	}
	n := fdds.hands
	if len(evs) > 0 {
		fdds.frames++
		fdds.events += uint64(len(evs))
	}
	tick := fdds.tick
	fdds.mu.Unlock()

	shadow := fddsShadowTake(evs, tick) // decisions start on this tick's frame (fdds_shadow.go)
	if len(evs) > 0 {
		f := FddsFrame{Tick: tick, Jiffies: int64(include.Jiffies), Events: evs}
		for _, id := range readers {
			AgentPipeWriteJSON(id, 0, 0, "fdds_frame", f)
		}
	}
	if progress != nil && FddsDigest != nil {
		subject := fmt.Sprintf("南宁麻将 第%d局 进行中 tick %d", n+1, tick)
		body := strings.Join(progress, "\n") + "\n"
		fddsMail(func() (string, string) { return subject, body })
	}
	if settled != nil && FddsDigest != nil {
		subject := fmt.Sprintf("南宁麻将 第%d局", n)
		fddsMail(func() (string, string) {
			return subject, fddsDigestBody(settled, nnmj.Check(settledEvs)) + fddsShadowBody(shadow)
		})
	}
	AddTimer(include.HZ/FddsHz, fddsTick)
}

// the digests go out one after another, in the order the clock cut them, off the clock's path
var (
	fddsMailQ    chan func() (string, string)
	fddsMailOnce sync.Once
)

func fddsMail(m func() (string, string)) {
	fddsMailOnce.Do(func() {
		fddsMailQ = make(chan func() (string, string), 1024)
		go func() {
			for m := range fddsMailQ {
				subject, body := m()
				if d := FddsDigest; d != nil {
					if err := d(subject, body); err != nil {
						log.Printf("[fdds] digest %q: %v", subject, err)
					}
				}
			}
		}()
	})
	select {
	case fddsMailQ <- m:
	default:
		log.Printf("[fdds] %d digests waiting: this one dropped", len(fddsMailQ))
	}
}

// FddsAttach runs fiddler_tap as the device's line, again whenever it exits, until ctx ends.
func FddsAttach(ctx context.Context, tap string, args ...string) {
	for ctx.Err() == nil {
		cmd := exec.Command(tap, args...)
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		cmd.Stderr = log.Writer()
		out, err := cmd.StdoutPipe()
		if err == nil {
			err = cmd.Start()
		}
		if err == nil {
			TrackProcessGroup(cmd.Process.Pid)
			fdds.mu.Lock()
			fdds.tapRuns++
			fdds.mu.Unlock()
			stop := context.AfterFunc(ctx, func() { syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM) })
			if rerr := FddsAttachReader(out); rerr != nil {
				log.Printf("[fdds] line: %v", rerr)
			}
			err = cmd.Wait()
			stop()
			UntrackProcessGroup(cmd.Process.Pid)
		}
		fdds.mu.Lock()
		fdds.lastErr = fmt.Sprint(err)
		fdds.mu.Unlock()
		log.Printf("[fdds] %s ended: %v; again in 5s", tap, err)
		select {
		case <-ctx.Done():
		case <-time.After(5 * time.Second):
		}
	}
}

// FddsStat is the device's state, one line.
func FddsStat() string {
	fdds.mu.Lock()
	defer fdds.mu.Unlock()
	errs := 0
	if fdds.table != nil {
		errs = len(fdds.table.Errors)
	}
	return fmt.Sprintf("fdds: %d Hz, tick %d; %d records, %d events in %d frames, %d hands settled, %d in this hand; "+
		"%d readers; tap started %d times, last end %q; %d messages that did not decode",
		FddsHz, fdds.tick, fdds.records, fdds.events, fdds.frames, fdds.hands, len(fdds.hand),
		len(fdds.readers), fdds.tapRuns, fdds.lastErr, errs)
}
