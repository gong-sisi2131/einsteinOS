package claudeweb

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// cloudflareLike answers a conversation's read as the site did on 12/22 for account d39b0e5e:
// no User-Agent → "error code: 1010", Go's → the challenge page, a browser's → the conversation.
func cloudflareLike(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ua := r.Header.Get("User-Agent")
		switch {
		case ua == "":
			w.WriteHeader(403)
			io.WriteString(w, "error code: 1010\n")
		case strings.HasPrefix(ua, "Go-http-client"):
			w.Header().Set("Content-Type", "text/html; charset=UTF-8")
			w.WriteHeader(403)
			io.WriteString(w, "<!DOCTYPE html><html><head><title>Just a moment...</title></head></html>")
		default:
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, `{"uuid":"6f836541","ua":"`+ua+`"}`)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func get(t *testing.T, c *http.Client, url, ua string) (int, string) {
	t.Helper()
	req, _ := http.NewRequest("GET", url, nil)
	req.Header.Set("Cookie", "cf_clearance=x")
	req.Header.Set("Content-Type", "application/json")
	if ua != "" {
		req.Header.Set("User-Agent", ua)
	}
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

// TestAReadOfAConversationSaysItIsABrowser: the read the kernel makes (a GET with the cookie and
// Content-Type only) gets the conversation, where without the browser's User-Agent it got the page.
func TestAReadOfAConversationSaysItIsABrowser(t *testing.T) {
	srv := cloudflareLike(t)
	plain := srv.Client()
	if code, body := get(t, plain, srv.URL, ""); code != 403 || !strings.Contains(body, "Just a moment") {
		t.Fatalf("the stand-in site should challenge Go's own User-Agent: %d %q", code, body)
	}
	c := withBrowserUA(plain, defaultBrowserUserAgent)
	code, body := get(t, c, srv.URL, "")
	if code != 200 || !strings.Contains(body, `"uuid":"6f836541"`) || !strings.Contains(body, "Mozilla/5.0") {
		t.Fatalf("a read through withBrowserUA: %d %q", code, body)
	}
}

// TestARequestNamingItsOwnUserAgentKeepsIt: a User-Agent the caller set is not replaced, and the
// client given and its Transport are not changed.
func TestARequestNamingItsOwnUserAgentKeepsIt(t *testing.T) {
	srv := cloudflareLike(t)
	plain := srv.Client()
	orig := plain.Transport
	c := withBrowserUA(plain, defaultBrowserUserAgent)
	if _, body := get(t, c, srv.URL, "MyBrowser/1.0"); !strings.Contains(body, `"ua":"MyBrowser/1.0"`) {
		t.Fatalf("the caller's User-Agent was replaced: %q", body)
	}
	if plain.Transport != orig {
		t.Fatal("withBrowserUA changed the Transport of the client it was given")
	}
	if code, _ := get(t, plain, srv.URL, ""); code != 403 {
		t.Fatal("the client given now says it is a browser: it was changed")
	}
	cc := withBrowserUA(c, "Other/2.0") // wrapped again: once, with the new one
	if _, ok := cc.Transport.(uaTransport).base.(uaTransport); ok {
		t.Fatal("wrapped twice")
	}
	if _, body := get(t, cc, srv.URL, ""); !strings.Contains(body, `"ua":"Other/2.0"`) {
		t.Fatalf("the second User-Agent was not the one sent: %q", body)
	}
}

// TestTheUserAgentCanBeTheCookiesBrowser: CLAUDE_WEB_USER_AGENT names it; unset or blank, the default.
func TestTheUserAgentCanBeTheCookiesBrowser(t *testing.T) {
	t.Setenv("CLAUDE_WEB_USER_AGENT", "  Mozilla/5.0 (X11; Linux) Firefox/133.0 ")
	if got := browserUserAgent(); got != "Mozilla/5.0 (X11; Linux) Firefox/133.0" {
		t.Fatalf("browserUserAgent() = %q", got)
	}
	t.Setenv("CLAUDE_WEB_USER_AGENT", " ")
	if got := browserUserAgent(); got != defaultBrowserUserAgent {
		t.Fatalf("blank: browserUserAgent() = %q", got)
	}
}
