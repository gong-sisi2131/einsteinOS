// Package nnmj decodes 南宁麻将 as the jiaxiangxm game socket carries it (fiddler_dds
// docs/nnmj_protocol.md, read from one capture): the envelope every message is in, and one event
// for each message a hand is made of — deal, draw, discard, claim, meld, settlement.  Check replays
// a hand from its events and holds it to the settlement.
//
// An event is a map with the keys tools/nnmj.py gives, so the two decoders are held to the same
// expected output (testdata/1215_majiang.events.jsonl).
package nnmj

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"io"
)

// Event is one decoded message: "ev" names it; the rest as the protocol gives.
type Event map[string]any

// Tiles: 0x01-0x09, 0x11-0x19, 0x21-0x29 three suits, 0x31-0x37 honours (the 34 codes the client's
// card_<n>.mp3 are named by); 0xff a tile this player is not shown.  Which suit is 万/条/筒 and the
// honours' order is the usual convention, not read from a capture.
var suit = map[byte]string{0: "m", 1: "s", 2: "p"}
var honor = map[byte]string{0x31: "E", 0x32: "S", 0x33: "W", 0x34: "N", 0x35: "C", 0x36: "F", 0x37: "P"}

const Hidden = 0xff

func TileName(t byte) string {
	if t == Hidden {
		return "?"
	}
	if h, ok := honor[t]; ok {
		return h
	}
	if s, ok := suit[t>>4]; ok && t&0xf >= 1 && t&0xf <= 9 {
		return fmt.Sprintf("%d%s", t&0xf, s)
	}
	return fmt.Sprintf("#%02x", t)
}

// Envelope: [0:2] u16 length of the whole message, [2:4] u16 command, [4] key index, [5] flags
// (0x40; 0x08 zlib body; 0x02 encrypted body; 0x80 routed), [6] 0, [7] header length (8 or 24).
type Envelope struct {
	Cmd    uint16
	Flags  byte
	Header []byte
	Body   []byte
}

const (
	FlagZlib      = 0x08
	FlagEncrypted = 0x02
	Heartbeat     = 0xffff
)

func Open(msg []byte) (Envelope, error) {
	if len(msg) < 8 {
		return Envelope{}, fmt.Errorf("nnmj: %d bytes, shorter than the envelope", len(msg))
	}
	if n := int(binary.LittleEndian.Uint16(msg)); n != len(msg) {
		return Envelope{}, fmt.Errorf("nnmj: envelope says %d bytes, message has %d", n, len(msg))
	}
	hl := int(msg[7])
	if hl < 8 || hl > len(msg) {
		return Envelope{}, fmt.Errorf("nnmj: header length %d", hl)
	}
	e := Envelope{Cmd: binary.LittleEndian.Uint16(msg[2:]), Flags: msg[5], Header: msg[:hl], Body: msg[hl:]}
	if e.Flags&FlagZlib != 0 {
		z, err := zlib.NewReader(bytes.NewReader(e.Body))
		if err != nil {
			return e, fmt.Errorf("nnmj: cmd %d: %w", e.Cmd, err)
		}
		b, err := io.ReadAll(z)
		if err != nil {
			return e, fmt.Errorf("nnmj: cmd %d: %w", e.Cmd, err)
		}
		e.Body = b
	}
	return e, nil
}

var meldKind = map[byte]string{0x1e: "pong"}

func kindName(k byte) string {
	if s, ok := meldKind[k]; ok {
		return s
	}
	return fmt.Sprintf("#%02x", k)
}

func hand(b []byte) []any {
	out := []any{}
	for _, t := range b {
		if t != 0 {
			out = append(out, TileName(t))
		}
	}
	return out
}

func u16(b []byte, i int) int { return int(binary.LittleEndian.Uint16(b[i:])) }

// meld (21 bytes): u8 kind, 7 x 0, u16 from seat, u16 tile, 3 tiles as laid out (0xff: the taken one)
func meld(m []byte) Event {
	return Event{"kind": kindName(m[0]), "from": u16(m, 8), "tile": TileName(m[10]),
		"shape": []any{TileName(m[12]), TileName(m[13]), TileName(m[14])}}
}

func need(b []byte, n int, cmd uint16) error {
	if len(b) < n {
		return fmt.Errorf("nnmj: cmd %d: body of %d bytes, %d needed", cmd, len(b), n)
	}
	return nil
}

