// fddsrelay is PC1's git, kept connected: a local port that forwards git's protocol to GitHub over
// one open HTTPS/2 connection (net/ghfast.Relay), so that send_segments.ps1's `git push` of a
// segment, and any ls-remote or fetch, pay no SOCKS connect to SSR, no TCP and TLS handshakes and
// no credential helper — what a new git process does before it says a word.  It forwards the one
// repository named, with the token of its address, and nothing else.
//
//	fddsrelay -git-repo C:\…\dds_einsteinOS [-listen 127.0.0.1:8866] [-proxy socks5h://127.0.0.1:1080]
//
// git is pointed at what it prints (http://127.0.0.1:8866/<owner>/<repo>.git): send_segments.ps1
// -Relay does it, and falls back to origin when the relay is not there.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"time"

	"google.golang.org/adk/v2/cmd/internal/console"
	"google.golang.org/adk/v2/net/ghfast"
)

func main() {
	gitRepo := flag.String("git-repo", "", "PC1's clone of the capture repository (its origin and its http.proxy are used)")
	repo := flag.String("repo", os.Getenv("FDDS_REPO"), "the repository's address with the token (in place of -git-repo's origin)")
	proxy := flag.String("proxy", "", "SOCKS5/HTTP proxy to GitHub (default: the clone's http.proxy, else the environment's)")
	listen := flag.String("listen", "127.0.0.1:8866", "the address git is to be pointed at; keep it on this machine")
	keep := flag.Duration("keepalive", 20*time.Second, "between two requests that keep the connection open (0: none)")
	logFile := flag.String("log", "fddsrelay.log", "every request forwarded, appended here too")
	quiet := flag.Bool("quiet", false, "write only the slow and failed requests")
	flag.Parse()
	if *repo == "" && *gitRepo != "" {
		o, err := ghfast.GitOrigin(*gitRepo)
		if err != nil {
			log.Fatalf("fddsrelay: %s's origin: %v", *gitRepo, err)
		}
		*repo = o
	}
	if *repo == "" {
		fmt.Fprintln(os.Stderr, "usage: fddsrelay -git-repo <PC1's clone of the capture repository>")
		os.Exit(2)
	}
	if h, _, err := net.SplitHostPort(*listen); err != nil || (h != "127.0.0.1" && h != "localhost" && h != "::1") {
		log.Fatalf("fddsrelay: -listen %q: the relay holds a token and is for this machine only", *listen)
	}
	if *proxy == "" && *gitRepo != "" {
		*proxy = ghfast.GitProxy(*gitRepo)
	}
	console.DisableQuickEdit()
	// the line goes to the file at once and to the console from another goroutine: a console that
	// waits (a selection in its window, a full buffer) must not hold a push
	screen := make(chan string, 512)
	go func() {
		for line := range screen {
			fmt.Println(line)
		}
	}()
	say := func(s string) {
		line := time.Now().Format("15:04:05.000") + " " + s
		if f, err := os.OpenFile(*logFile, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644); err == nil {
			f.WriteString(line + "\n")
			f.Close()
		}
		select {
		case screen <- line:
		default:
		}
	}
	r, err := ghfast.NewRelay(*repo, ghfast.Options{Proxy: *proxy, RelayTrace: func(op string, first, total time.Duration, st int) {
		if *quiet && st == 200 && total < 3*time.Second {
			return
		}
		say(fmt.Sprintf("%-12s %5.2fs (answer began %5.2fs) %d", op, total.Seconds(), first.Seconds(), st))
	}})
	if err != nil {
		log.Fatalf("fddsrelay: %s", ghfast.Redact(err.Error()))
	}
	ln, err := net.Listen("tcp", *listen)
	if err != nil {
		log.Fatalf("fddsrelay: %v", err)
	}
	px := *proxy
	if px == "" {
		px = "none"
	}
	say(fmt.Sprintf("fddsrelay: %s/%s via %s; git is to push to %s", r.Owner, r.Repo, px, r.URL("http://"+ln.Addr().String())))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	srv := start(ctx, r, ln, *keep, say)
	<-ctx.Done()
	srv.Close()
	n, f := r.Stats()
	say(fmt.Sprintf("fddsrelay: %d requests forwarded, %d failed", n, f))
}

// start serves r on ln at once and opens the connection to GitHub after, so that /healthz answers
// while the first connection is being made (12/21 PC1: the sender asked it during the 15 s
// the connection took, got nothing, and pushed to origin); the connection is then kept open every
// keepalive.  It returns the server.
func start(ctx context.Context, r *ghfast.Relay, ln net.Listener, keepalive time.Duration, say func(string)) *http.Server {
	srv := &http.Server{Handler: r, ReadHeaderTimeout: 10 * time.Second}
	go func() {
		if err := srv.Serve(ln); err != nil && ctx.Err() == nil && err != http.ErrServerClosed {
			log.Fatalf("fddsrelay: %v", err)
		}
	}()
	go func() {
		if d, err := r.Warm(ctx); err != nil {
			say("fddsrelay: GitHub not reached yet (" + strings.TrimSpace(err.Error()) + "); the first push will open the connection")
		} else {
			say(fmt.Sprintf("fddsrelay: the connection to GitHub is open (%.1f s)", d.Seconds()))
		}
		if keepalive > 0 {
			r.Keepalive(ctx, keepalive)
		}
	}()
	return srv
}
