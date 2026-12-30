package fddsanswers

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"
)

// The newest capture's segments go to the kernel in order — where Fiddler sealed them or in sent\
// where the sender moved them — each once, and again from the one the kernel says is due when it
// started again; a newer capture is sent from its first.
func TestTheSegmentsGoToTheKernelInOrder(t *testing.T) {
	var mu sync.Mutex
	var got []string
	next := map[string]int{}
	restartAt := 3
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		c, _ := r.URL.Query()["capture"]
		seq, _ := strconv.Atoi(r.URL.Query().Get("seq"))
		b, _ := io.ReadAll(r.Body)
		if next[c[0]] == 0 {
			next[c[0]] = 1
		}
		if seq == restartAt && restartAt > 0 { // the kernel restarted: it wants the capture from its first
			restartAt = 0
			next[c[0]] = 1
			w.WriteHeader(http.StatusConflict)
			fmt.Fprint(w, "next=1\n")
			return
		}
		if seq != next[c[0]] {
			w.WriteHeader(http.StatusConflict)
			fmt.Fprintf(w, "next=%d\n", next[c[0]])
			return
		}
		next[c[0]]++
		got = append(got, fmt.Sprintf("%s:%d:%s", c[0], seq, b))
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	root := t.TempDir()
	a := filepath.Join(root, "fiddler-20261230-090013")
	os.MkdirAll(filepath.Join(a, "sent"), 0o755)
	os.WriteFile(filepath.Join(a, "sent", "seg000001.saz"), []byte("a1"), 0o644)
	os.WriteFile(filepath.Join(a, "sent", "seg000002.saz"), []byte("a2"), 0o644)
	os.WriteFile(filepath.Join(a, "seg000003.saz"), []byte("a3"), 0o644)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go PostSegments(ctx, root, srv.URL+"/segments", 10*time.Millisecond, func(string) {})
	wait := func(n int) []string {
		for i := 0; i < 300; i++ {
			mu.Lock()
			g := append([]string(nil), got...)
			mu.Unlock()
			if len(g) >= n {
				return g
			}
			time.Sleep(10 * time.Millisecond)
		}
		mu.Lock()
		defer mu.Unlock()
		t.Fatalf("sent: %v", got)
		return nil
	}
	g := wait(5) // 1, 2, refused at 3 (restart), then 1, 2, 3
	want := []string{"fiddler-20261230-090013:1:a1", "fiddler-20261230-090013:2:a2", "fiddler-20261230-090013:1:a1", "fiddler-20261230-090013:2:a2", "fiddler-20261230-090013:3:a3"}
	if fmt.Sprint(g[:5]) != fmt.Sprint(want) {
		t.Fatalf("sent: %v", g)
	}
	b := filepath.Join(root, "fiddler-20261230-110013")
	os.MkdirAll(b, 0o755)
	os.WriteFile(filepath.Join(b, "seg000001.saz"), []byte("b1"), 0o644)
	if g := wait(6); g[5] != "fiddler-20261230-110013:1:b1" {
		t.Fatalf("the newer capture: %v", g)
	}
}