// Decode turns one message of a hand into its event; nil for a message that is not part of one.
func Decode(cmd uint16, b []byte, outbound bool) (Event, error) {
	if outbound {
		switch cmd {
		case 37: // my discard: u16 seq of my draw, tile, 0
			if err := need(b, 3, cmd); err != nil {
				return nil, err
			}
			return Event{"ev": "my_discard", "seq": u16(b, 0), "tile": TileName(b[2])}, nil
		case 39: // my answer to an offer: u16 seq, u16 kind, u8 1
			if err := need(b, 5, cmd); err != nil {
				return nil, err
			}
			return Event{"ev": "my_claim", "seq": u16(b, 0), "kind": kindName(byte(u16(b, 2))), "take": int(b[4])}, nil
		case 7:
			if err := need(b, 2, cmd); err != nil {
				return nil, err
			}
			return Event{"ev": "sync_ack", "n": u16(b, 0)}, nil
		case 32, 500:
			return Event{"ev": "ready", "cmd": int(cmd)}, nil
		}
		return nil, nil
	}
	switch cmd {
	case 33:
		if err := need(b, 2, cmd); err != nil {
			return nil, err
		}
		return Event{"ev": "seat_assigned", "seat": u16(b, 0)}, nil
	case 4250:
		return Event{"ev": "game_start"}, nil
	case 34: // deal: u32, 14-byte hand slot
		if err := need(b, 18, cmd); err != nil {
			return nil, err
		}
		return Event{"ev": "deal", "hand": hand(b[4:18])}, nil
	case 36: // draw: u16 seq, u8 seat, 0, tile, options
		if err := need(b, 5, cmd); err != nil {
			return nil, err
		}
		return Event{"ev": "draw", "seq": u16(b, 0), "seat": int(b[2]), "tile": TileName(b[4]), "options": hex.EncodeToString(b[5:])}, nil
	case 38: // discard: u16 seq, u8 seat, 0, tile, 0, u8 n, n x 5-byte offer
		if err := need(b, 7, cmd); err != nil {
			return nil, err
		}
		n := int(b[6])
		if err := need(b, 7+5*n, cmd); err != nil {
			return nil, err
		}
		offers := []any{}
		for i := 0; i < n; i++ {
			o := b[7+5*i : 12+5*i]
			offers = append(offers, Event{"kind": kindName(o[0]), "raw": hex.EncodeToString(o)})
		}
		return Event{"ev": "discard", "seq": u16(b, 0), "seat": int(b[2]), "tile": TileName(b[4]), "offers": offers}, nil
	case 40: // claim made: u16 seq, u8 seat, u8, 4 bytes, u8 meld index, meld
		if err := need(b, 30, cmd); err != nil {
			return nil, err
		}
		e := meld(b[9:30])
		e["ev"], e["seq"], e["seat"], e["index"] = "meld", u16(b, 0), int(b[2]), int(b[8])
		return e, nil
	case 62:
		return Event{"ev": "turn_end"}, nil
	case 6:
		if err := need(b, 2, cmd); err != nil {
			return nil, err
		}
		return Event{"ev": "sync", "n": u16(b, 0)}, nil
	case 8:
		if err := need(b, 4, cmd); err != nil {
			return nil, err
		}
		return Event{"ev": "sync_state", "seats": []any{int(b[0]), int(b[1]), int(b[2]), int(b[3])}}, nil
	case 35:
		return settle(b)
	case 4104:
		return Event{"ev": "player_left"}, nil
	case 31:
		return Event{"ev": "table_closed"}, nil
	}
	return nil, nil
}

func settle(b []byte) (Event, error) {
	if err := need(b, 629, 35); err != nil {
		return nil, err
	}
	var delta, base, half, hands, melds []any
	for s := 0; s < 4; s++ {
		delta = append(delta, int64(binary.LittleEndian.Uint64(b[8*s:])))
		base = append(base, int64(int32(binary.LittleEndian.Uint32(b[65+8*s:]))))
		half = append(half, int64(int32(binary.LittleEndian.Uint32(b[597+8*s:]))))
		hands = append(hands, hand(b[120+14*s:134+14*s]))
		ms := []any{}
		for k := 0; k < 4; k++ {
			m := b[176+84*s+21*k : 197+84*s+21*k]
			if m[0] != 0 {
				ms = append(ms, meld(m))
			}
		}
		melds = append(melds, ms)
	}
	n := int(b[523])
	if err := need(b, 557+n, 35); err != nil {
		return nil, err
	}
	return Event{"ev": "settle", "delta": delta, "base": base, "half": half, "hands": hands, "melds": melds,
		"extra_tiles": hand(b[557 : 557+n]), "flags": hex.EncodeToString(b[112:120])}, nil
}
