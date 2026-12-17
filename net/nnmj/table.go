package nnmj

import (
	"bytes"
	"fmt"

	"google.golang.org/adk/v2/net/fiddler"
)

// GameHost is in the request line of the game socket.
var GameHost = []byte("jiaxiangxm.com")

type conn struct {
	capture string
	sid     int32
}

// Table follows the game sockets in a stream of fiddler records and gives each message of a hand
// as an event.  Frames of a socket whose session has not arrived yet (the two topics are not
// ordered against each other) wait for it; a frame sent twice is passed over.
type Table struct {
	game    map[conn]bool             // known sessions: a game socket or not
	pending map[conn][]*fiddler.Frame // frames before their session
	seen    map[conn]map[int32]bool   // frame ids taken
	asm     map[conn]*fiddler.Assembler
	Errors  []error // messages that did not decode (the stream goes on)
}

func NewTable() *Table {
	return &Table{game: map[conn]bool{}, pending: map[conn][]*fiddler.Frame{}, seen: map[conn]map[int32]bool{},
		asm: map[conn]*fiddler.Assembler{}}
}

// MaxPending bounds the frames kept for a socket whose session has not come.
const MaxPending = 100000

// Feed takes one record (*fiddler.Session or *fiddler.Frame) and returns the events it completes.
func (t *Table) Feed(rec any) []Event {
	switch r := rec.(type) {
	case *fiddler.Session:
		c := conn{r.Capture, r.SID}
		if _, known := t.game[c]; known {
			return nil
		}
		line, _, _ := bytes.Cut(r.Request, []byte("\r\n"))
		t.game[c] = r.WebSocket && bytes.Contains(line, GameHost)
		var out []Event
		for _, f := range t.pending[c] {
			out = append(out, t.frame(c, f)...)
		}
		delete(t.pending, c)
		return out
	case *fiddler.Frame:
		c := conn{r.Capture, r.SID}
		g, known := t.game[c]
		if !known {
			if len(t.pending[c]) < MaxPending {
				t.pending[c] = append(t.pending[c], r)
			}
			return nil
		}
		if g {
			return t.frame(c, r)
		}
	}
	return nil
}

func (t *Table) frame(c conn, f *fiddler.Frame) []Event {
	if t.seen[c] == nil {
		t.seen[c] = map[int32]bool{}
	}
	if t.seen[c][f.ID] {
		return nil
	}
	t.seen[c][f.ID] = true
	wf, err := fiddler.DecodeFrame(f.Raw)
	if err != nil {
		t.Errors = append(t.Errors, fmt.Errorf("sid %d id %d: %w", f.SID, f.ID, err))
		return nil
	}
	a := t.asm[c]
	if a == nil {
		a = &fiddler.Assembler{}
		t.asm[c] = a
	}
	op, msg, ok, err := a.Feed(f.Outbound, wf)
	if err != nil {
		t.Errors = append(t.Errors, fmt.Errorf("sid %d id %d: %w", f.SID, f.ID, err))
		return nil
	}
	if !ok || op != 2 {
		return nil
	}
	env, err := Open(msg)
	if err != nil {
		t.Errors = append(t.Errors, fmt.Errorf("sid %d id %d: %w", f.SID, f.ID, err))
		return nil
	}
	if env.Cmd == Heartbeat || env.Flags&FlagEncrypted != 0 {
		return nil
	}
	e, err := Decode(env.Cmd, env.Body, f.Outbound)
	if err != nil {
		t.Errors = append(t.Errors, fmt.Errorf("sid %d id %d: %w", f.SID, f.ID, err))
		return nil
	}
	if e == nil {
		return nil
	}
	e["sid"], e["id"], e["at"] = int(f.SID), int(f.ID), f.Header("DoneRead")
	return []Event{e}
}
