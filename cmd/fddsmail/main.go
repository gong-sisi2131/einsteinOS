// fddsmail mails each answer pushed to the capture repository's answers branch a second or two after
// its push, from a machine of our own — not from GitHub Actions, whose runner took 13-20 s a mail
// (12/18 08:49-08:51: each answer on the branch 3-7 s after its segment, before the player's move,
// its mail out 20-30 s after the draw, after the move).
//
//	fddsmail [-every 1s] [-deadline 10s] [-test] REPOSITORY
//
// It reads the branch's newest commit (git ls-remote) every -every; when it moved, it fetches the
// branch's commits alone (no file of them: --filter=blob:none) into a cache, and mails the answers
// among them — each line the advice fddsgame wrote under the decision (建议 打 北风；摸到 八条；…),
// and the answer's time against its segment commit's (fetched alone, --filter=tree:0), in time or
// not — one mail a fetch.  The commits on the branch when it starts are not mailed.  The account is
// net/mail's (EINSTEINOS_SMTP_USER, _PASS, EINSTEINOS_MAIL_TO).
package main

import (
	"crypto/sha256"
	"encoding/hex"
	"flag"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"google.golang.org/adk/v2/net/mail"
)

var branch = "answers"

func main() {
	every := flag.Duration("every", time.Second, "between two reads of the branch's newest commit")
	deadline := flag.Duration("deadline", 10*time.Second, "an answer within this of its segment commit is in time")
	test := flag.Bool("test", false, "send one mail, to see the account and the way to the SMTP server, and exit")
	flag.Parse()
	repo := flag.Arg(0)
	if repo == "" {
		repo = os.Getenv("FDDS_REPO")
	}
	cfg, ok := mail.FromEnv()
	if repo == "" || !ok {
		fmt.Fprintln(os.Stderr, "usage: fddsmail [-every 1s] [-deadline 10s] REPOSITORY (or FDDS_REPO); EINSTEINOS_SMTP_USER, EINSTEINOS_SMTP_PASS")
		os.Exit(2)
	}
	if *test {
		if err := mail.Send(cfg, "fddsmail 测试", "fddsmail: the way from this machine to "+cfg.Addr+" works\n"); err != nil {
			fmt.Fprintln(os.Stderr, "fddsmail: test mail:", err)
			os.Exit(1)
		}
		fmt.Println("fddsmail: test mail sent to", cfg.To)
		return
	}
	w := &Watcher{Repo: repo, Cache: cacheDir(repo), Deadline: *deadline,
		Send: func(subject, body string) error { return mail.Send(cfg, subject, body) }}
	log.Printf("fddsmail: %s's %s read every %s, its answers mailed to %s", redact(repo), branch, *every, cfg.To)
	for {
		if err := w.Step(); err != nil {
			log.Printf("fddsmail: %v", err)
		}
		time.Sleep(*every)
	}
}

// Watcher holds the newest answers commit mailed so far.
type Watcher struct {
	Repo, Cache string
	Deadline    time.Duration
	Send        func(subject, body string) error
	last        string
	started     bool
}

// git runs a git command on the cache and is its standard output alone — git's warnings go to its
// standard error ("filtering not recognized by server") and are not the value read
func (w *Watcher) git(a ...string) (string, error) {
	cmd := exec.Command("git", append([]string{"--git-dir=" + w.Cache}, a...)...)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("git %s: %v: %s", a[0], err, strings.ReplaceAll(strings.TrimSpace(stderr.String()), w.Repo, "<repository>"))
	}
	return strings.TrimSpace(string(out)), nil
}

