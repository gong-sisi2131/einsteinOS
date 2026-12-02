package claudeweb

import (
	"encoding/json"
	"log"
	"os"
	"path/filepath"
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
	spentUntil  time.Time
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
	a.list = append(a.list, &webAccount{org: org, cookie: cookie})
	return a
}

// readAccountsFile: the accounts of a file, one a line — the organization, white space, the
// cookie to the end of the line; # starts a comment line.
func readAccountsFile(path string) [][2]string {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var out [][2]string
	for _, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		i := strings.IndexAny(line, " \t")
		if i <= 0 {
			continue
		}
		org, cookie := line[:i], strings.TrimSpace(line[i:])
		cookie = strings.Trim(cookie, `'"`)
		if cookie != "" {
			out = append(out, [2]string{org, cookie})
		}
	}
	return out
}

// reload adds the accounts of the file not yet known, and takes a known account's new cookie;
// the caller holds a.mu.
func (a *webAccounts) reload() {
	if a.file == "" {
		return
	}
	for _, oc := range readAccountsFile(a.file) {
		known := false
		for _, w := range a.list {
			if w.org == oc[0] {
				w.cookie, known = oc[1], true
			}
		}
		if !known {
			a.list = append(a.list, &webAccount{org: oc[0], cookie: oc[1]})
		}
	}
}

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
		if !w.spentUntil.After(now) {
			return w
		}
		if soonest == nil || w.spentUntil.Before(soonest.spentUntil) {
			soonest = w
		}
	}
	return soonest
}

// of: the account convID was created on; one created before its binding was kept, the first.
func (a *webAccounts) of(convID string) (org, cookie string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if w := a.byOrg(a.conv[convID]); w != nil {
		return w.org, w.cookie
	}
	if len(a.list) == 0 {
		return "", ""
	}
	return a.list[0].org, a.list[0].cookie
}

// forNew: the account the next conversation is started on.
func (a *webAccounts) forNew() (org, cookie string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.reload()
	w := a.pick()
	if w == nil {
		return "", ""
	}
	return w.org, w.cookie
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
