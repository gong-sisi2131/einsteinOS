package fiddler

import (
	"encoding/binary"
	"errors"
)

// WSFrame is an RFC 6455 frame, payload unmasked.
type WSFrame struct {
	Fin     bool
	Opcode  byte
	Payload []byte
}

// DecodeFrame reads one whole frame as Fiddler records it (header, mask, payload).
func DecodeFrame(raw []byte) (WSFrame, error) {
	if len(raw) < 2 {
		return WSFrame{}, errors.New("websocket: frame shorter than its header")
	}
	n := uint64(raw[1] & 0x7f)
	i := 2
	switch n {
	case 126:
		if len(raw) < 4 {
			return WSFrame{}, errors.New("websocket: header cut short")
		}
		n, i = uint64(binary.BigEndian.Uint16(raw[2:4])), 4
	case 127:
		if len(raw) < 10 {
			return WSFrame{}, errors.New("websocket: header cut short")
		}
		n, i = binary.BigEndian.Uint64(raw[2:10]), 10
	}
	var key []byte
	if raw[1]&0x80 != 0 {
		if len(raw) < i+4 {
			return WSFrame{}, errors.New("websocket: mask cut short")
		}
		key, i = raw[i:i+4], i+4
	}
	if uint64(len(raw)-i) < n {
		return WSFrame{}, errors.New("websocket: payload cut short")
	}
	p := append([]byte(nil), raw[i:i+int(n)]...)
	for j := range p {
		if key != nil {
			p[j] ^= key[j&3]
		}
	}
	return WSFrame{Fin: raw[0]&0x80 != 0, Opcode: raw[0] & 0x0f, Payload: p}, nil
}

// Assembler joins a data frame and its continuations into one message, per direction; a control
// frame (close, ping, pong) is a message of its own.
type Assembler struct {
	open map[bool]*partial
}

type partial struct {
	op   byte
	data []byte
}

// Feed returns the message a frame completes, with its opcode; ok false while one is still open.
func (a *Assembler) Feed(outbound bool, f WSFrame) (op byte, msg []byte, ok bool, err error) {
	if f.Opcode >= 0x8 {
		return f.Opcode, f.Payload, true, nil
	}
	if a.open == nil {
		a.open = map[bool]*partial{}
	}
	if f.Opcode != 0 {
		if a.open[outbound] != nil {
			return 0, nil, false, errors.New("websocket: a new message began before the last was finished")
		}
		a.open[outbound] = &partial{op: f.Opcode, data: f.Payload}
	} else {
		p := a.open[outbound]
		if p == nil {
			return 0, nil, false, errors.New("websocket: a continuation with nothing to continue")
		}
		p.data = append(p.data, f.Payload...)
	}
	if !f.Fin {
		return 0, nil, false, nil
	}
	p := a.open[outbound]
	delete(a.open, outbound)
	return p.op, p.data, true, nil
}

// Idle: no message half-assembled, in either direction — a state that can be set down and taken up
// again with a new assembler (nnmj Table.Save).
func (a *Assembler) Idle() bool {
	for _, p := range a.open {
		if p != nil {
			return false
		}
	}
	return true
}
