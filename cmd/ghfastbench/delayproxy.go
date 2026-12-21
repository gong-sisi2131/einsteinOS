package main

import (
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"time"
)

// delayProxy is a SOCKS5 proxy (no authentication) that holds every chunk in each direction for
// oneWay before it passes it on, and answers a connect after 2*oneWay: a link of RTT 2*oneWay
// + 2*oneWay for the dial, as SSR to a far exit is.  For measuring, not for use.
func delayProxy(oneWay time.Duration) (addr string, stop func(), err error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", nil, err
	}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go socksConn(c, oneWay)
		}
	}()
	return ln.Addr().String(), func() { ln.Close() }, nil
}

func socksConn(c net.Conn, d time.Duration) {
	defer c.Close()
	hdr := make([]byte, 2)
	if _, err := io.ReadFull(c, hdr); err != nil || hdr[0] != 5 {
		return
	}
	if _, err := io.CopyN(io.Discard, c, int64(hdr[1])); err != nil {
		return
	}
	c.Write([]byte{5, 0})
	req := make([]byte, 4)
	if _, err := io.ReadFull(c, req); err != nil || req[1] != 1 {
		return
	}
	var host string
	switch req[3] {
	case 1:
		b := make([]byte, 4)
		io.ReadFull(c, b)
		host = net.IP(b).String()
	case 3:
		l := make([]byte, 1)
		io.ReadFull(c, l)
		b := make([]byte, l[0])
		io.ReadFull(c, b)
		host = string(b)
	case 4:
		b := make([]byte, 16)
		io.ReadFull(c, b)
		host = net.IP(b).String()
	default:
		return
	}
	pb := make([]byte, 2)
	io.ReadFull(c, pb)
	target := net.JoinHostPort(host, fmt.Sprint(binary.BigEndian.Uint16(pb)))
	up, err := net.DialTimeout("tcp", target, 15*time.Second)
	time.Sleep(2 * d) // the proxy's own dial to the far side
	if err != nil {
		c.Write([]byte{5, 5, 0, 1, 0, 0, 0, 0, 0, 0})
		return
	}
	defer up.Close()
	c.Write([]byte{5, 0, 0, 1, 0, 0, 0, 0, 0, 0})
	done := make(chan struct{}, 2)
	go func() { pump(up, c, d); done <- struct{}{} }()
	go func() { pump(c, up, d); done <- struct{}{} }()
	<-done
}

type chunk struct {
	b  []byte
	at time.Time
}

func pump(dst, src net.Conn, d time.Duration) {
	q := make(chan chunk, 4096)
	go func() {
		defer close(q)
		buf := make([]byte, 32<<10)
		for {
			n, err := src.Read(buf)
			if n > 0 {
				q <- chunk{append([]byte(nil), buf[:n]...), time.Now().Add(d)}
			}
			if err != nil {
				return
			}
		}
	}()
	for ch := range q {
		if w := time.Until(ch.at); w > 0 {
			time.Sleep(w)
		}
		if _, err := dst.Write(ch.b); err != nil {
			return
		}
	}
	if tc, ok := dst.(*net.TCPConn); ok {
		tc.CloseWrite()
	}
}
