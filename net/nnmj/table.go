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
// as an event, as soon as its frame comes.  A socket is the game's when its session's request line
// names GameHost; until that session is on the topic — the bridge writes a session once Fiddler
// has finished it, and Fiddler finishes a WebSocket's session when the socket closes (12/17: the
// game socket's ClientDoneResponse is 12:35:32, three minutes after its handshake) — a socket whose
// first binary message opens as the game's envelope is taken for the game's.  A session that comes
// later and names another host stops it.  A frame sent twice is passed over.
type Table struct {
	game   map[conn]bool // decided: the game's socket or not
	byHost map[conn]bool // decided by its session (not by the envelope)
	seen   map[conn]map[int32]bool
	asm    map[conn]*fiddler.Assembler
	Errors []error // messages that did not decode (the stream goes on)
}

func NewTable() *Table {
	return &Table{game: map[conn]bool{}, byHost: map[conn]bool{}, seen: map[conn]map[int32]bool{},
		asm: map[conn]*fiddler.Assembler{}}
}

// Feed takes one record (*fiddler.Session or *fiddler.Frame) and returns the events it completes.
func (t *Table) Feed(rec any) []Event {
	switch r := rec.(type) {
	case *fiddler.Session:
		c := conn{r.Capture, r.SID}
		line, _, _ := bytes.Cut(r.Request, []byte("\r\n"))
		t.game[c] = r.WebSocket && bytes.Contains(line, GameHost)
		t.byHost[c] = true
	case *fiddler.Frame:
		c := conn{r.Capture, r.SID}
		if g, known := t.game[c]; known && !g {
			return nil
		}
		return t.frame(c, r)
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
	if !ok || (op != 1 && op != 2) {
		return nil
	}
	env, err := Open(msg)
	if _, known := t.game[c]; !known { // no session yet: the first data message decides
		t.game[c] = op == 2 && err == nil && env.Flags&0x40 != 0
		if !t.game[c] {
			return nil
		}
	}
	if op != 2 {
		return nil
	}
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
