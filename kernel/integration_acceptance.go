package kernel

// integration_acceptance.go — a dev repo's own acceptance, run at the end of its reference.
//
// 12/15 moonds is held to Apollo Cyber's own tests passing with moonds in place of Fast-RTPS
// (moonds/env/scripts/cyber_baseline.sh accept): 81 of 83 pass with Apollo's own Fast-RTPS 1.5.0,
// measured on 091c4f44, every RTPS test among them. That is the completion standard of the
// communication layer, whose reference is eProsima/Fast-DDS, unfolded from its first commit — whose
// API is not the one Cyber is written against — so it holds at the reference's last commit only.
//
// A dev repo puts it at env/acceptance/<owner>__<repo>.sh, one for each reference it is held to;
// the integration unit's test.sh runs it last with the build directory, its exit the verdict.
// Its text is taken from the dev repo's base branch and written into the test.sh, which the kernel
// writes at each verification: what a unit's own workspace has there does not change what it is
// held to.

import (
	"encoding/base64"
	"fmt"
	"os/exec"
	"strings"
)

// acceptancePath: where a dev repo keeps its acceptance of refRepo.
func acceptancePath(refRepo string) string {
	return "env/acceptance/" + strings.ReplaceAll(refRepo, "/", "__") + ".sh"
}

// refAtLastCommit: whether sha is the last commit of refRepo's unfolding as bound in a process,
// or — no unfolding bound for refRepo — the one commit it was given.
func refAtLastCommit(refRepo, sha string) bool {
	refBoundMu.Lock()
	defer refBoundMu.Unlock()
	bound := false
	for _, byRepo := range refBound {
		b, ok := byRepo[refRepo]
		if !ok {
			continue
		}
		bound = true
		if sha != "" && b.SHA != "" && (strings.HasPrefix(b.SHA, sha) || strings.HasPrefix(sha, b.SHA)) {
			return b.Idx >= b.Total-1
		}
	}
	return !bound
}

// acceptanceGitFn reads a file at a ref of the workspace's clone (a test replaces it).
var acceptanceGitFn = func(ws, ref, path string) ([]byte, error) {
	return exec.Command("git", "-C", ws, "show", ref+":"+path).Output()
}

// acceptanceText: refRepo's acceptance in the dev repo's base branch, as the workspace's clone has
// it (origin/<base>, else <base>); "" if it has none.
func acceptanceText(ws, refRepo string) string {
	p := acceptancePath(refRepo)
	for _, ref := range []string{"origin/" + devDefaultBase, devDefaultBase} {
		if b, err := acceptanceGitFn(ws, ref, p); err == nil && len(b) > 0 {
			return string(b)
		}
	}
	return ""
}

// %[1]s the acceptance's path, %[2]s the base branch, %[3]s the reference, %[4]s its text, base64
const acceptanceChunkFmt = "# acceptance (written by the kernel): %[1]s of the dev repo's %[2]s, at %[3]s's last commit\n" +
	"echo \"== acceptance: %[1]s\"\n" +
	"T=$(mktemp)\n" +
	"echo '%[4]s' | base64 -d > \"$T\" && bash \"$T\" \"$B\" || { echo \"NOT ACCEPTED: %[1]s\"; fail=1; }\n" +
	"rm -f \"$T\"\n"

// acceptanceChunk: what the integration unit's test.sh runs last for refRepo at sha — "" before the
// reference's last commit, or when the dev repo's base branch has no acceptance for it.
func acceptanceChunk(ws, refRepo, sha string) string {
	if !refAtLastCommit(refRepo, sha) {
		return ""
	}
	t := acceptanceText(ws, refRepo)
	if t == "" {
		return ""
	}
	return fmt.Sprintf(acceptanceChunkFmt, acceptancePath(refRepo), devDefaultBase, refRepo, base64.StdEncoding.EncodeToString([]byte(t)))
}

// withAcceptance puts chunk before the script's last line (exit $fail).
func withAcceptance(script, chunk string) string {
	if chunk == "" {
		return script
	}
	return strings.Replace(script, integrationScriptTail, chunk+integrationScriptTail, 1)
}