// Step reads the branch's newest commit and mails the answers that came since the last.
func (w *Watcher) Step() error {
	if _, err := os.Stat(w.Cache); err != nil {
		if out, err := exec.Command("git", "init", "-q", "--bare", w.Cache).CombinedOutput(); err != nil {
			return fmt.Errorf("git init: %v: %s", err, out)
		}
	}
	out, err := exec.Command("git", "ls-remote", w.Repo, "refs/heads/"+branch).Output()
	if err != nil {
		return fmt.Errorf("ls-remote: %v", err)
	}
	f := strings.Fields(string(out))
	if len(f) == 0 {
		return nil // no answers branch yet
	}
	head := f[0]
	if w.started && head == w.last {
		return nil
	}
	if _, err := w.git("fetch", "-q", "--filter=blob:none", w.Repo, "+refs/heads/"+branch+":refs/heads/"+branch); err != nil {
		return err
	}
	if !w.started { // what is there when it starts is not mailed
		w.started, w.last = true, head
		return nil
	}
	log, err := w.git("log", "--reverse", "--format=%cI%x1f%B%x1e", w.last+".."+head)
	if err != nil {
		return err
	}
	w.last = head
	var lines []string
	first := ""
	for _, c := range strings.Split(log, "\x1e") {
		at, msg, ok := strings.Cut(strings.TrimSpace(c), "\x1f")
		if !ok {
			continue
		}
		line, ok := w.answerLine(at, msg)
		if !ok {
			continue
		}
		lines = append(lines, line)
		if first == "" { // the advice's first clause, or the choice
			first, _, _ = strings.Cut(line, "｜")
			first, _, _ = strings.Cut(first, "；")
		}
	}
	if len(lines) == 0 {
		return nil
	}
	return w.Send(fmt.Sprintf("fdds %s（%d 个决策）", first, len(lines)), strings.Join(lines, "\n")+"\n")
}

// answerLine: an answer commit ("<sha> <choice>", the decision and the advice under it) as its mail
// line — the advice, or the choice when it has none — with its time against its segment commit's
func (w *Watcher) answerLine(at, msg string) (string, bool) {
	subj, body, _ := strings.Cut(msg, "\n")
	words := strings.Fields(subj)
	if len(words) < 2 || len(words[0]) < 7 || strings.Trim(words[0], "0123456789abcdef") != "" {
		return "", false
	}
	sha, choice := words[0], words[len(words)-1]
	advice := choice
	for _, l := range strings.Split(body, "\n") {
		if strings.HasPrefix(strings.TrimSpace(l), "建议") {
			advice = strings.TrimSpace(l)
			break
		}
	}
	took := "?s ?"
	segAt, err := w.commitTime(sha)
	if err != nil {
		log.Printf("fddsmail: %s: %v", sha[:7], err)
	}
	if err == nil {
		if a, err := time.Parse(time.RFC3339, at); err == nil {
			d := a.Sub(segAt)
			verdict := "按时"
			if d > w.Deadline {
				verdict = "超时"
			}
			took = fmt.Sprintf("%ds %s", int(d.Round(time.Second).Seconds()), verdict)
		}
	}
	return advice + "｜" + took, true
}

// commitTime: the segment commit's time, its commit object alone fetched (no tree, no file)
func (w *Watcher) commitTime(sha string) (time.Time, error) {
	s, err := w.git("log", "-1", "--format=%cI", sha)
	if err != nil {
		if _, err := w.git("fetch", "-q", "--filter=tree:0", "--depth=1", w.Repo, sha); err != nil {
			return time.Time{}, err
		}
		if s, err = w.git("log", "-1", "--format=%cI", sha); err != nil {
			return time.Time{}, err
		}
	}
	return time.Parse(time.RFC3339, s)
}

func cacheDir(repo string) string {
	base, err := os.UserCacheDir()
	if err != nil {
		base = os.TempDir()
	}
	sum := sha256.Sum256([]byte(repo))
	return filepath.Join(base, "fddsmail", hex.EncodeToString(sum[:6])+".git")
}

func redact(repo string) string {
	if i := strings.Index(repo, "@"); i >= 0 {
		if j := strings.Index(repo, "://"); j >= 0 && j < i {
			return repo[:j+3] + "<token>" + repo[i:]
		}
	}
	return repo
}
