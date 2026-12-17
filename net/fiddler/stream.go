// Package fiddler reads what Fiddler captured as it arrives on the fiddler_dds topics
// (gong-sisi2131/einsteinOS, branch fiddler_dds): fiddler_tap, one more DDS reader beside the
// recorder and the analyzer, writes each sample to its stdout as a record, and this package reads
// those records, joins each WebSocket's frames into messages and hands them on.
//
// Record (little-endian, as fiddler_dds/include/fiddler_dds/wire.hpp):
//
//	u32 length of the rest, u8 kind, fields
//	'S' u64 seq, str capture, i32 sid, u8 websocket, bytes request, bytes response, bytes meta
//	'W' u64 seq, str capture, i32 sid, i32 id, u8 outbound, u32 n, n x (str, str), bytes frame
//	str / bytes = u32 length, then the bytes
package fiddler

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

// Session is one HTTP session as Fiddler saved it (fiddler/session).
type Session struct {
	Capture   string
	SID       int32
	WebSocket bool
	Request   []byte
	Response  []byte
	Meta      []byte
}

// Frame is one WebSocket frame as on the wire, with Fiddler's headers for it (fiddler/ws).
type Frame struct {
	Capture  string
	SID      int32
	ID       int32
	Outbound bool // client -> server
	Headers  [][2]string
	Raw      []byte
}

// Header returns the value of one of Fiddler's headers ("DoneRead", ...), or "".
func (f *Frame) Header(name string) string {
	for _, h := range f.Headers {
		if h[0] == name {
			return h[1]
		}
	}
	return ""
}

// MaxRecord bounds one record; a length past it means the stream is out of step.
const MaxRecord = 256 << 20

// Reader reads records from a stream such as fiddler_tap's stdout.
type Reader struct {
	r *bufio.Reader
}

func NewReader(r io.Reader) *Reader { return &Reader{r: bufio.NewReaderSize(r, 1<<16)} }

// Next returns a *Session or a *Frame; io.EOF at the end of the stream.
func (rd *Reader) Next() (any, error) {
	var n4 [4]byte
	if _, err := io.ReadFull(rd.r, n4[:]); err != nil {
		return nil, err
	}
	n := binary.LittleEndian.Uint32(n4[:])
	if n == 0 || n > MaxRecord {
		return nil, fmt.Errorf("fiddler: a record of %d bytes: the stream is out of step", n)
	}
	buf := make([]byte, n)
	if _, err := io.ReadFull(rd.r, buf); err != nil {
		if err == io.EOF {
			err = io.ErrUnexpectedEOF
		}
		return nil, err
	}
	return parse(buf)
}

type cursor struct {
	b   []byte
	err error
}

func (c *cursor) take(n int) []byte {
	if c.err != nil {
		return nil
	}
	if n < 0 || n > len(c.b) {
		c.err = errors.New("fiddler: record cut short")
		return nil
	}
	v := c.b[:n]
	c.b = c.b[n:]
	return v
}
func (c *cursor) u8() byte {
	if v := c.take(1); v != nil {
		return v[0]
	}
	return 0
}
func (c *cursor) u32() uint32 {
	if v := c.take(4); v != nil {
		return binary.LittleEndian.Uint32(v)
	}
	return 0
}
func (c *cursor) bytes() []byte {
	n := c.u32()
	v := c.take(int(n))
	return append([]byte(nil), v...)
}
func (c *cursor) str() string { return string(c.bytes()) }

func parse(b []byte) (any, error) {
	c := &cursor{b: b[1:]}
	switch b[0] {
	case 'S':
		c.take(8)
		s := &Session{Capture: c.str(), SID: int32(c.u32()), WebSocket: c.u8() != 0}
		s.Request, s.Response, s.Meta = c.bytes(), c.bytes(), c.bytes()
		return s, c.done()
	case 'W':
		c.take(8)
		f := &Frame{Capture: c.str(), SID: int32(c.u32()), ID: int32(c.u32()), Outbound: c.u8() != 0}
		k := c.u32()
		if k > 64 {
			return nil, errors.New("fiddler: a frame record claims too many headers")
		}
		for i := uint32(0); i < k && c.err == nil; i++ {
			f.Headers = append(f.Headers, [2]string{c.str(), c.str()})
		}
		f.Raw = c.bytes()
		return f, c.done()
	}
	return nil, fmt.Errorf("fiddler: unknown record kind %q", b[0])
}

func (c *cursor) done() error {
	if c.err == nil && len(c.b) != 0 {
		return errors.New("fiddler: record has bytes past its fields")
	}
	return c.err
}
