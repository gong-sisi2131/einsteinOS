package nnmj

import (
	"bytes"
	"fmt"

	"google.golang.org/adk/v2/net/fiddler"
)

// GameHosts: one of them is in the request line of the game socket — the game reconnects to the
// other domain: 12/29 12:09:47 PC1's network came back and the hand's socket 1007 on
// dif2009.jiaxiangxm.com, closed, went on as 1105 on dif2009.jiaxianggame.com, the same path and the
// same messages to its settlement at 12:12:00.
var GameHosts = [][]byte{[]byte("jiaxiangxm.com"), []byte("jiaxianggame.com")}

// gameLine: the request line names one of GameHosts.
func gameLine(line []byte) bool {
	for _, h := range GameHosts {
		if bytes.Contains(line, h) {
			return true
		}
	}
	return false
}

type conn struct {
	capture string
	sid     int32
}

// Table follows the game sockets in a stream of fiddler records and gives each message of a hand
// as an event, as soon as its frame comes.  A socket is the game's when its session's request line
// names one of GameHosts.  The bridge writes a WebSocket's session at its handshake (and again once Fiddler
// finishes it at the close), so it comes with the socket's first frames; the two topics are not
// ordered against each other, so a frame that comes before its session waits for it.  A frame sent
// twice is passed over.
type Table struct {
	game    map[conn]bool // known sessions: the game's socket or not
	pending map[conn][]*fiddler.Frame
	seen    map[conn]map[int32]bool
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
			return nil // the same session again (finished, or sent twice)
		}
		line, _, _ := bytes.Cut(r.Request, []byte("\r\n"))
		t.game[c] = r.WebSocket && gameLine(line)
		var out []Event
		if t.game[c] {
			for _, f := range t.pending[c] {
				out = append(out, t.frame(c, f)...)
			}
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

// TableSave is a table set down at a segment's end, to be taken up again (RestoreTable): the
// sessions known and whether each is the game's socket, the frames waiting for their session, and the
// frame ids seen — no message half-assembled (Table.Save).  The decoder keeps it between reads, so
// a read follows only the segments after the last one read: 12/31 a capture of 12000 segments was
// followed from its first at every read, 7-10 s a read; the person, 12/31: 预热阶段已经给了充足的时间了。后续continue就可以了.
type TableSave struct {
	Game    []ConnGame
	Pending []ConnFrames
	Seen    []ConnSeen
}

// ConnGame: a session and whether it is the game's socket.
type ConnGame struct {
	Capture string
	SID     int32
	Game    bool
}

// ConnFrames: a session's frames waiting for it.
type ConnFrames struct {
	Capture string
	SID     int32
	Frames  []*fiddler.Frame
}

// ConnSeen: a session's frame ids seen.
type ConnSeen struct {
	Capture string
	SID     int32
	IDs     []int32
}

// Save sets the table down; false while a message is half-assembled (it is not set down then).
func (t *Table) Save() (TableSave, bool) {
	for _, a := range t.asm {
		if a != nil && !a.Idle() {
			return TableSave{}, false
		}
	}
	var s TableSave
	for c, g := range t.game {
		s.Game = append(s.Game, ConnGame{c.capture, c.sid, g})
	}
	for c, fs := range t.pending {
		if len(fs) > 0 {
			s.Pending = append(s.Pending, ConnFrames{c.capture, c.sid, fs})
		}
	}
	for c, ids := range t.seen {
		cs := ConnSeen{Capture: c.capture, SID: c.sid}
		for id := range ids {
			cs.IDs = append(cs.IDs, id)
		}
		s.Seen = append(s.Seen, cs)
	}
	return s, true
}

// RestoreTable takes a table up again as it was set down.
func RestoreTable(s TableSave) *Table {
	t := NewTable()
	for _, g := range s.Game {
		t.game[conn{g.Capture, g.SID}] = g.Game
	}
	for _, p := range s.Pending {
		t.pending[conn{p.Capture, p.SID}] = p.Frames
	}
	for _, cs := range s.Seen {
		m := map[int32]bool{}
		for _, id := range cs.IDs {
			m[id] = true
		}
		t.seen[conn{cs.Capture, cs.SID}] = m
	}
	return t
}
