package claudeweb

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// 12/02 19:10:04 the account's quota was spent until 12/07 13:00 and the run slept 105h49m with a
// second account at hand: a conversation is created on an account whose quota is not spent, read
// from the accounts file when one is spent; each conversation keeps its account for its
// completions, downloads, uploads and status, across a restart; the quota is the kernel's to wait
// for only when every account's is spent
func TestEachConversationKeepsTheAccountItWasCreatedOn(t *testing.T) {
	cst := time.FixedZone("CST", 8*3600)
	reset := time.Now().Add(100 * time.Hour).In(cst).Format("2006-01-02 15:04:05")
	var mu sync.Mutex
	seen := map[string]string{} // path -> cookie
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen[r.Method+" "+r.URL.Path] = r.Header.Get("Cookie")
		mu.Unlock()
		switch {
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/chat_conversations"):
			org := strings.Split(r.URL.Path, "/")[3]
			io.WriteString(w, `{"uuid":"conv-`+org+`"}`)
		case strings.HasSuffix(r.URL.Path, "/completion") && strings.Contains(r.URL.Path, "/orgA/"):
			w.WriteHeader(429)
			io.WriteString(w, `{"error":{"message":"当前车队模型【claude-sonnet-4-6-medium-thinking】提问次数已达上限，请 `+reset+` 后重试或换车使用。"}}`)
		default:
			io.WriteString(w, `{}`)
		}
	}))
	defer srv.Close()
	dir := t.TempDir()
	accounts, binds := filepath.Join(dir, "accounts"), filepath.Join(dir, "binds.json")
	oldWin := apiWin
	apiWin = newAPIWindow(1000, time.Minute)
	t.Cleanup(func() { apiWin = oldWin })

	old := allAccounts
	allAccounts = &webAccounts{conv: map[string]string{}}
	t.Cleanup(func() { allAccounts = old })
	c := NewClient(ClientConfig{BaseURL: srv.URL, OrgID: "orgA", Cookie: "a=1"})
	SetAccountsFile(accounts, binds)
	a, err := c.CreateConversation("x", "m")
	if err != nil || a != "conv-orgA" {
		t.Fatalf("%q %v", a, err)
	}
	// the second account is written while the kernel runs, and A's quota is spent
	os.WriteFile(accounts, []byte("# more\norgB\t'b=2; x=y'\n"), 0o600)
	// what Completion does on the proxy's refusal naming the reset (its retries sleep for real)
	if all := c.acc.spend("orgA", time.Now().Add(100*time.Hour)); !all.IsZero() {
		t.Fatalf("orgB unread: %v", all)
	}
	b, err := c.CreateConversation("y", "m")
	if err != nil || b != "conv-orgB" {
		t.Fatalf("the next conversation: %q %v", b, err)
	}
	// each conversation's requests are its own account's
	c.DownloadConversationRaw(a)
	c.UploadFile(b, "f.md", []byte("x"))
	mu.Lock()
	if seen["GET /api/organizations/orgA/chat_conversations/conv-orgA"] != "a=1" || seen["POST /api/organizations/orgB/conversations/conv-orgB/wiggle/upload-file"] != "b=2; x=y" {
		t.Fatalf("%q", seen)
	}
	mu.Unlock()
	// another client of the process — the kernel makes one per conversation — sends b as orgB
	if org, _ := NewClient(ClientConfig{BaseURL: srv.URL, OrgID: "orgA", Cookie: "a=1"}).acc.of(b); org != "orgB" {
		t.Fatalf("another client: %s", org)
	}
	// after a restart the binding is read back
	allAccounts = &webAccounts{conv: map[string]string{}}
	c2 := NewClient(ClientConfig{BaseURL: srv.URL, OrgID: "orgA", Cookie: "a=1"})
	SetAccountsFile(accounts, binds)
	if org, cookie := c2.acc.of(b); org != "orgB" || cookie != "b=2; x=y" {
		t.Fatalf("after a restart: %s %s", org, cookie)
	}
	// with one account's quota spent the kernel's quota is not spent; with both, it is
	if all := c.acc.spend("orgA", time.Now().Add(time.Hour)); !all.IsZero() {
		t.Fatalf("one account spent: %v", all)
	}
	if all := c.acc.spend("orgB", time.Now().Add(2*time.Hour)); all.IsZero() {
		t.Fatalf("every account spent and the kernel told nothing")
	}
}
