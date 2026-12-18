package fiddler

import (
	"archive/zip"
	"bytes"
	"testing"
)

// A segment as fiddler_dds seals it: files numbered from 001, the session's id in its _m.xml, its
// WebSocket messages in _w.txt — read as the records fiddler_tap gives.
func TestReadSazGivesTheSessionAndItsFrames(t *testing.T) {
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	put := func(name string, b []byte) {
		w, _ := z.Create(name)
		w.Write(b)
	}
	put("[Content_Types].xml", []byte("<x/>"))
	put("raw/001_c.txt", []byte("GET wss://dif2009.jiaxiangxm.com/g HTTP/1.1\r\n\r\n"))
	put("raw/001_s.txt", []byte("HTTP/1.1 101 Switching Protocols\r\n\r\n"))
	put("raw/001_m.xml", []byte(`<?xml version="1.0"?><Session SID="245" BitFlags="1"></Session>`))
	put("raw/001_w.txt", []byte("\r\nRequest-Length: 3\r\nID: 7\r\nDoneRead: t1\r\n\r\n\x82\x01A\r\n"+
		"Response-Length: 2\r\nID: 8\r\n\r\n\x82\x00\r\n"))
	z.Close()
	recs, err := ReadSaz(bytes.NewReader(buf.Bytes()), int64(buf.Len()), "cap")
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != 3 {
		t.Fatalf("%d records", len(recs))
	}
	s := recs[0].(*Session)
	if s.SID != 245 || !s.WebSocket || s.Capture != "cap" {
		t.Fatalf("session: %+v", s)
	}
	f1, f2 := recs[1].(*Frame), recs[2].(*Frame)
	if f1.ID != 7 || !f1.Outbound || f1.SID != 245 || !bytes.Equal(f1.Raw, []byte("\x82\x01A")) || f1.Header("DoneRead") != "t1" {
		t.Fatalf("frame 1: %+v", f1)
	}
	if f2.ID != 8 || f2.Outbound || len(f2.Raw) != 2 {
		t.Fatalf("frame 2: %+v", f2)
	}
	if _, err := ParseWS([]byte("\r\nRequest-Length: 9\r\n\r\nab\r\n")); err == nil {
		t.Fatalf("a message cut short was read")
	}
}
