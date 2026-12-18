package fiddler

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func segment(t *testing.T, path string, ws string) {
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for name, d := range map[string]string{
		"raw/001_c.txt": "GET wss://dif2009.jiaxiangxm.com/x HTTP/1.1\r\n\r\n",
		"raw/001_s.txt": "HTTP/1.1 101 Switching Protocols\r\n\r\n",
		"raw/001_m.xml": `<Session SID="79"></Session>`,
		"raw/001_w.txt": ws,
	} {
		w, _ := z.Create(name)
		w.Write([]byte(d))
	}
	z.Close()
	if err := os.WriteFile(path, b.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

// Each segment holds only the frames since the one before; read in their order they are the
// session's frames from the first.
func TestReadSegmentsGivesTheFramesOfAllSegmentsInOrder(t *testing.T) {
	dir := t.TempDir()
	segment(t, filepath.Join(dir, "seg000002.saz"), "\r\nResponse-Length: 2\r\nID: 2\r\n\r\nbb\r\n")
	segment(t, filepath.Join(dir, "seg000001.saz"), "\r\nResponse-Length: 2\r\nID: 1\r\n\r\naa\r\n")
	recs, n, err := ReadSegments(dir, "cap")
	if err != nil {
		t.Fatal(err)
	}
	var ids []int32
	for _, r := range recs {
		if f, ok := r.(*Frame); ok {
			ids = append(ids, f.ID)
		}
	}
	if n != 2 || len(ids) != 2 || ids[0] != 1 || ids[1] != 2 {
		t.Fatalf("segments %d, frames %v", n, ids)
	}
}

// Segments in groups (<dir>/<group>/seg<N>.saz), as the sender writes them, beside flat ones, are read
// in the order of their numbers.
func TestReadSegmentsReadsGroupsInTheOrderOfTheirNumbers(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "s0001"), 0o755)
	segment(t, filepath.Join(dir, "seg000099.saz"), "\r\nResponse-Length: 2\r\nID: 1\r\n\r\naa\r\n")
	segment(t, filepath.Join(dir, "s0001", "seg000100.saz"), "\r\nResponse-Length: 2\r\nID: 2\r\n\r\nbb\r\n")
	segment(t, filepath.Join(dir, "s0001", "seg000150.saz"), "\r\nResponse-Length: 2\r\nID: 3\r\n\r\ncc\r\n")
	recs, n, err := ReadSegments(dir, "cap")
	if err != nil {
		t.Fatal(err)
	}
	var ids []int32
	for _, r := range recs {
		if f, ok := r.(*Frame); ok {
			ids = append(ids, f.ID)
		}
	}
	if n != 3 || len(ids) != 3 || ids[0] != 1 || ids[1] != 2 || ids[2] != 3 {
		t.Fatalf("segments %d, frames %v", n, ids)
	}
}
