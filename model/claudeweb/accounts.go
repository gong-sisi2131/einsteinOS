package claudeweb

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

// A conversation lives in the organization of the account that created it: its completions,
// its download, its files and its stop are that account's, whatever account the kernel would
// start a new conversation on. 12/02 19:10:04 the account's quota was spent until 12/07 13:00
// and every conversation — the planner's, the parts', the unit's — slept 105h49m; the person
// had another account and could only stop the run, export it and start again.

// webAccount: one account of the proxy — its organization, its cookie, and when its quota
// comes back once spent.
type webAccount struct {
	org, cookie string
	base        string // the proxy's URL when the account's is not the client's ("" — the client's)
	spentUntil  time.Time
	env         bool // the account the run was started with (CLAUDE_WEB_ORG_ID), never dropped
	dropped     bool // taken out of the accounts file: no new conversation is started in it
}

// webAccounts: the accounts a Client sends with, the organization each conversation was created
// in, and where the bindings are kept across a restart.
type webAccounts struct {
	mu       sync.Mutex
	list     []*webAccount
	conv     map[string]string // conversation -> organization
	file     string            // CLAUDE_WEB_ACCOUNTS: more accounts, read again when one is spent
	bindPath string            // where conv is kept
}

// %[1]d accounts, %[2]s their organizations
const accountsLogFmt = "claudeweb: %[1]d account(s) to start conversations on: %[2]s"

// %[1]s the organization, %[2]s until when
const accountSpentLogFmt = "claudeweb: account %[1]s: quota spent until %[2]s — new conversations go to another account; this account's conversations wait for it"

// allAccounts: the accounts of every Client of the process — the kernel makes one per
// conversation it runs (examples/claudeweb newConversation), and an account's spent quota and a
// conversation's account are the same whichever Client sends.
var allAccounts = &webAccounts{conv: map[string]string{}}

// newWebAccounts: allAccounts, with org's account in it (its cookie the one given).
func newWebAccounts(org, cookie string) *webAccounts {
	a := allAccounts
	a.mu.Lock()
	defer a.mu.Unlock()
	if org == "" {
		return a
	}
	if w := a.byOrg(org); w != nil {
		w.cookie = cookie
		return a
	}
	a.list = append(a.list, &webAccount{org: org, cookie: cookie, env: true})
	return a
}

// accountEnvRe: a line of the accounts file — "export CLAUDE_WEB_COOKIE='…'", the way the
// person keeps the accounts they export, the export word optional.
var accountEnvRe = regexp.MustCompile(`^\s*(?:export\s+)?(CLAUDE_WEB_[A-Z_]+)=(.*)$`)

// accountValue: an assignment's value without its shell quotes.
func accountValue(v string) string {
	v = strings.TrimSpace(v)
	if len(v) >= 2 && (v[0] == '\'' && v[len(v)-1] == '\'' || v[0] == '"' && v[len(v)-1] == '"') {
		return v[1 : len(v)-1]
	}
	return v
}

// readAccountsFile: the accounts of a file written as the person keeps them — each account its
// export lines, CLAUDE_WEB_ORG_ID and CLAUDE_WEB_COOKIE, CLAUDE_WEB_BASE_URL beside them when its
// proxy is another; an account is complete once its organization and cookie are both read, a
// base URL holding for the accounts after it; every other line (a name like "google web", a
// blank, CLAUDE_WEB_MODEL and CLAUDE_WEB_EFFORT, which are the run's) is passed over. A line
// "<organization> <cookie>" is an account too.
func readAccountsFile(path string) []webAccount {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var out []webAccount
	var org, cookie, base string
	for _, line := range strings.Split(strings.ReplaceAll(string(b), "\r", ""), "\n") {
		if m := accountEnvRe.FindStringSubmatch(line); m != nil {
			switch m[1] {
			case "CLAUDE_WEB_ORG_ID":
				org = accountValue(m[2])
			case "CLAUDE_WEB_COOKIE":
				cookie = accountValue(m[2])
			case "CLAUDE_WEB_BASE_URL":
				base = strings.TrimRight(accountValue(m[2]), "/")
			}
		} else if f := strings.Fields(line); len(f) >= 2 && !strings.HasPrefix(f[0], "#") && strings.Count(f[0], "-") == 4 {
			org, cookie = f[0], accountValue(strings.TrimSpace(line[strings.Index(line, f[0])+len(f[0]):]))
		}
		if org != "" && cookie != "" {
			out = append(out, webAccount{org: org, cookie: cookie, base: base})
			org, cookie = "", ""
		}
	}
	return out
}

