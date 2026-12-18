package fiddler

import (
	"archive/zip"
	"bytes"
	"fmt"
	"io"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// sazSID: the session's own id in its _m.xml — a segment numbers its files from 001 again, so the
// file number is not the session (fiddler_dds ceb27fe)
var sazSID = regexp.MustCompile(`<Session SID="(\d+)"`)

// ReadSaz reads one .saz — a whole capture, or one of the segments fiddler_dds seals at 5 Hz, which
// holds only what changed since the last — as the records fiddler_tap gives: each *Session, then
// the *Frame of its _w.txt in their order.  Records of a session seen in an earlier segment come
// again; the reader of the records (nnmj.Table) passes over a frame it has had.
func ReadSaz(r io.ReaderAt, size int64, capture string) ([]any, error) {
	z, err := zip.NewReader(r, size)
	if err != nil {
		return nil, err
	}
	files := map[string][]byte{}
	var nums []string
	for _, f := range z.File {
		name := strings.TrimPrefix(f.Name, "raw/")
		if name == f.Name || len(name) < 7 {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return nil, err
		}
		b, err := io.ReadAll(rc)
		rc.Close()
		if err != nil {
			return nil, fmt.Errorf("%s: %w", f.Name, err)
		}
		files[name] = b
		if strings.HasSuffix(name, "_m.xml") {
			nums = append(nums, strings.TrimSuffix(name, "_m.xml"))
		}
	}
	sort.Strings(nums)
	var out []any
	for _, n := range nums {
		m := sazSID.FindSubmatch(files[n+"_m.xml"])
		if m == nil {
			return nil, fmt.Errorf("raw/%s_m.xml: no SID", n)
		}
		sid, _ := strconv.Atoi(string(m[1]))
		resp := files[n+"_s.txt"]
		w, hasW := files[n+"_w.txt"]
		out = append(out, &Session{Capture: capture, SID: int32(sid), WebSocket: hasW || bytes.HasPrefix(resp, []byte("HTTP/1.1 101")),
			Request: files[n+"_c.txt"], Response: resp, Meta: files[n+"_m.xml"]})
		frames, err := ParseWS(w)
		if err != nil {
			return nil, fmt.Errorf("raw/%s_w.txt: %w", n, err)
		}
		for _, f := range frames {
			f.Capture, f.SID = capture, int32(sid)
			out = append(out, f)
		}
	}
	return out, nil
}

// ParseWS reads a session's _w.txt, the WebSocket messages Fiddler saved, as fiddler_dds's
// parse_ws_file does: CRLF, then for each "Request-Length: n" (client to server) or
// "Response-Length: n" its headers, a blank line, n bytes of the frame as on the wire, CRLF.
func ParseWS(d []byte) ([]*Frame, error) {
	var out []*Frame
	if len(d) == 0 {
		return nil, nil
	}
	if !bytes.HasPrefix(d, []byte("\r\n")) {
		return nil, fmt.Errorf("does not start with CRLF")
	}
	for i := 2; i < len(d); {
		end := bytes.Index(d[i:], []byte("\r\n\r\n"))
		if end < 0 {
			return nil, fmt.Errorf("headers not ended at %d", i)
		}
		lines := strings.Split(string(d[i:i+end]), "\r\n")
		k, v, ok := strings.Cut(lines[0], ": ")
		if !ok || (k != "Request-Length" && k != "Response-Length") {
			return nil, fmt.Errorf("unknown message kind %q", lines[0])
		}
		n, err := strconv.Atoi(v)
		if err != nil {
			return nil, fmt.Errorf("length %q", v)
		}
		f := &Frame{ID: int32(len(out) + 1), Outbound: k == "Request-Length"}
		for _, l := range lines[1:] {
			hk, hv, ok := strings.Cut(l, ": ")
			if !ok {
				return nil, fmt.Errorf("a header without ': ': %q", l)
			}
			f.Headers = append(f.Headers, [2]string{hk, hv})
			if hk == "ID" {
				id, err := strconv.Atoi(hv)
				if err != nil {
					return nil, fmt.Errorf("ID %q", hv)
				}
				f.ID = int32(id)
			}
		}
		i += end + 4
		if i+n+2 > len(d) || !bytes.Equal(d[i+n:i+n+2], []byte("\r\n")) {
			return nil, fmt.Errorf("message %d cut short", f.ID)
		}
		f.Raw = append([]byte(nil), d[i:i+n]...)
		out = append(out, f)
		i += n + 2
	}
	return out, nil
}
