package kernel

// fdds_live: the capture's branch mirrored on this machine as PC1 pushes it — fetched in the
// background each time main moves (fddsSazMain), its newest commit only (depth 1: the whole tree at
// it, the segments new since the last fetch the only objects that come) — so that a commit an answer
// names is here, and the hand at it read here, by the time the answer is taken: the answer goes to
// PC1 with the state it was made for, at once, not after it went through GitHub.

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"google.golang.org/adk/v2/net/nnmj"
)

// fddsLive: the mirror's state.
var fddsLive struct {
	mu       sync.Mutex // one git at a time in the mirror
	fetching bool       // a background fetch runs
	fetched  string     // the newest commit fetched
	hands    map[string]*nnmj.Hand
	order    []string // hands' commits, oldest first, fddsLiveKeep at most
	hits     int      // hands given from the cache
}

// fddsLiveKeep: how many commits' hands are kept read.
const fddsLiveKeep = 64

// fddsLiveDir is the mirror: beside the layers, or in the temp dir — its own directory, not the
// layers' .live checkout (fdds_layers.go), whose git the mirror's ran into: 12/30 02:27:29 "the mirror
// at 4c6816c: … a git process may have crashed in this repository earlier: remove the file manually".
func fddsLiveDir() string {
	if FddsLayersDir != "" {
		return FddsLayersDir + ".mirror"
	}
	return filepath.Join(os.TempDir(), "fdds_mirror")
}

// fddsSazGitEnv: the environment git reaches the capture's repository with — this machine's key.
func fddsSazGitEnv() []string {
	ssh := FddsSazSSHCommand()
	if FddsSazKey != "" {
		ssh += " -i " + FddsSazKey + " -o IdentitiesOnly=yes"
	}
	return append(os.Environ(), "GIT_SSH_COMMAND="+ssh, "GIT_TERMINAL_PROMPT=0")
}

// fddsLiveGit runs git in the mirror; fddsLive.mu held.
func fddsLiveGit(timeout time.Duration, a ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", fddsLiveDir()}, a...)...)
	cmd.Env = fddsSazGitEnv()
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("git %s: %v %s", a[0], err, fddsTail(strings.TrimSpace(string(out)), 160))
	}
	return strings.TrimSpace(string(out)), nil
}

// fddsLiveFetchLocked brings the mirror to the capture's branch now — or to sha, when sha is not
// on it; fddsLive.mu held.
func fddsLiveFetchLocked(sha string) error {
	dir := fddsLiveDir()
	if _, err := os.Stat(filepath.Join(dir, "HEAD")); err != nil {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
		if out, err := exec.Command("git", "init", "-q", "--bare", dir).CombinedOutput(); err != nil {
			return fmt.Errorf("git init: %v %s", err, out)
		}
	}
	if _, err := fddsLiveGit(time.Minute, "fetch", "-q", "--depth", "1", FddsSazRepo, "+refs/heads/"+FddsSazBranch+":refs/heads/live"); err != nil {
		return err
	}
	if sha != "" {
		if _, err := fddsLiveGit(10*time.Second, "cat-file", "-e", sha+"^{commit}"); err != nil {
			if _, err := fddsLiveGit(time.Minute, "fetch", "-q", "--depth", "1", FddsSazRepo, sha); err != nil {
				return err
			}
		}
	}
	if head, err := fddsLiveGit(10*time.Second, "rev-parse", "refs/heads/live"); err == nil {
		fddsLive.fetched = head
	}
	return nil
}

// fddsLiveMoved: main moved to sha — the mirror fetched in the background, one fetch at a time.
func fddsLiveMoved(sha string) {
	if FddsSazRepo == "" || sha == "" {
		return
	}
	l := &fddsLive
	l.mu.Lock()
	if l.fetching || l.fetched == sha {
		l.mu.Unlock()
		return
	}
	l.fetching = true
	l.mu.Unlock()
	go func() {
		l.mu.Lock()
		err := fddsLiveFetchLocked("")
		head := l.fetched
		l.fetching = false
		l.mu.Unlock()
		if err != nil {
			log.Printf("[fdds_live] the mirror at %s: %v", short7(sha), fddsTail(err.Error(), 160))
			return
		}
		// the hand at the new commit read now, while the conversation reads and decides — so its answer
		// goes to PC1 without a read between (12/30 02:26-02:30 the hand read in 0.74-4.05 s after the
		// answer was taken)
		if fddsFeedListening() {
			if _, _, err := fddsLiveHand(head); err != nil {
				log.Printf("[fdds_live] the hand at %s: %v", short7(head), fddsTail(err.Error(), 160))
			}
		}
		fddsPlanApplyFn(head) // a decision there the conversation's plan says is answered now (fdds_plan.go)
	}()
}

