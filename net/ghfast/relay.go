package ghfast

import (
	"context"
	"crypto/tls"
	"encoding/base64"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync/atomic"
	"time"
)

// Relay is git's smart HTTP protocol forwarded, from this machine's own port, over one kept-open
// HTTPS/2 connection to GitHub.  git is pointed at http://127.0.0.1:<port>/<owner>/<repo>.git and
// does everything it does — the commit, the pack, `--atomic`, the refs of main and hand in one
// push, ls-remote, fetch, the rebase — with the same bytes; what is left out is what each git
// process pays alone before it says a word: the SOCKS connect to SSR, the TCP and TLS handshakes
// to GitHub, and the credential helper.  12/18 PC1: a push of a segment 3.4 s of 4.7.
//
// It serves the one repository it was made for, and only the three paths of git's protocol; the
// token is its own and goes only to GitHub, whatever the client sends.
type Relay struct {
	Owner, Repo string
	user, token string
	Upstream    string // https://github.com
	Transport   http.RoundTripper
	// Trace is told each forwarded request: its operation (info/refs, upload-pack, receive-pack),
	// the time until GitHub's answer began and in all, and its status.
	Trace func(op string, first, total time.Duration, status int)

	proxy    *httputil.ReverseProxy
	requests atomic.Int64
	failures atomic.Int64
}

// NewRelay is a relay for the repository at addr (with its token, or GITHUB_TOKEN).
func NewRelay(addr string, o Options) (*Relay, error) {
	owner, repo, token, err := ParseRepo(addr)
	if err != nil {
		return nil, err
	}
	user := "x-access-token"
	if u, e := url.Parse(addr); e == nil && u.User != nil && u.User.Username() != "" && !strings.HasPrefix(u.User.Username(), "ghp_") {
		user = u.User.Username()
	}
	if token == "" {
		token = firstEnv("GITHUB_TOKEN", "GH_TOKEN")
	}
	if token == "" {
		return nil, fmt.Errorf("ghfast: relay: no token (in the address, or GITHUB_TOKEN)")
	}
	rt := o.Transport
	if rt == nil {
		if o.Timeout == 0 {
			o.Timeout = 20 * time.Second
		}
		tr := &http.Transport{
			ForceAttemptHTTP2:     true,
			MaxIdleConns:          4,
			MaxIdleConnsPerHost:   2,
			IdleConnTimeout:       10 * time.Minute,
			TLSHandshakeTimeout:   o.Timeout,
			ResponseHeaderTimeout: 2 * time.Minute, // a receive-pack that unpacks a big segment
			TLSClientConfig:       &tls.Config{MinVersion: tls.VersionTLS12},
			DialContext:           (&net.Dialer{Timeout: o.Timeout, KeepAlive: 15 * time.Second}).DialContext,
			// a dead connection found by a ping, not by the next push
			HTTP2: &http.HTTP2Config{SendPingTimeout: 15 * time.Second, PingTimeout: 8 * time.Second},
		}
		if o.Proxy != "" {
			pu, err := url.Parse(o.Proxy)
			if err != nil {
				return nil, fmt.Errorf("ghfast: proxy: %v", err)
			}
			tr.Proxy = http.ProxyURL(pu)
		} else {
			tr.Proxy = http.ProxyFromEnvironment
		}
		rt = tr
	}
	up := "https://github.com"
	if o.APIBase != "" { // tests: the upstream's address
		up = strings.TrimRight(o.APIBase, "/")
	}
	r := &Relay{Owner: owner, Repo: repo, user: user, token: token, Upstream: up, Transport: rt, Trace: o.RelayTrace}
	uu, err := url.Parse(up)
	if err != nil {
		return nil, err
	}
	r.proxy = &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.Out.URL.Scheme, pr.Out.URL.Host = uu.Scheme, uu.Host
			pr.Out.Host = uu.Host
			pr.Out.Header.Set("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte(r.user+":"+r.token)))
			pr.Out.Header.Del("Cookie")
			pr.Out.Header.Del("Expect") // the body goes at once: this hop is a kept connection
		},
		Transport:     rt,
		FlushInterval: -1, // receive-pack's progress and report-status as they come
		ErrorHandler: func(w http.ResponseWriter, req *http.Request, err error) {
			r.failures.Add(1)
			log.Printf("relay: %s %s: %s", req.Method, op(req.URL.Path), r.redact(err.Error()))
			http.Error(w, "relay: "+r.redact(err.Error()), http.StatusBadGateway)
		},
	}
	return r, nil
}

