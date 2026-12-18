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
// net/mail's (EINSTEINOS_SMTP_USER, _PASS, EINSTEINOS_MAIL_TO).  A discard's line also says where the
// card is (net/mjlayout): 从左数第N张, and its slot's centre in the game window on the canvas PC1 sent
// with the segment, or FDDS_CANVAS (1726x971+85).
package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"time"

	"google.golang.org/adk/v2/net/fddsanswers"
	"google.golang.org/adk/v2/net/mail"
)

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
	w := &fddsanswers.Watcher{Repo: repo, Cache: fddsanswers.CacheDir(repo), Deadline: *deadline,
		Canvas: os.Getenv("FDDS_CANVAS"),
		Send:   func(subject, body string) error { return mail.Send(cfg, subject, body) }}
	log.Printf("fddsmail: %s's %s read every %s, its answers mailed to %s", fddsanswers.Redact(repo), fddsanswers.Branch, *every, cfg.To)
	for {
		if err := w.Step(); err != nil {
			log.Printf("fddsmail: %v", err)
		}
		time.Sleep(*every)
	}
}