// fddsLiveHand: the hand at sha, read from the mirror (sha fetched first when not there yet) as the
// decoder reads it — its capture as at sha, every segment in its order, followed by net/nnmj.
func fddsLiveHand(sha string) (*nnmj.Hand, string, error) {
	l := &fddsLive
	l.mu.Lock()
	defer l.mu.Unlock()
	if _, err := fddsLiveGit(10*time.Second, "cat-file", "-e", sha+"^{commit}"); err != nil {
		if err := fddsLiveFetchLocked(sha); err != nil {
			return nil, "", err
		}
	}
	full, err := fddsLiveGit(10*time.Second, "rev-parse", sha+"^{commit}")
	if err != nil {
		return nil, "", err
	}
	if h, ok := l.hands[full]; ok { // read when the mirror fetched it (fddsLiveMoved)
		l.hits++
		return h, full, nil
	}
	_, recs, err := fddsLayerHandRecords(fddsLiveDir(), full)
	if err != nil {
		return nil, full, err
	}
	tb := nnmj.NewTable()
	h := nnmj.NewHand()
	for _, r := range recs {
		for _, e := range tb.Feed(r) {
			h.Follow(e)
		}
	}
	if l.hands == nil {
		l.hands = map[string]*nnmj.Hand{}
	}
	l.hands[full] = h
	l.order = append(l.order, full)
	if len(l.order) > fddsLiveKeep {
		delete(l.hands, l.order[0])
		l.order = l.order[1:]
	}
	return h, full, nil
}

// fddsSazLearnFn: a commit of the capture's repository by its sha, found in the mirror (fetched by it
// when not there), and whether it was (a test's own).
var fddsSazLearnFn = fddsLiveKnown

// fddsLiveKnown: the full sha of a commit of the capture's repository the mirror has or fetches.
func fddsLiveKnown(sha string) (string, bool) {
	if FddsSazRepo == "" {
		return "", false
	}
	l := &fddsLive
	l.mu.Lock()
	defer l.mu.Unlock()
	if _, err := fddsLiveGit(10*time.Second, "cat-file", "-e", sha+"^{commit}"); err != nil {
		if err := fddsLiveFetchLocked(sha); err != nil {
			return "", false
		}
	}
	full, err := fddsLiveGit(10*time.Second, "rev-parse", sha+"^{commit}")
	return full, err == nil
}

// fddsLiveStateFn: the state line at a commit, as the decoder prints it (a test's own).
var fddsLiveStateFn = fddsLiveState

// fddsLiveState: the state line at sha — the decoder's line (nnmj.StateLine) of the hand read from
// the mirror, its capture the newest of the commit's and its segments those on GitHub; "-" when it is
// not read.  The message that hands the commit to a conversation carries it, the line it would read
// with a tool call first: 12/31 02:10 a hand's first decision 4.0 answered 16.1 s after it, after the
// conversation's reads, played by the game at its timeout.
func fddsLiveState(sha string) string {
	h, full, err := fddsLiveHand(sha)
	if err != nil || h == nil {
		return "-"
	}
	files, err := fddsLiveGit(time.Minute, "ls-tree", "-r", "--name-only", full)
	if err != nil {
		return "-"
	}
	capture := ""
	for _, f := range strings.Split(files, "\n") {
		if i := strings.Index(f, "/"); i > 0 && strings.HasSuffix(f, ".saz") && f[:i] > capture {
			capture = f[:i]
		}
	}
	var mine []string
	for _, f := range strings.Split(files, "\n") {
		if strings.HasPrefix(f, capture+"/") {
			mine = append(mine, f)
		}
	}
	n, _ := fddsDirectLastOnGitHub(strings.Join(mine, "\n"))
	return nnmj.StateLine(capture, n, h.Events, h, "")
}
