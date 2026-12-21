// ghfastbench measures what a segment push and an answer read cost on one kept-open API connection
// against what git does, on a real repository, with temporary branches it deletes after.  With
// -delay the connection (and git's) goes through a SOCKS5 proxy that holds each chunk for that long
// each way, to stand in for SSR's link.
//
//	ghfastbench -repo https://<user>:<token>@github.com/<owner>/<repo> [-n 8] [-delay 150ms]
package main

import (
	"context"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"google.golang.org/adk/v2/net/ghfast"
)

var tmp = "fast-test-"

func main() {
	repo := flag.String("repo", os.Getenv("FDDS_REPO"), "the capture repository's address, with the token (or GITHUB_TOKEN)")
	n := flag.Int("n", 8, "rounds of each")
	delay := flag.Duration("delay", 0, "one-way delay of the link in front of GitHub (0: none)")
	size := flag.Int("size", 1800, "bytes of each segment")
	skipGit := flag.Bool("skip-git", false, "no git arms")
	skipAPI := flag.Bool("skip-api", false, "no API arms")
	flag.Parse()
	if *repo == "" {
		fmt.Fprintln(os.Stderr, "usage: ghfastbench -repo <address with token>")
		os.Exit(2)
	}
	proxy := ""
	if *delay > 0 {
		addr, stop, err := delayProxy(*delay)
		if err != nil {
			fatal(err)
		}
		defer stop()
		proxy = "socks5h://" + addr
		fmt.Printf("link: %s one way, %s round trip, +%s for each connect\n", *delay, 2**delay, 2**delay)
	}
	var trace []string
	c, err := ghfast.New(*repo, ghfast.Options{Proxy: proxy, MaxPerMin: 70, Trace: func(op string, d time.Duration, st int) {
		trace = append(trace, fmt.Sprintf("%s %dms %d", op, d.Milliseconds(), st))
	}})
	if err != nil {
		fatal(err)
	}
	ctx := context.Background()
	branches := []string{tmp + "main", tmp + "hand", tmp + "answers", tmp + "gmain", tmp + "ghand", tmp + "rmain", tmp + "rhand"}
	defer func() {
		for _, b := range branches {
			if err := c.DeleteRef(ctx, b); err != nil {
				fmt.Println("cleanup:", err)
			}
		}
		fmt.Println("temporary branches deleted")
	}()

	t0 := time.Now()
	if err := c.Warm(ctx); err != nil {
		fatal(err)
	}
	fmt.Printf("\nthe connection opened (TCP, SOCKS, TLS, HTTP/2, first request): %v\n", time.Since(t0).Round(time.Millisecond))
	t0 = time.Now()
	if err := c.Warm(ctx); err != nil {
		fatal(err)
	}
	fmt.Printf("one request on it after: %v\n", time.Since(t0).Round(time.Millisecond))

	base, err := c.RefOID(ctx, "main")
	if err != nil || base == "" {
		fatal(fmt.Errorf("main: %q %v", base, err))
	}
	for _, b := range branches {
		c.DeleteRef(ctx, b)
		if err := c.SetRef(ctx, b, base); err != nil {
			fatal(err)
		}
	}

	seg := func(i int) []byte {
		b := make([]byte, *size)
		for k := range b {
			b[k] = byte(i*31 + k*7)
		}
		return b
	}

	if !*skipAPI {
		// the sender's step: a commit with the segment on main, then hand moved to it
		var commitD, handD, totalD []time.Duration
		for i := 0; i < *n; i++ {
			t := time.Now()
			oid, err := c.CommitFiles(ctx, tmp+"main", fmt.Sprintf("fiddler-test s0000/seg%06d.saz canvas=1726x971+85", i), []ghfast.File{{Path: fmt.Sprintf("speedtest/s0000/seg%06d.saz", i), Data: seg(i)}})
			if err != nil {
				fatal(err)
			}
			t1 := time.Since(t)
			if err := c.SetRef(ctx, tmp+"hand", oid); err != nil {
				fatal(err)
			}
			commitD, handD, totalD = append(commitD, t1), append(handD, time.Since(t)-t1), append(totalD, time.Since(t))
			time.Sleep(300 * time.Millisecond)
		}
		fmt.Printf("\nAPI, one kept connection — a segment's commit on main, then hand moved to it (%d rounds)\n", *n)
		report("  commit on main", commitD)
		report("  hand moved    ", handD)
		report("  both          ", totalD)

		// the answers' read: how long after a commit is made is it seen by a conditional read
		var vis []time.Duration
		var notMod []time.Duration
		for i := 0; i < *n; i++ {
			if _, _, err := c.Commits(ctx, tmp+"answers", 30); err != nil {
				fatal(err)
			}
			oid, err := c.CommitFiles(ctx, tmp+"answers", fmt.Sprintf("%040x 8p\n\ndecision t %d discard 8p\nstate pending=discard drawn=- hand=[1m 2m]", i, i), []ghfast.File{{Path: "speedtest/a.txt", Data: []byte(fmt.Sprint(i))}})
			if err != nil {
				fatal(err)
			}
			t := time.Now()
			for {
				cs, changed, err := c.Commits(ctx, tmp+"answers", 30)
				if err != nil {
					fatal(err)
				}
				if changed && len(cs) > 0 && cs[0].SHA == oid {
					break
				}
				if time.Since(t) > 20*time.Second {
					fmt.Println("  not seen within 20 s!")
					break
				}
				time.Sleep(50 * time.Millisecond)
			}
			vis = append(vis, time.Since(t))
			t = time.Now()
			if _, changed, err := c.Commits(ctx, tmp+"answers", 30); err != nil || changed {
				fmt.Println("  second read was not a 304:", changed, err)
			}
			notMod = append(notMod, time.Since(t))
			time.Sleep(200 * time.Millisecond)
		}
		fmt.Printf("\nAPI — an answer commit seen by a read every 50 ms, from its commit's return (%d rounds)\n", *n)
		report("  until seen    ", vis)
		report("  a 304 read    ", notMod)

	}
	if !*skipGit {
		gitArm("git, a new process each (as it is now)", *repo, proxy, tmp+"gmain", tmp+"ghand", *n, *size, "")
		var rtrace []string
		r, err := ghfast.NewRelay(*repo, ghfast.Options{Proxy: proxy, RelayTrace: func(op string, first, total time.Duration, st int) {
			rtrace = append(rtrace, fmt.Sprintf("%s first %dms total %dms %d", op, first.Milliseconds(), total.Milliseconds(), st))
		}})
		if err != nil {
			fatal(err)
		}
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			fatal(err)
		}
		go http.Serve(ln, r)
		d, err := r.Warm(ctx)
		if err != nil {
			fatal(err)
		}
		fmt.Printf("\nthe relay's connection opened: %v\n", d.Round(time.Millisecond))
		gitArm("git through the relay (one kept connection)", r.URL("http://"+ln.Addr().String()), "", tmp+"rmain", tmp+"rhand", *n, *size, *repo)
		if os.Getenv("TRACE") != "" {
			fmt.Println("\nrelay requests:\n  " + strings.Join(rtrace, "\n  "))
		}
	}
	if os.Getenv("TRACE") != "" {
		fmt.Println("\nrequests:\n  " + strings.Join(trace, "\n  "))
	}
}

