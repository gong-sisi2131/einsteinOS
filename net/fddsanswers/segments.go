package fddsanswers

// segments: PC1's segments sent straight to the kernel as Fiddler seals them (kernel/fdds_direct.go,
// POST /segments through the same ssh -L as the feed) — the newest capture's seg<N>.saz in order,
// where Fiddler seals it or where the sender moved it after its push (sent\) — so the kernel has the
// hand 0.2-0.5 s after the game said it, not after the push to GitHub and its read (12/30 03:20-03:24:
// 2.5-5 s and 0-1.6 s).

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// newestCapture: the newest capture directory under root (fiddler-<date>-<time>), "" for none.
func newestCapture(root string) string {
	ds, _ := filepath.Glob(filepath.Join(root, "fiddler-*"))
	sort.Strings(ds)
	for i := len(ds) - 1; i >= 0; i-- {
		if fi, err := os.Stat(ds[i]); err == nil && fi.IsDir() {
			return ds[i]
		}
	}
	return ""
}

// segmentFile: segment n of the capture dir, where Fiddler sealed it or the sender moved it.
func segmentFile(dir string, n int) string {
	name := fmt.Sprintf("seg%06d.saz", n)
	for _, p := range []string{filepath.Join(dir, name), filepath.Join(dir, "sent", name)} {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return ""
}

// PostSegments sends the newest capture's segments under root to url (…/segments) in order, until
// ctx is done: each as it is sealed, a new capture from its first, again from the one the kernel says
// is due when it refuses one (409 next=N: it started again, or missed one); say hears of a capture
// begun and of the kernel lost or found again, once each.
func PostSegments(ctx context.Context, root, url string, every time.Duration, say func(string)) {
	capDir, next, failing := "", 1, false
	for ctx.Err() == nil {
		if d := newestCapture(root); d != capDir {
			capDir, next = d, 1
			if d != "" {
				say("fddsanswers: " + filepath.Base(d) + "'s segments sent to the kernel as they are sealed")
			}
		}
		sent := false
		if capDir != "" {
			if p := segmentFile(capDir, next); p != "" {
				switch n, err := postSegment(ctx, url, filepath.Base(capDir), next, p); {
				case err != nil:
					if !failing {
						say(fmt.Sprintf("fddsanswers: segments to %s: %v; sent again when it answers", url, err))
						failing = true
					}
				case n > 0:
					if failing {
						say("fddsanswers: the kernel takes the segments again")
						failing = false
					}
					next, sent = n, true
				}
			}
		}
		if !sent {
			select {
			case <-ctx.Done():
				return
			case <-time.After(every):
			}
		}
	}
}

// postSegment sends one segment; it says the segment due next — n+1 when it was taken, the kernel's
// next=N when it refused it as out of order — or an error (none taken: sent again later; a segment
// still being written is refused as unreadable and sent again too).
func postSegment(ctx context.Context, url, capture string, n int, path string) (int, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return 0, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, fmt.Sprintf("%s?capture=%s&seq=%d", url, capture, n), bytes.NewReader(b))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 256))
	switch resp.StatusCode {
	case http.StatusNoContent, http.StatusOK:
		return n + 1, nil
	case http.StatusConflict:
		if v, ok := strings.CutPrefix(strings.TrimSpace(string(body)), "next="); ok {
			if k, err := strconv.Atoi(v); err == nil && k >= 1 {
				return k, nil
			}
		}
	}
	return 0, fmt.Errorf("segment %d: %s %s", n, resp.Status, strings.TrimSpace(string(body)))
}
