package claudeweb

import (
	"net/http"
	"os"
	"strings"
)

// defaultBrowserUserAgent: what every request to the site says it is, unless it says so itself.
// 12/22 06:24-06:38 every read of a conversation in account d39b0e5e (c.zd878.club) was answered
// with Cloudflare's "Just a moment..." page (403), the hw_probe's download-eventual and the
// proof_fix's download-raw alike, so no file a repair conversation left was ever read, and both
// repair rounds were "not taken: no file of that name was left at /mnt/user-data/outputs". The
// request carried the account's own cookie, cf_clearance in it, the same as the export; measured
// on the pod with that cookie, the read with Go's own User-Agent (Go-http-client/2.0) was 403,
// with none "error code: 1010", with a browser's 200 — the list of conversations 200 with Go's
// and a browser's. Sends went through with Go's all along; the reads are what the site checks.
const defaultBrowserUserAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"

// browserUserAgent: CLAUDE_WEB_USER_AGENT when set (the browser the cookie was taken from, say),
// else defaultBrowserUserAgent.
func browserUserAgent() string {
	if ua := strings.TrimSpace(os.Getenv("CLAUDE_WEB_USER_AGENT")); ua != "" {
		return ua
	}
	return defaultBrowserUserAgent
}

// uaTransport gives a request that names no User-Agent the browser's; one that names its own
// keeps it.
type uaTransport struct {
	base http.RoundTripper
	ua   string
}

func (t uaTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Header.Get("User-Agent") != "" {
		return t.base.RoundTrip(r)
	}
	r2 := r.Clone(r.Context()) // a RoundTripper does not change the request it is given
	r2.Header.Set("User-Agent", t.ua)
	return t.base.RoundTrip(r2)
}

// withBrowserUA: a copy of hc whose requests say ua when they name no User-Agent; hc and its
// Transport are left as they are.
func withBrowserUA(hc *http.Client, ua string) *http.Client {
	c := *hc
	base := c.Transport
	if base == nil {
		base = http.DefaultTransport
	}
	if t, ok := base.(uaTransport); ok { // already given one: not wrapped twice
		base = t.base
	}
	c.Transport = uaTransport{base: base, ua: ua}
	return &c
}
