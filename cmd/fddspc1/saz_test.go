package main

import (
	"archive/zip"
	"bytes"
	"fmt"

	"google.golang.org/adk/v2/net/fiddler"
)

// sazOf: a segment as Fiddler's sealer writes one
func sazOf(sessions map[int32]*fiddler.Session, order []int32, frames []*fiddler.Frame) []byte {
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for i, sid := range order {
		s := sessions[sid]
		num := fmt.Sprintf("%03d", i+1)
		put := func(name string, d []byte) { w, _ := z.Create("raw/" + num + name); w.Write(d) }
		put("_c.txt", s.Request)
		put("_s.txt", s.Response)
		meta := s.Meta
		if !bytes.Contains(meta, []byte("<Session SID=")) {
			meta = []byte(fmt.Sprintf(`<Session SID="%d"></Session>`, sid))
		}
		put("_m.xml", meta)
		var w bytes.Buffer
		for _, f := range frames {
			if f.SID != sid {
				continue
			}
			if w.Len() == 0 {
				w.WriteString("\r\n")
			}
			kind := "Response-Length"
			if f.Outbound {
				kind = "Request-Length"
			}
			fmt.Fprintf(&w, "%s: %d\r\nID: %d\r\n", kind, len(f.Raw), f.ID)
			for _, h := range f.Headers {
				if h[0] != "ID" {
					fmt.Fprintf(&w, "%s: %s\r\n", h[0], h[1])
				}
			}
			w.WriteString("\r\n")
			w.Write(f.Raw)
			w.WriteString("\r\n")
		}
		if w.Len() > 0 || s.WebSocket {
			put("_w.txt", w.Bytes())
		}
	}
	z.Close()
	return b.Bytes()
}