func report(name string, d []time.Duration) {
	s := append([]time.Duration(nil), d...)
	sort.Slice(s, func(i, j int) bool { return s[i] < s[j] })
	var sum time.Duration
	for _, x := range s {
		sum += x
	}
	r := func(x time.Duration) time.Duration { return x.Round(time.Millisecond) }
	fmt.Printf("%s  median %v  min %v  max %v  mean %v\n", name, r(s[len(s)/2]), r(s[0]), r(s[len(s)-1]), r(sum/time.Duration(len(s))))
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "ghfastbench:", err)
	os.Exit(1)
}

// gitArm: n rounds of add, commit and a push of main and hand together by git, then n looks at the
// answers branch; remote is where git pushes (the repository's address, or a relay's); cloneFrom is
// the repository's address when remote is a relay (the clone is made direct)
func gitArm(title, remote, proxy, bMain, bHand string, n, size int, cloneFrom string) {
	if cloneFrom == "" {
		cloneFrom = remote
	}
	dir, _ := os.MkdirTemp("", "ghfastbench")
	defer os.RemoveAll(dir)
	w := filepath.Join(dir, "w")
	if out, err := exec.Command("git", "clone", "-q", "--depth", "1", "--no-tags", "-b", bMain, cloneFrom, w).CombinedOutput(); err != nil {
		fatal(fmt.Errorf("clone: %v: %s", err, strings.ReplaceAll(string(out), cloneFrom, "<repo>")))
	}
	hide := func(s string) string {
		return strings.ReplaceAll(strings.ReplaceAll(s, remote, "<remote>"), cloneFrom, "<repo>")
	}
	git := func(a ...string) (string, error) {
		args := []string{"-C", w, "-c", "user.name=fdds", "-c", "user.email=fdds@localhost"}
		if proxy != "" {
			args = append(args, "-c", "http.proxy="+proxy)
		}
		out, err := exec.Command("git", append(args, a...)...).CombinedOutput()
		return strings.TrimSpace(string(out)), err
	}
	var addD, comD, pushD, all []time.Duration
	for i := 0; i < n; i++ {
		os.MkdirAll(filepath.Join(w, "speedtest", "s0000"), 0o755)
		b := make([]byte, size)
		for k := range b {
			b[k] = byte(i*31 + k*7)
		}
		os.WriteFile(filepath.Join(w, "speedtest", "s0000", fmt.Sprintf("seg%06d.saz", i)), b, 0o644)
		t := time.Now()
		if out, err := git("add", "--", "speedtest"); err != nil {
			fatal(fmt.Errorf("add: %s", out))
		}
		t1 := time.Since(t)
		if out, err := git("commit", "-q", "-m", fmt.Sprintf("fiddler-test s0000/seg%06d.saz canvas=1726x971+85", i)); err != nil {
			fatal(fmt.Errorf("commit: %s", out))
		}
		t2 := time.Since(t)
		if out, err := git("push", "-q", "--atomic", remote, "HEAD:"+bMain, "+HEAD:refs/heads/"+bHand); err != nil {
			fatal(fmt.Errorf("push: %s", hide(out)))
		}
		addD, comD, pushD, all = append(addD, t1), append(comD, t2-t1), append(pushD, time.Since(t)-t2), append(all, time.Since(t))
		time.Sleep(300 * time.Millisecond)
	}
	fmt.Printf("\n%s — add, commit, push of main and hand together (%d rounds)\n", title, n)
	report("  add           ", addD)
	report("  commit        ", comD)
	report("  push          ", pushD)
	report("  all           ", all)
	var lsD, fetchD []time.Duration
	for i := 0; i < n; i++ {
		t := time.Now()
		if out, err := git("ls-remote", remote, "refs/heads/"+tmp+"answers"); err != nil {
			fatal(fmt.Errorf("ls-remote: %s", hide(out)))
		}
		lsD = append(lsD, time.Since(t))
		t = time.Now()
		if out, err := git("fetch", "-q", "--filter=blob:none", remote, "+refs/heads/"+tmp+"answers:refs/heads/"+tmp+"answers"); err != nil {
			fatal(fmt.Errorf("fetch: %s", hide(out)))
		}
		fetchD = append(fetchD, time.Since(t))
	}
	fmt.Printf("%s — a look at the answers branch: ls-remote, and a fetch\n", title)
	report("  ls-remote     ", lsD)
	report("  fetch         ", fetchD)
}