// reload reads the accounts file again: an account written into it is added, a known account
// takes its new cookie and proxy, and an account taken out of it — the run's own excepted — is
// started no new conversation in, its conversations still sent with what was last read for it; a
// file that cannot be read or holds no account (an editor's half-written save) changes nothing.
// The caller holds a.mu. 12/03 the person, an account's quota spent while the run went on, asked
// what an edit of the file then does.
func (a *webAccounts) reload() {
	if a.file == "" {
		return
	}
	read := readAccountsFile(a.file)
	if len(read) == 0 {
		return
	}
	in := map[string]bool{}
	for _, r := range read {
		in[r.org] = true
		if w := a.byOrg(r.org); w != nil {
			if w.dropped {
				log.Printf(accountBackLogFmt, w.org)
			}
			w.cookie, w.base, w.dropped = r.cookie, r.base, false
			continue
		}
		r := r
		a.list = append(a.list, &r)
		log.Printf(accountAddedLogFmt, r.org)
	}
	for _, w := range a.list {
		if !w.env && !in[w.org] && !w.dropped {
			w.dropped = true
			log.Printf(accountDroppedLogFmt, w.org)
		}
	}
}

const (
	// %[1]s the account
	accountAddedLogFmt   = "claudeweb: account %[1]s read from the accounts file — new conversations may start in it"
	accountDroppedLogFmt = "claudeweb: account %[1]s is no longer in the accounts file — no new conversation starts in it; its conversations keep it"
	accountBackLogFmt    = "claudeweb: account %[1]s is in the accounts file again"
)

func (a *webAccounts) orgs() []string {
	var out []string
	for _, w := range a.list {
		out = append(out, w.org)
	}
	return out
}

func (a *webAccounts) byOrg(org string) *webAccount {
	for _, w := range a.list {
		if w.org == org {
			return w
		}
	}
	return nil
}

// pick: the account a new conversation is started on — the first whose quota is not spent, else
// the one whose quota comes back first; the caller holds a.mu.
func (a *webAccounts) pick() *webAccount {
	now := time.Now()
	var soonest *webAccount
	for _, w := range a.list {
		if w.dropped {
			continue
		}
		if !w.spentUntil.After(now) {
			return w
		}
		if soonest == nil || w.spentUntil.Before(soonest.spentUntil) {
			soonest = w
		}
	}
	return soonest
}

// of: the account convID was created on — its proxy's URL ("" for the client's), organization
// and cookie; one created before its binding was kept, the first.
func (a *webAccounts) of(convID string) (base, org, cookie string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if w := a.byOrg(a.conv[convID]); w != nil {
		return w.base, w.org, w.cookie
	}
	if len(a.list) == 0 {
		return "", "", ""
	}
	return a.list[0].base, a.list[0].org, a.list[0].cookie
}

// forNew: the account the next conversation is started on.
func (a *webAccounts) forNew() (base, org, cookie string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.reload()
	w := a.pick()
	if w == nil {
		return "", "", ""
	}
	return w.base, w.org, w.cookie
}

// account: convID's account, its proxy's URL the client's when the account names none. A
// conversation whose account is not kept — created before bindings were kept, or before the
// accounts were changed — is first looked for in each account (readConversation keeps the one
// that has it), so its completions, upload, files, status and stop do not go with an account
// that has no right to it.
func (c *Client) account(convID string) (base, org, cookie string) {
	if accs, bound := c.acc.candidates(convID); !bound && len(accs) > 1 && convID != "" {
		c.readConversation(convID, "rendering_mode=messages&consistency=eventual", "find-account")
	}
	base, org, cookie = c.acc.of(convID)
	if base == "" {
		base = c.baseURL
	}
	return
}

