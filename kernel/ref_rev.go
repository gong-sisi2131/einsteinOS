package kernel

// ref_rev.go — a reference unfolded up to a revision the task names, not up to its default branch.
//
// 12/15 moonds' reference eProsima/Fast-DDS is its branch 2.14.x at ebca8835: its default branch is
// master (3.x), whose API differs and keeps none of the 1.x API Apollo Cyber is written against, and
// RefListCommits walked the clone's HEAD ("git log --reverse"), the default branch. A task names the
// revision as GitHub does: github.com/<owner>/<repo>@<rev>, …/tree/<branch>, …/commit/<sha>. It is
// kept in the cursor file too: a restart replays the steps, not the discovery that read the task.

import (
	"strings"
)

// githubRevPrefix: the longest prefix of s a branch, tag or sha can be ([A-Za-z0-9._/-]).
func githubRevPrefix(s string) string {
	for i, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '.' || r == '_' || r == '-' || r == '/') {
			return strings.TrimRight(s[:i], "./")
		}
	}
	return strings.TrimRight(s, "./")
}

// githubNameSuffix: the longest suffix of s an owner can be ("参考Niko1221" → "Niko1221").
func githubNameSuffix(s string) string {
	i := len(s)
	for i > 0 {
		c := s[i-1]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '.' || c == '_' || c == '-') {
			break
		}
		i--
	}
	return s[i:]
}

// mentionRev: the revision a mention names after "<owner>/<name>" — rest is what follows the
// name: "@rev", "/tree/rev", "/commit/sha" — or "".
func mentionRev(rest string) string {
	switch {
	case strings.HasPrefix(rest, "@"):
		return githubRevPrefix(rest[1:])
	case strings.HasPrefix(rest, "/tree/"):
		return githubRevPrefix(rest[len("/tree/"):])
	case strings.HasPrefix(rest, "/commit/"):
		return githubRevPrefix(rest[len("/commit/"):])
	}
	return ""
}

var refRevs = map[string]string{} // owner/name → the revision the task names (under refMu)

// setRefRev records the revision a reference is unfolded up to, here and in the cursor file.
func setRefRev(key, rev string) {
	if rev == "" {
		return
	}
	refMu.Lock()
	refRevs[key] = rev
	refMu.Unlock()
	saveCursor(func(st *cursorState) { st.Revs[key] = rev })
}

// refRevOf: the revision recorded for a reference ("" — its default branch).
func refRevOf(key string) string {
	refMu.Lock()
	rev := refRevs[key]
	refMu.Unlock()
	if rev != "" {
		return rev
	}
	cursorMu.Lock()
	defer cursorMu.Unlock()
	return loadCursor().Revs[key]
}
