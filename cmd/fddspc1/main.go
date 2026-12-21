// fddspc1 is PC1's second window: each answer pushed to the capture repository's answers branch shown a
// second after its push, with where its card is in the game window as it is now — the window measured
// here (微乐*麻将*, WeChatAppEx's mini program: its client area less the mini program's own top bar) and
// the card placed by net/mjlayout, mjlean's specification in Go — with a semi-transparent Tiffany-blue
// disc over the advised card or button (碰, 过) for a few seconds, on top and passing the mouse through
// to the game — and with -calibrate a screenshot of
// the window with mjlayout's slots drawn on it, to see them fall on the cards. It reads the window's size
// takes screenshots and shows the disc; it sends the game no input.
//
//	fddspc1 -git-repo C:\…\dds_einsteinOS [-calibrate C:\…\calibrate]
package main

import (
	"context"
	"flag"
	"fmt"
	"image/png"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"google.golang.org/adk/v2/cmd/internal/console"
	"google.golang.org/adk/v2/net/fddsanswers"
	"google.golang.org/adk/v2/net/ghfast"
	"google.golang.org/adk/v2/net/mjlayout"
)

func main() {
	gitRepo := flag.String("git-repo", "", "PC1's clone of the capture repository (its origin is watched)")
	repo := flag.String("repo", "", "the capture repository's URL (in place of -git-repo)")
	window := flag.String("window", "微乐*麻将*", "the game window's title (a filepath.Match pattern)")
	titlebar := flag.Float64("titlebar", 85, "the mini program's own top bar inside the window, pixels")
	calibrate := flag.String("calibrate", "", "a directory for a screenshot of the window with the slots drawn, each discard")
	marker := flag.Duration("marker", 3*time.Second, "how long the Tiffany-blue disc stays on the advised card or button (0: none)")
	every := flag.Duration("every", 500*time.Millisecond, "between two reads of the answers branch")
	logFile := flag.String("log", "fddspc1.log", "every line shown, appended here too")
	fast := flag.Bool("fast", true, "read the answers branch over one kept connection to api.github.com (net/ghfast): 0.5 s a read with an answer in it where git's ls-remote and fetch were 3.5 s through SSR; git when it fails")
	proxy := flag.String("proxy", "", "-fast's proxy to GitHub (default: the clone's http.proxy, else the environment's)")
	flag.Parse()
	console.DisableQuickEdit() // a click in this window must not hold the next answer
	if *repo == "" && *gitRepo != "" {
		out, err := exec.Command("git", "-C", *gitRepo, "remote", "get-url", "origin").Output()
		if err != nil {
			log.Fatalf("fddspc1: %s's origin: %v", *gitRepo, err)
		}
		*repo = strings.TrimSpace(string(out))
	}
	if *repo == "" {
		fmt.Fprintln(os.Stderr, "usage: fddspc1 -git-repo <PC1's clone of the capture repository> [-calibrate dir]")
		os.Exit(2)
	}
	say := func(s string) {
		line := time.Now().Format("15:04:05") + " " + s
		fmt.Println(line)
		if f, err := os.OpenFile(*logFile, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644); err == nil {
			f.WriteString(line + "\n")
			f.Close()
		}
	}
	live := func() string {
		w, h, ok := clientSize(*window)
		if !ok || w <= 0 || float64(h) <= *titlebar {
			return ""
		}
		return fmt.Sprintf("%dx%g+%g", w, float64(h)-*titlebar, *titlebar)
	}
	// NoTiming: the line and the marker at once, with no fetch of the segment commit for a time the
	// mail gives anyway (12/18 20:46-20:51 the answers came here 20-80 s late, a fetch for each)
	w := &fddsanswers.Watcher{Repo: *repo, Cache: fddsanswers.CacheDir(*repo), Deadline: 10 * time.Second, Live: live, NoTiming: true,
		Send: func(_, body string) error {
			for _, l := range strings.Split(strings.TrimSpace(body), "\n") {
				say(l)
			}
			return nil
		}}
	if *fast {
		px := *proxy
		if px == "" && *gitRepo != "" {
			px = ghfast.GitProxy(*gitRepo)
		}
		if api, err := ghfast.New(*repo, ghfast.Options{Proxy: px}); err != nil {
			say("fddspc1: -fast off, git reads: " + ghfast.Redact(err.Error()))
		} else {
			w.API = api
			go func() { // the connection open before the first read, and kept open
				for {
					ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
					api.Warm(ctx)
					cancel()
					time.Sleep(25 * time.Second)
				}
			}()
			say("fddspc1: the answers read over one kept connection (git when it fails)")
		}
	}
	if *calibrate != "" {
		os.MkdirAll(*calibrate, 0o755)
	}
	w.Each = func(a fddsanswers.Answer) {
		// the advised action marked where it is in the window as it is now: a disc over the card to
		// discard, or over 碰 or 过 — shown, not clicked
		if *marker > 0 {
			if x, y, r, ok := target(a, live()); ok {
				if ox, oy, ok := clientOrigin(*window); ok {
					showMarker(ox+int(x), oy+int(y), int(r), *marker)
				}
			}
		}
		if *calibrate != "" && a.Pending == "discard" {
			if err := calibrateShot(*window, *titlebar, a, *calibrate); err != nil {
				say("calibrate: " + err.Error())
			}
		}
	}
	say(fmt.Sprintf("fddspc1: the answers of %s shown here, the card placed on %s as it is now", fddsanswers.Redact(*repo), *window))
	for {
		if err := w.Step(); err != nil {
			say(err.Error())
		}
		time.Sleep(*every)
	}
}

// calibrateShot: the window now, the slots of a's hand drawn on it (net/mjlayout.Overlay), as
// seq<N>_overlay.png in dir
func calibrateShot(window string, titlebar float64, a fddsanswers.Answer, dir string) error {
	img, err := screenshot(window)
	if err != nil {
		return err
	}
	n := len(a.Hand)
	ov := mjlayout.Overlay(img, n, mjlayout.MeldsOf(n), mjlayout.MeldWidthGuess, titlebar, nil, nil)
	f, err := os.Create(filepath.Join(dir, fmt.Sprintf("seq%s_overlay.png", a.Seq)))
	if err != nil {
		return err
	}
	defer f.Close()
	return png.Encode(f, ov)
}