// newAccount: the account a new conversation is started on, as account.
func (c *Client) newAccount() (base, org, cookie string) {
	base, org, cookie = c.acc.forNew()
	if base == "" {
		base = c.baseURL
	}
	return
}

// bind keeps that convID was created in org.
func (a *webAccounts) bind(convID, org string) {
	a.mu.Lock()
	a.conv[convID] = org
	path, data := a.bindPath, map[string]string{}
	for k, v := range a.conv {
		data[k] = v
	}
	a.mu.Unlock()
	if path == "" {
		return
	}
	if b, err := json.Marshal(data); err == nil {
		os.MkdirAll(filepath.Dir(path), 0o700)
		tmp := path + ".tmp"
		if os.WriteFile(tmp, b, 0o600) == nil {
			os.Rename(tmp, path)
		}
	}
}

// spend records that org's quota is spent until t, and returns when the quota of every account
// is spent until — the zero time while one has quota.
func (a *webAccounts) spend(org string, t time.Time) time.Time {
	a.mu.Lock()
	defer a.mu.Unlock()
	if w := a.byOrg(org); w != nil {
		w.spentUntil = t
		log.Printf(accountSpentLogFmt, org, t.Format("2006-01-02 15:04:05"))
	}
	a.reload()
	if w := a.pick(); w != nil && !w.spentUntil.After(time.Now()) {
		return time.Time{}
	} else if w != nil {
		return w.spentUntil
	}
	return t
}

// SetAccountsFile: more accounts than the one the clients are made with, read from path now and
// whenever a new conversation is started or an account's quota is spent, so an account written
// there while the kernel runs is taken for the next conversation; bindPath keeps which account
// each conversation is in, across a restart.
func SetAccountsFile(path, bindPath string) {
	a := allAccounts
	a.mu.Lock()
	a.file, a.bindPath = path, bindPath
	if b, err := os.ReadFile(bindPath); err == nil {
		json.Unmarshal(b, &a.conv)
		if a.conv == nil {
			a.conv = map[string]string{}
		}
	}
	a.reload()
	n, orgs := len(a.list), a.orgs()
	a.mu.Unlock()
	log.Printf(accountsLogFmt, n, strings.Join(orgs, " "))
}

// %[1]s the conversation, %[2]s its account, %[3]s how long its quota is spent
const accountSpentEndFmt = "claudeweb: conversation %[1]s: its account %[2]s has no quota for %[3]s and another has — the conversation ends here; what it wrote stays downloadable (downloadConv)"

// AccountSpentError: a conversation's account has spent its quota while another account has
// quota — the conversation ends rather than waiting. 12/03 00:29:28 account 234960c9's quota was
// spent until 03:30 with 36fe9383's unspent, and part 59938fcc slept 3h0m31s in 234960c9 while
// its attempt waited on it.
type AccountSpentError struct {
	Org  string
	Wait time.Duration
	Body string
}

func (e *AccountSpentError) Error() string {
	return "account " + e.Org + " quota spent for " + e.Wait.Truncate(time.Second).String() + ", another account has quota: " + truncBody([]byte(e.Body))
}

// candidates: the accounts to read convID with — its own when its binding is kept; else every
// account, the first first, since a conversation created before its binding was kept (or before
// the accounts changed) may be in any of them.
func (a *webAccounts) candidates(convID string) (out []webAccount, bound bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if w := a.byOrg(a.conv[convID]); w != nil {
		return []webAccount{*w}, true
	}
	for _, w := range a.list {
		out = append(out, *w)
	}
	return out, false
}

// %[1]s what was read, %[2]s the conversation, %[3]s the account, %[4]d status, %[5]s content
// type, %[6]q the body's start
const convNotJSONFmt = "%[1]s %[2]s in account %[3]s: status %[4]d, %[5]s, not JSON: %[6]q"