func (r *Relay) redact(s string) string { return strings.ReplaceAll(s, r.token, "<token>") }

// Path is the address git is given for this repository on a relay listening at base
// (http://127.0.0.1:8866).
func (r *Relay) URL(base string) string {
	return strings.TrimRight(base, "/") + "/" + r.Owner + "/" + r.Repo + ".git"
}

// Stats: the requests forwarded and those that failed.
func (r *Relay) Stats() (requests, failures int64) { return r.requests.Load(), r.failures.Load() }

func op(p string) string {
	switch {
	case strings.HasSuffix(p, "/info/refs"):
		return "info/refs"
	case strings.HasSuffix(p, "/git-upload-pack"):
		return "upload-pack"
	case strings.HasSuffix(p, "/git-receive-pack"):
		return "receive-pack"
	}
	return ""
}

// ServeHTTP forwards git's three requests for the one repository, and answers /healthz.
func (r *Relay) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	if req.URL.Path == "/healthz" {
		fmt.Fprintf(w, "ok %s/%s\n", r.Owner, r.Repo)
		return
	}
	prefix := "/" + r.Owner + "/" + r.Repo + ".git/"
	o := op(req.URL.Path)
	if o == "" || !strings.HasPrefix(req.URL.Path, prefix) || strings.Count(strings.TrimPrefix(req.URL.Path, prefix), "/") > 1 {
		http.Error(w, "relay: only "+prefix+"{info/refs,git-upload-pack,git-receive-pack}", http.StatusNotFound)
		return
	}
	if (o == "info/refs") != (req.Method == http.MethodGet) || (req.Method != http.MethodGet && req.Method != http.MethodPost) {
		http.Error(w, "relay: method", http.StatusMethodNotAllowed)
		return
	}
	r.requests.Add(1)
	if r.Trace == nil {
		r.proxy.ServeHTTP(w, req)
		return
	}
	t0 := time.Now()
	tw := &traceWriter{ResponseWriter: w, t0: t0, status: 0}
	r.proxy.ServeHTTP(tw, req)
	r.Trace(o, tw.first, time.Since(t0), tw.status)
}

type traceWriter struct {
	http.ResponseWriter
	t0     time.Time
	first  time.Duration
	status int
}

func (t *traceWriter) WriteHeader(code int) {
	if t.status == 0 {
		t.status, t.first = code, time.Since(t.t0)
	}
	t.ResponseWriter.WriteHeader(code)
}

func (t *traceWriter) Write(b []byte) (int, error) {
	if t.status == 0 {
		t.status, t.first = 200, time.Since(t.t0)
	}
	return t.ResponseWriter.Write(b)
}

func (t *traceWriter) Flush() {
	if f, ok := t.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// Keepalive asks GitHub for something it does not count every `every` until ctx is done, so
// that the connection (and SSR's side of it) is never idle long enough to be dropped, and the
// first push after a pause finds it open.
func (r *Relay) Keepalive(ctx context.Context, every time.Duration) {
	c := &http.Client{Transport: r.Transport, Timeout: 20 * time.Second}
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(every):
		}
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, r.Upstream+"/"+r.Owner+"/"+r.Repo+".git/info/refs?service=git-receive-pack", nil)
		req.Header.Set("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte(r.user+":"+r.token)))
		req.Header.Set("User-Agent", "git/2.50 ghfast-keepalive")
		if resp, err := c.Do(req); err == nil {
			resp.Body.Close()
		} else {
			log.Printf("relay: keepalive: %s", r.redact(err.Error()))
		}
	}
}

// Warm opens the connection now (the first request is the dearest) and reports how long it took.
func (r *Relay) Warm(ctx context.Context) (time.Duration, error) {
	t0 := time.Now()
	c := &http.Client{Transport: r.Transport, Timeout: 30 * time.Second}
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, r.Upstream+"/"+r.Owner+"/"+r.Repo+".git/info/refs?service=git-upload-pack", nil)
	req.Header.Set("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte(r.user+":"+r.token)))
	req.Header.Set("User-Agent", "git/2.50 ghfast-warm")
	resp, err := c.Do(req)
	if err != nil {
		return time.Since(t0), fmt.Errorf("%s", r.redact(err.Error()))
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		return time.Since(t0), fmt.Errorf("relay: warm: status %d", resp.StatusCode)
	}
	return time.Since(t0), nil
}
