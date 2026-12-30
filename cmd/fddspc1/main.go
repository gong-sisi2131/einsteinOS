package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"image/jpeg"
	"image/png"
	"log"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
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
	marker := flag.Duration("marker", defaultMarker, "how long the Tiffany-blue disc stays on the advised card or button, at most — the next disc replaces it (0: none)")
	every := flag.Duration("every", 500*time.Millisecond, "between two reads of the answers branch")
	logFile := flag.String("log", "fddspc1.log", "every line shown, appended here too")
	jsonl := flag.String("jsonl", "", "one JSON line an answer with everything its marker's place was computed from and where it went (default: the -log file's name with .jsonl)")
	fast := flag.Bool("fast", true, "read the answers branch over one kept connection to api.github.com (net/ghfast): 0.5 s a read with an answer in it where git's ls-remote and fetch were 3.5 s through SSR; git when it fails")
	proxy := flag.String("proxy", "", "-fast's proxy to GitHub (default: the clone's http.proxy, else the environment's)")
	feed := flag.String("feed", "http://127.0.0.1:8867/answers", "the kernel's feed of answers as it takes them, through ssh -L (kernel/fdds_feed.go): marked at once, the answers branch read as before beside it; empty: none")
	segs := flag.String("segs", filepath.Join("..", "fdds"), "the captures' folder Fiddler seals segments in (Captures\\fdds): the newest capture's segments sent straight to the kernel through the feed's tunnel (POST /segments), its plan's answers then shown within a second; empty: none")
	tunnel := flag.String("tunnel", "", "an ssh host (tokyo) the feed's port is forwarded from — ssh -N -L <port>:127.0.0.1:<port> <host>, run here and again when it drops; empty: none (forward it yourself)")
	flag.Parse()
	console.DisableQuickEdit()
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
	if *jsonl == "" {
		*jsonl = strings.TrimSuffix(*logFile, ".log") + ".jsonl"
	}
	record := func(v any) {
		b, err := json.Marshal(v)
		if err != nil {
			return
		}
		if f, err := os.OpenFile(*jsonl, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644); err == nil {
			f.Write(append(b, '\n'))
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
			go func() {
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
	// one disc a decision: the feed's answer marked at once, the same answer read from the answers
	// branch later not marked again (12/30: the branch 2.8-5.6 s behind the answer taken)
	firstTime := newOnce()
	var mark func(a fddsanswers.Answer)
	w.Each = func(a fddsanswers.Answer) {
		if !shownOnPC1(a) { // a conversation's own push: kept on the branch for the record, no disc
			say(fmt.Sprintf("（记录）%s %s：对话自己推的答案，不标", a.Seq, a.Choice))
			return
		}
		if firstTime(a) {
			mark(a)
		}
	}
	if *tunnel != "" && *feed != "" {
		go holdTunnel(*tunnel, *feed, say)
	}
	if *feed != "" && *segs != "" {
		go fddsanswers.PostSegments(context.Background(), *segs, segmentsURL(*feed), 100*time.Millisecond, say)
	}
	if *feed != "" {
		go fddsanswers.Feed(context.Background(), *feed, func(a fddsanswers.Answer, took float64) {
			if firstTime(a) {
				say(fmt.Sprintf("建议 %s（%s %s，来自 kernel，取到后 %.1fs）", a.Choice, a.Seq, a.Kind, took))
				mark(a)
			}
		}, say)
	}
	mark = func(a fddsanswers.Answer) {
		// the advised action marked where it is in the window as it is now: a disc over the card to
		// discard, or over 碰 or 过 — shown, not clicked.  Each answer leaves one line in -jsonl with
		// what its place was computed from (the canvas as measured, the client area and its place on
		// the screen, the slot's bounds) and where the disc went, and with -calibrate a picture of the
		// window and 150 px around it a moment after the disc is up, the disc in it
		rec := placeRecord{T: time.Now().Format("15:04:05.000"), Seq: a.Seq, Kind: a.Kind, Choice: a.Choice, Pending: a.Pending, Drawn: a.Drawn, Hand: a.Hand, Marker: *marker > 0}
		rec.Canvas = live()
		cw, ch, haveSize := clientSize(*window)
		ox, oy, haveOrigin := clientOrigin(*window)
		rec.Client = clientRec{W: cw, H: ch, OX: ox, OY: oy, Found: haveSize && haveOrigin}
		rec.Titlebar = *titlebar
		vx, vy, vw, vh := virtualScreen()
		rec.Screen = [4]int{vx, vy, vw, vh}
		l, ok := locate(a, rec.Canvas)
		rec.Located = ok
		if ok {
			rec.Loc = &l
			rec.Screen2 = [3]int{ox + int(l.X), oy + int(l.Y), int(l.R)}
			rec.InClient = l.X >= 0 && l.X <= float64(cw) && l.Y >= 0 && l.Y <= float64(ch)
		}
		if *marker > 0 && ok && haveOrigin {
			showMarker(ox+int(l.X), oy+int(l.Y), int(l.R), *marker)
			rec.Shown = true
		}
		if *calibrate != "" && ok && haveOrigin && haveSize {
			name := fmt.Sprintf("%s_seq%s_marker.jpg", strings.ReplaceAll(rec.T[:8], ":", ""), a.Seq)
			rec.Shot = &shotRec{File: name, X: ox - 150, Y: oy - 150, W: cw + 300, H: ch + 300}
			go func(sr shotRec) {
				time.Sleep(350 * time.Millisecond) // the disc is up
				if err := markerShot(sr, vx, vy, vw, vh, filepath.Join(*calibrate, sr.File)); err != nil {
					say("marker shot: " + err.Error())
				}
			}(*rec.Shot)
		}
		record(rec)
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

func calibrateShot(window string, titlebar float64, a fddsanswers.Answer, dir string) error {
	img, err := screenshot(window)
	if err != nil {
		return err
	}
	n := len(a.Hand)
	ov := mjlayout.Overlay(img, n, mjlayout.MeldsOf(n), mjlayout.MeldWidthGuess, titlebar, nil, nil)
	f, err := os.Create(filepath.Join(dir, fmt.Sprintf("%s_seq%s_overlay.png", time.Now().Format("150405"), a.Seq)))
	if err != nil {
		return err
	}
	defer f.Close()
	return png.Encode(f, ov)
}

// placeRecord is one -jsonl line: an answer, what its marker's place was computed from, and where the
// disc went.  Loc is in client pixels (the titlebar in them); Screen2 is x, y, radius on the screen.
type placeRecord struct {
	T        string    `json:"t"`
	Seq      string    `json:"seq"`
	Kind     string    `json:"kind"`
	Choice   string    `json:"choice"`
	Pending  string    `json:"pending"`
	Drawn    string    `json:"drawn"`
	Hand     []string  `json:"hand"`
	Canvas   string    `json:"canvas"` // as measured now: WxH+titlebar; empty: no window
	Titlebar float64   `json:"titlebar"`
	Client   clientRec `json:"client"`
	Screen   [4]int    `json:"virtual_screen"` // x, y, w, h of the whole desktop
	Located  bool      `json:"located"`
	Loc      *loc      `json:"loc,omitempty"`
	Screen2  [3]int    `json:"disc_screen,omitempty"`
	InClient bool      `json:"in_client"`
	Marker   bool      `json:"marker_on"`
	Shown    bool      `json:"shown"`
	Shot     *shotRec  `json:"shot,omitempty"`
}

type clientRec struct {
	W, H, OX, OY int
	Found        bool
}

// shotRec: the picture's file and the screen rectangle it shows
type shotRec struct {
	File       string
	X, Y, W, H int
}

// markerShot saves the screen region of sr, as much of it as the desktop has, as a JPEG
func markerShot(sr shotRec, vx, vy, vw, vh int, path string) error {
	x0, y0, x1, y1 := max(sr.X, vx), max(sr.Y, vy), min(sr.X+sr.W, vx+vw), min(sr.Y+sr.H, vy+vh)
	img, err := screenRegion(x0, y0, x1-x0, y1-y0, true)
	if err != nil {
		return err
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return jpeg.Encode(f, img, &jpeg.Options{Quality: 80})
}

// newOnce: true the first time an answer (its decision and choice, or its commit and choice when the
// decision is not known) is seen, from the feed or the answers branch, false every time after — one
// disc a decision.
func newOnce() func(fddsanswers.Answer) bool {
	var mu sync.Mutex
	shown := map[string]bool{}
	return func(a fddsanswers.Answer) bool {
		mu.Lock()
		defer mu.Unlock()
		// by the decision when it is known (<deal>.<seq> <kind>): the plan's answer sent at PC1's segment
		// has no commit yet (pc1:<capture>:<seq>), the same answer read with its commit later is the same
		// decision and its disc
		k := a.Sha + " " + a.Choice
		if a.Seq != "" && a.Kind != "" {
			k = a.Seq + " " + a.Kind + " " + a.Choice
		}
		if shown[k] {
			return false
		}
		shown[k] = true
		return true
	}
}

// tunnelArgs: ssh's arguments forwarding the feed's port from host to here, the port the feed's URL
// names (8867 when it names none): exit if the port cannot be forwarded, keep the line alive.
func tunnelArgs(host, feed string) ([]string, error) {
	u, err := url.Parse(feed)
	if err != nil {
		return nil, err
	}
	port := u.Port()
	if port == "" {
		port = "8867"
	}
	return []string{"-N", "-o", "ExitOnForwardFailure=yes", "-o", "ServerAliveInterval=15", "-o", "ServerAliveCountMax=2",
		"-L", port + ":127.0.0.1:" + port, host}, nil
}

// holdTunnel runs ssh forwarding the feed from host, again two seconds after it ends, for as long as
// fddspc1 runs: the feed reaches PC1 with nothing else to start.
func holdTunnel(host, feed string, say func(string)) {
	args, err := tunnelArgs(host, feed)
	if err != nil {
		say("fddspc1: -tunnel: " + err.Error())
		return
	}
	for {
		say("fddspc1: the feed forwarded from " + host + ": ssh " + strings.Join(args, " "))
		out, err := exec.Command("ssh", args...).CombinedOutput()
		say(fmt.Sprintf("fddspc1: the tunnel to %s ended (%v) %s; again in 2s", host, err, strings.TrimSpace(string(out))))
		time.Sleep(2 * time.Second)
	}
}

// segmentsURL: where the kernel takes PC1's segments — the feed's address, /segments for /answers.
func segmentsURL(feed string) string {
	if u, err := url.Parse(feed); err == nil {
		u.Path = "/segments"
		u.RawQuery = ""
		return u.String()
	}
	return strings.TrimSuffix(feed, "/answers") + "/segments"
}

// shownOnPC1: an answer is marked when the kernel pushed it (by: kernel) — the answer it took and
// showed first, first come first served; a conversation's own -choice from its sandbox (by:
// conversation, or no by: line) is not: 12/30 10:35-10:39 the conversation's own pushes came after the
// plan's answers and their discs took the plan's place; the person, 12/30: 改了继续跑.
func shownOnPC1(a fddsanswers.Answer) bool { return a.By == "kernel" }

// defaultMarker: a disc stays up past the game's timeout (11-13 s) unless the next disc replaces it
// first (oneDisc) — not 3 s: 12/30 20:58-21:01 (PC1) the plan's answers came on the feed 0.0 s after
// their decisions, each disc was gone 3 s later, and the player waited to the last 1-2 s and played by
// the branch's text line 9-12 s after; the person, 12/30: 已经每次等到最后一两秒了，还没来决策.
const defaultMarker = 15 * time.Second
