// Package ghfast moves the capture repository's commits and reads its branches over one kept-open
// HTTPS/2 connection to GitHub's API, not one git process — with its own TCP, SOCKS and TLS
// handshakes and its two HTTP round trips — for each push and each look at a branch.
//
// 12/18 PC1, through SSR: a push of a segment 3.4 s of 4.7, PC1's read of an answer 3-4 s, the
// marker 9-12 s after the draw where the player plays in about ten.  Almost all of that is the
// handshakes a new process makes every time, not the bytes: a segment is a few kB.
//
// What it does, each a request on the connection already open:
//
//	CommitFiles  one commit on a branch with the files given (GraphQL createCommitOnBranch)
//	SetRef       a branch moved to a commit by force, made when it is not there (REST)
//	Commits      a branch's newest commits, conditional on the ETag of the last read: nothing new
//	             is a 304, which GitHub does not count against the rate limit
//	CommitInfo   one commit's message and time
//
// GitHub limits what creates content (80 a minute, 500 an hour, secondary limits): the client keeps
// its own budget below them and, when GitHub says "slow down" (403/429, Retry-After), fails at
// once until the time named — both as an error the caller answers with git, which is not limited.
package ghfast

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ErrBudget: the content-creating requests this client allows itself a minute or an hour are used.
var ErrBudget = errors.New("ghfast: this client's budget of content-creating requests is used up")

// ErrTooLarge: a file the API is not asked to carry (git carries it).
var ErrTooLarge = errors.New("ghfast: file too large for one API commit")

// MaxFile is the largest file CommitFiles takes, bytes.
var MaxFile = 20 << 20

// LimitError: GitHub asked for a pause (or this client is still keeping one).
type LimitError struct {
	After time.Duration
	Msg   string
}

func (e *LimitError) Error() string {
	return fmt.Sprintf("ghfast: rate limited, %s (again in %s)", e.Msg, e.After.Round(time.Second))
}

// Options of New.
type Options struct {
	Proxy      string        // socks5h://127.0.0.1:1080, http://…; empty: the environment's
	APIBase    string        // https://api.github.com
	Timeout    time.Duration // one request; 20 s
	MaxPerMin  int           // content-creating requests a minute, 60
	MaxPerHour int           // …and an hour, 450
	// Trace is told each request's operation, how long it took and its status (0: none came).
	Trace func(op string, d time.Duration, status int)
	// RelayTrace is told each request a Relay forwarded: its operation, the time until GitHub's
	// answer began, the time in all and its status.
	RelayTrace func(op string, first, total time.Duration, status int)
	// Transport replaces the connection (tests).
	Transport http.RoundTripper
}

// Client is one repository's connection; safe for concurrent use.
type Client struct {
	Owner, Repo string
	APIBase     string
	HTTP        *http.Client
	trace       func(op string, d time.Duration, status int)
	token       string

	mu           sync.Mutex
	heads        map[string]string // a branch's head as this client last made or read it
	etags        map[string]string
	lastCommits  map[string][]Commit
	infos        map[string]Commit
	blocked      time.Time
	creates      []time.Time
	maxMin, maxH int
}

// File is one file of a commit: its path in the repository and its bytes.
type File struct {
	Path string
	Data []byte
}

// Commit as the API gives it.
type Commit struct {
	SHA     string
	Message string
	Time    time.Time // the committer's
}

// ParseRepo takes a repository's address — https://[user[:token]@]github.com/owner/repo[.git] or
// git@github.com:owner/repo.git — as its owner, name and the token in it, if any.
func ParseRepo(addr string) (owner, repo, token string, err error) {
	addr = strings.TrimSpace(addr)
	var path string
	switch {
	case strings.HasPrefix(addr, "git@"):
		_, path, _ = strings.Cut(addr, ":")
	case strings.Contains(addr, "://"):
		u, e := url.Parse(addr)
		if e != nil {
			return "", "", "", fmt.Errorf("ghfast: repository address: %v", e)
		}
		if u.User != nil {
			if p, ok := u.User.Password(); ok {
				token = p
			} else if n := u.User.Username(); strings.HasPrefix(n, "ghp_") || strings.HasPrefix(n, "github_pat_") {
				token = n
			}
		}
		path = u.Path
	default:
		path = addr
	}
	path = strings.TrimSuffix(strings.Trim(path, "/"), ".git")
	o, r, ok := strings.Cut(path, "/")
	if !ok || o == "" || r == "" || strings.Contains(r, "/") {
		return "", "", "", fmt.Errorf("ghfast: %q is not owner/repo", Redact(addr))
	}
	return o, r, token, nil
}