// titleRe: a page's title, for an answer that is a page and not the conversation.
var titleRe = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`)

// readConversation GETs the conversation with query from its account — or, its account not
// kept, from each account until one answers with JSON, which is then kept as its account — and
// says, for an answer that is not JSON, its status, content type and the page's title. 12/03
// 01:07:19 the poll of 5f964d88 was answered with a page, read as "parse conversation: invalid
// character '<' looking for beginning of value", and nothing said what page or from which account.
func (c *Client) readConversation(convID, query, what string) ([]byte, error) {
	accs, bound := c.acc.candidates(convID)
	var lastErr error
	for _, w := range accs {
		base := w.base
		if base == "" {
			base = c.baseURL
		}
		url := fmt.Sprintf("%s/api/organizations/%s/chat_conversations/%s?%s", base, w.org, convID, query)
		req, err := http.NewRequest("GET", url, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Cookie", w.cookie)
		req.Header.Set("Content-Type", "application/json")
		resp, err := c.httpClient.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		t := bytes.TrimSpace(body)
		if resp.StatusCode == 200 && len(t) > 0 && (t[0] == '{' || t[0] == '[') {
			if !bound {
				c.acc.bind(convID, w.org)
			}
			return body, nil
		}
		start := string(t)
		if m := titleRe.FindStringSubmatch(start); m != nil {
			start = "<title>" + strings.TrimSpace(m[1])
		}
		if len(start) > 160 {
			start = start[:160]
		}
		if resp.StatusCode != 200 && len(t) > 0 && t[0] == '{' {
			lastErr = fmt.Errorf("%s %s: status %d", what, convID[:min(8, len(convID))], resp.StatusCode)
			continue
		}
		lastErr = fmt.Errorf(convNotJSONFmt, what, convID[:min(8, len(convID))], w.org, resp.StatusCode, resp.Header.Get("Content-Type"), start)
		log.Printf("claudeweb: %v", lastErr)
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("%s %s: no account to read it with", what, convID)
	}
	return nil, lastErr
}

// %[1]s the conversation, %[2]s the account it is started in
const newConvAccountFmt = "claudeweb: conversation %[1]s is started in account %[2]s"

// %[1]s the account, %[2]s the conversation
const accountClockLogFmt = "claudeweb: account %[1]s: conversation %[2]s asked once, so the account's quota window starts now and comes back the sooner when the first account's is spent"

// accountClockPrompt: what the one question to an account that is not the first asks.
const accountClockPrompt = "hi"

// StartAccountClocks asks one question, in a conversation of its own, of each account but the
// first, so its quota window is running when the first account's is spent; the kernel's
// conversations still go to the first account whose quota is not spent. 12/03 the person: the
// first account's three hours are enough to fill several conversations, and one conversation
// opened on the other account to start its count is all the turn-taking needs.
func (c *Client) StartAccountClocks(modelName, effort string) {
	c.acc.mu.Lock()
	var rest []webAccount
	for i, w := range c.acc.list {
		if i > 0 {
			rest = append(rest, *w)
		}
	}
	c.acc.mu.Unlock()
	for _, w := range rest {
		w := w
		go func() {
			conv := generateUUID()
			c.acc.bind(conv, w.org)
			body, err := c.Completion(conv, &CompletionRequest{
				Prompt: accountClockPrompt, Model: modelName, Effort: effort, Timezone: "Asia/Shanghai",
				Tools: []WebTool{}, Attachments: []json.RawMessage{}, Files: []json.RawMessage{}, SyncSources: []json.RawMessage{},
				RenderingMode:            "messages",
				CreateConversationParams: &CreateConversationParams{Model: modelName, IncludeConversationPreferences: true},
			})
			if err != nil {
				log.Printf("claudeweb: account %s: its quota window's question was not answered (%v)", w.org, err)
				return
			}
			io.Copy(io.Discard, body)
			body.Close()
			log.Printf(accountClockLogFmt, w.org, conv)
		}()
	}
}