// Redact: an address without its token.
func Redact(s string) string {
	if i := strings.Index(s, "@"); i >= 0 {
		if j := strings.Index(s, "://"); j >= 0 && j < i {
			return s[:j+3] + "<token>" + s[i:]
		}
	}
	return s
}

// New is a client for the repository at addr; the token is the address's, else GITHUB_TOKEN or GH_TOKEN.
func New(addr string, o Options) (*Client, error) {
	owner, repo, token, err := ParseRepo(addr)
	if err != nil {
		return nil, err
	}
	if token == "" {
		token = firstEnv("GITHUB_TOKEN", "GH_TOKEN")
	}
	if token == "" {
		return nil, errors.New("ghfast: no token (in the address, or GITHUB_TOKEN)")
	}
	if o.APIBase == "" {
		o.APIBase = "https://api.github.com"
	}
	if o.Timeout == 0 {
		o.Timeout = 20 * time.Second
	}
	if o.MaxPerMin == 0 {
		o.MaxPerMin = 60
	}
	if o.MaxPerHour == 0 {
		o.MaxPerHour = 450
	}
	rt := o.Transport
	if rt == nil {
		tr := &http.Transport{
			ForceAttemptHTTP2:     true,
			MaxIdleConns:          4,
			MaxIdleConnsPerHost:   2,
			IdleConnTimeout:       10 * time.Minute,
			TLSHandshakeTimeout:   o.Timeout,
			ResponseHeaderTimeout: o.Timeout,
			TLSClientConfig:       &tls.Config{MinVersion: tls.VersionTLS12},
			DialContext:           (&net.Dialer{Timeout: o.Timeout, KeepAlive: 15 * time.Second}).DialContext,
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
	return &Client{
		Owner: owner, Repo: repo, APIBase: strings.TrimRight(o.APIBase, "/"), token: token, trace: o.Trace,
		HTTP:  &http.Client{Transport: rt, Timeout: o.Timeout + 5*time.Second},
		heads: map[string]string{}, etags: map[string]string{}, lastCommits: map[string][]Commit{}, infos: map[string]Commit{},
		maxMin: o.MaxPerMin, maxH: o.MaxPerHour,
	}, nil
}

func firstEnv(names ...string) string {
	for _, n := range names {
		if v := strings.TrimSpace(os.Getenv(n)); v != "" {
			return v
		}
	}
	return ""
}

func (c *Client) full() string { return c.Owner + "/" + c.Repo }

func (c *Client) redact(s string) string {
	if c.token == "" {
		return s
	}
	return strings.ReplaceAll(s, c.token, "<token>")
}

func (c *Client) err(format string, a ...any) error {
	return errors.New(c.redact(fmt.Sprintf(format, a...)))
}

// do is one request on the kept connection.
func (c *Client) do(ctx context.Context, op, method, path string, body any, hdr map[string]string) (int, http.Header, []byte, error) {
	c.mu.Lock()
	until := c.blocked
	c.mu.Unlock()
	if d := time.Until(until); d > 0 {
		return 0, nil, nil, &LimitError{After: d, Msg: "still keeping the pause GitHub asked for"}
	}
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return 0, nil, nil, err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.APIBase+path, rd)
	if err != nil {
		return 0, nil, nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("User-Agent", "ghfast/1 (einsteinOS fdds)")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	t0 := time.Now()
	resp, err := c.HTTP.Do(req)
	if err != nil {
		if c.trace != nil {
			c.trace(op, time.Since(t0), 0)
		}
		return 0, nil, nil, c.err("ghfast: %s: %v", op, err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if c.trace != nil {
		c.trace(op, time.Since(t0), resp.StatusCode)
	}
	if err != nil {
		return resp.StatusCode, resp.Header, nil, c.err("ghfast: %s: %v", op, err)
	}
	if limited, after := rateLimited(resp, data); limited {
		c.mu.Lock()
		c.blocked = time.Now().Add(after)
		c.mu.Unlock()
		return resp.StatusCode, resp.Header, data, &LimitError{After: after, Msg: op + ": " + shorten(string(data))}
	}
	return resp.StatusCode, resp.Header, data, nil
}

// rateLimited: GitHub's 429, or its 403 that names a limit, and for how long to wait
func rateLimited(resp *http.Response, data []byte) (bool, time.Duration) {
	if resp.StatusCode != 429 && resp.StatusCode != 403 {
		return false, 0
	}
	ra := resp.Header.Get("Retry-After")
	rem := resp.Header.Get("X-RateLimit-Remaining")
	low := strings.ToLower(string(data))
	if resp.StatusCode == 403 && ra == "" && rem != "0" && !strings.Contains(low, "rate limit") && !strings.Contains(low, "abuse") {
		return false, 0
	}
	after := time.Minute // the secondary limits ask for at least a minute when they say nothing
	if n, err := strconv.Atoi(ra); err == nil && n > 0 {
		after = time.Duration(n) * time.Second
	} else if rem == "0" {
		if n, err := strconv.ParseInt(resp.Header.Get("X-RateLimit-Reset"), 10, 64); err == nil {
			if d := time.Until(time.Unix(n, 0)); d > 0 {
				after = d
			}
		}
	}
	if after > 15*time.Minute {
		after = 15 * time.Minute
	}
	return true, after
}

func shorten(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > 160 {
		s = s[:160] + "…"
	}
	return s
}

// spend takes one content-creating request out of the budget.
func (c *Client) spend() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now()
	keep := c.creates[:0]
	for _, t := range c.creates {
		if now.Sub(t) < time.Hour {
			keep = append(keep, t)
		}
	}
	c.creates = keep
	inMin := 0
	for _, t := range c.creates {
		if now.Sub(t) < time.Minute {
			inMin++
		}
	}
	if inMin >= c.maxMin || len(c.creates) >= c.maxH {
		return ErrBudget
	}
	c.creates = append(c.creates, now)
	return nil
}

// Budget: the content-creating requests made in the last minute and the last hour.
func (c *Client) Budget() (minute, hour int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now()
	for _, t := range c.creates {
		if now.Sub(t) < time.Minute {
			minute++
		}
		if now.Sub(t) < time.Hour {
			hour++
		}
	}
	return
}

// Warm opens the connection (TLS, SOCKS, HTTP/2) with a request GitHub does not count, and keeps
// it alive when called now and then.
func (c *Client) Warm(ctx context.Context) error {
	st, _, data, err := c.do(ctx, "warm", "GET", "/rate_limit", nil, nil)
	if err != nil {
		return err
	}
	if st != 200 {
		return c.err("ghfast: warm: status %d: %s", st, shorten(string(data)))
	}
	return nil
}

// RefOID is a branch's head commit; empty when the branch is not there.
func (c *Client) RefOID(ctx context.Context, branch string) (string, error) {
	st, _, data, err := c.do(ctx, "ref "+branch, "GET", fmt.Sprintf("/repos/%s/git/ref/heads/%s", c.full(), escPath(branch)), nil, nil)
	if err != nil {
		return "", err
	}
	switch st {
	case 200:
		var r struct {
			Object struct{ SHA string } `json:"object"`
		}
		if err := json.Unmarshal(data, &r); err != nil || r.Object.SHA == "" {
			return "", c.err("ghfast: ref %s: unreadable answer", branch)
		}
		return r.Object.SHA, nil
	case 404, 409:
		return "", nil
	}
	return "", c.err("ghfast: ref %s: status %d: %s", branch, st, shorten(string(data)))
}

func escPath(p string) string {
	parts := strings.Split(p, "/")
	for i := range parts {
		parts[i] = url.PathEscape(parts[i])
	}
	return strings.Join(parts, "/")
}

const mutationCommit = `mutation($input: CreateCommitOnBranchInput!) { createCommitOnBranch(input: $input) { commit { oid } } }`

// CommitFiles makes one commit on branch with the files (added or replaced), its message headline;
// its oid.  The head it is made on is the one this client last made or read: one request, and one
// more the first time or after another pusher moved the branch (then once again with the new head).
func (c *Client) CommitFiles(ctx context.Context, branch, headline string, files []File) (string, error) {
	for _, f := range files {
		if len(f.Data) > MaxFile {
			return "", ErrTooLarge
		}
	}
	adds := make([]map[string]string, 0, len(files))
	for _, f := range files {
		adds = append(adds, map[string]string{"path": f.Path, "contents": base64.StdEncoding.EncodeToString(f.Data)})
	}
	for try := 0; ; try++ {
		c.mu.Lock()
		head := c.heads[branch]
		c.mu.Unlock()
		if head == "" {
			h, err := c.RefOID(ctx, branch)
			if err != nil {
				return "", err
			}
			if h == "" {
				return "", c.err("ghfast: branch %s is not in %s", branch, c.full())
			}
			head = h
		}
		if err := c.spend(); err != nil {
			return "", err
		}
		in := map[string]any{
			"branch":          map[string]string{"repositoryNameWithOwner": c.full(), "branchName": branch},
			"message":         map[string]string{"headline": headline},
			"fileChanges":     map[string]any{"additions": adds},
			"expectedHeadOid": head,
		}
		st, _, data, err := c.do(ctx, "commit "+branch, "POST", "/graphql", map[string]any{"query": mutationCommit, "variables": map[string]any{"input": in}}, nil)
		if err != nil {
			c.forget(branch)
			return "", err
		}
		var r struct {
			Data struct {
				C struct {
					Commit struct{ Oid string } `json:"commit"`
				} `json:"createCommitOnBranch"`
			} `json:"data"`
			Errors []struct{ Message string } `json:"errors"`
		}
		if st != 200 || json.Unmarshal(data, &r) != nil {
			c.forget(branch)
			return "", c.err("ghfast: commit on %s: status %d: %s", branch, st, shorten(string(data)))
		}
		if len(r.Errors) > 0 || r.Data.C.Commit.Oid == "" {
			msg := ""
			if len(r.Errors) > 0 {
				msg = r.Errors[0].Message
			}
			c.forget(branch)
			if try == 0 && strings.Contains(msg, "Expected branch to point to") {
				continue // another pusher moved it: read the head again, once
			}
			return "", c.err("ghfast: commit on %s: %s", branch, shorten(msg))
		}
		c.mu.Lock()
		c.heads[branch] = r.Data.C.Commit.Oid
		c.mu.Unlock()
		return r.Data.C.Commit.Oid, nil
	}
}

func (c *Client) forget(branch string) {
	c.mu.Lock()
	delete(c.heads, branch)
	c.mu.Unlock()
}

// SetRef moves branch to the commit by force, and makes the branch when it is not there.
func (c *Client) SetRef(ctx context.Context, branch, oid string) error {
	if err := c.spend(); err != nil {
		return err
	}
	st, _, data, err := c.do(ctx, "setref "+branch, "PATCH", fmt.Sprintf("/repos/%s/git/refs/heads/%s", c.full(), escPath(branch)),
		map[string]any{"sha": oid, "force": true}, nil)
	if err != nil {
		return err
	}
	if st == 200 {
		return nil
	}
	if st == 404 || st == 422 { // not there yet
		if err := c.spend(); err != nil {
			return err
		}
		st2, _, data2, err := c.do(ctx, "mkref "+branch, "POST", fmt.Sprintf("/repos/%s/git/refs", c.full()),
			map[string]any{"ref": "refs/heads/" + branch, "sha": oid}, nil)
		if err != nil {
			return err
		}
		if st2 == 201 {
			return nil
		}
		return c.err("ghfast: make %s: status %d: %s", branch, st2, shorten(string(data2)))
	}
	return c.err("ghfast: move %s: status %d: %s", branch, st, shorten(string(data)))
}

// Commits is the newest n commits of a branch, newest first.  changed is false when nothing came
// since the last call (304 on the ETag): the last answer is then given again.  A branch that is
// not there is no commits.
func (c *Client) Commits(ctx context.Context, branch string, n int) (cs []Commit, changed bool, err error) {
	path := fmt.Sprintf("/repos/%s/commits?sha=%s&per_page=%d", c.full(), url.QueryEscape(branch), n)
	c.mu.Lock()
	et := c.etags[path]
	c.mu.Unlock()
	hdr := map[string]string{}
	if et != "" {
		hdr["If-None-Match"] = et
	}
	st, h, data, err := c.do(ctx, "commits "+branch, "GET", path, nil, hdr)
	if err != nil {
		return nil, false, err
	}
	switch st {
	case 304:
		c.mu.Lock()
		cs = c.lastCommits[path]
		c.mu.Unlock()
		return cs, false, nil
	case 404, 409:
		return nil, true, nil
	case 200:
	default:
		return nil, false, c.err("ghfast: commits of %s: status %d: %s", branch, st, shorten(string(data)))
	}
	var raw []struct {
		SHA    string `json:"sha"`
		Commit struct {
			Message   string
			Committer struct{ Date time.Time }
		} `json:"commit"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, false, c.err("ghfast: commits of %s: unreadable answer", branch)
	}
	for _, r := range raw {
		cs = append(cs, Commit{SHA: r.SHA, Message: r.Commit.Message, Time: r.Commit.Committer.Date})
	}
	c.mu.Lock()
	c.lastCommits[path] = cs
	if e := h.Get("ETag"); e != "" {
		c.etags[path] = e
	}
	c.mu.Unlock()
	return cs, true, nil
}

// CommitInfo is one commit's message and time (kept: a commit does not change).
func (c *Client) CommitInfo(ctx context.Context, sha string) (Commit, error) {
	c.mu.Lock()
	if ci, ok := c.infos[sha]; ok {
		c.mu.Unlock()
		return ci, nil
	}
	c.mu.Unlock()
	st, _, data, err := c.do(ctx, "commit "+sha[:min(7, len(sha))], "GET", fmt.Sprintf("/repos/%s/git/commits/%s", c.full(), url.PathEscape(sha)), nil, nil)
	if err != nil {
		return Commit{}, err
	}
	if st != 200 {
		return Commit{}, c.err("ghfast: commit %s: status %d: %s", sha, st, shorten(string(data)))
	}
	var r struct {
		SHA       string
		Message   string
		Committer struct{ Date time.Time }
	}
	if err := json.Unmarshal(data, &r); err != nil {
		return Commit{}, c.err("ghfast: commit %s: unreadable answer", sha)
	}
	ci := Commit{SHA: r.SHA, Message: r.Message, Time: r.Committer.Date}
	c.mu.Lock()
	c.infos[sha] = ci
	c.mu.Unlock()
	return ci, nil
}

// DeleteRef removes a branch (a missing one is not an error).
func (c *Client) DeleteRef(ctx context.Context, branch string) error {
	st, _, data, err := c.do(ctx, "delref "+branch, "DELETE", fmt.Sprintf("/repos/%s/git/refs/heads/%s", c.full(), escPath(branch)), nil, nil)
	if err != nil {
		return err
	}
	if st == 204 || st == 404 || st == 422 {
		c.forget(branch)
		return nil
	}
	return c.err("ghfast: delete %s: status %d: %s", branch, st, shorten(string(data)))
}
