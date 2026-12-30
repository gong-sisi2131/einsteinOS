package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"google.golang.org/adk/v2/kernel"
	"google.golang.org/adk/v2/net/mail"
	"google.golang.org/adk/v2/net/nnmj"
)

// startFiddlerWatch: with EINSTEINOS_FIDDLER_TAP naming fiddler_tap (fiddler_dds), the kernel's fdds
// device takes Fiddler's capture off the DDS topics and frames it at 5 Hz on the kernel clock
// (kernel/fdds.go).  One reader of the device writes each frame's events, a line each, to
// EINSTEINOS_FIDDLER_LOG (default ~/.einsteinos/nnmj.log); with EINSTEINOS_SMTP_USER and
// EINSTEINOS_SMTP_PASS each settled hand is mailed (net/mail).  /fdds says the device's state.
func startFiddlerWatch() {
	startSazWatch()
	tap := os.Getenv("EINSTEINOS_FIDDLER_TAP")
	if tap == "" {
		return
	}
	path := os.Getenv("EINSTEINOS_FIDDLER_LOG")
	if path == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			log.Printf("[fdds] no home for the log: %v", err)
			return
		}
		path = filepath.Join(home, ".einsteinos", "nnmj.log")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		log.Printf("[fdds] %v", err)
		return
	}
	out, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		log.Printf("[fdds] %v", err)
		return
	}
	// EINSTEINOS_FDDS_REVIEW=1: a judge conversation reviews each settled hand, cut at 10 s from its
	// fork (kernel/fdds_conv.go), before the hand is mailed
	kernel.FddsReview = os.Getenv("EINSTEINOS_FDDS_REVIEW") == "1"
	// EINSTEINOS_FDDS_SHADOW=1: a conversation decides at each of this player's decision points
	// within 10 s, held back until the hand is settled (kernel/fdds_shadow.go)
	kernel.FddsShadow = os.Getenv("EINSTEINOS_FDDS_SHADOW") == "1"
	m, mailOn := mail.FromEnv()
	if mailOn {
		kernel.FddsDigest = func(s, b string) error { return mail.Send(m, s, b) }
	}
	log.Printf("[fdds] Fiddler's capture through %s at %d Hz, each event to %s; each settled hand mailed: %v, reviewed within %s: %v",
		tap, kernel.FddsHz, path, mailOn, kernel.FddsConvDeadline, kernel.FddsReview)
	id := kernel.FddsOpen()
	go func() {
		for {
			f, ok := kernel.FddsRead(id)
			if !ok {
				return
			}
			var b strings.Builder
			for _, e := range f.Events {
				if l := nnmj.Line(e); l != "" {
					fmt.Fprintf(&b, "%s\n", l)
				}
			}
			out.WriteString(b.String())
		}
	}()
	go kernel.FddsAttach(context.Background(), tap)
}

// startSazWatch: with EINSTEINOS_FDDS_SAZ_REPO naming the repository PC1 pushes the capture to, as
// SSH reaches it (git@github.com:<owner>/<name>.git), each commit pushed starts a decision
// conversation that fetches the segments in its sandbox (kernel/fdds_saz.go) — this machine reads
// the commit's name alone.  EINSTEINOS_FDDS_SAZ_KEY: the deploy key; EINSTEINOS_FDDS_SAZ_URL: the
// repository as the conversation fetches it.  The decisions are mailed with EINSTEINOS_SMTP_*.
func startSazWatch() {
	kernel.FddsSazRepo = os.Getenv("EINSTEINOS_FDDS_SAZ_REPO")
	if kernel.FddsSazRepo == "" {
		return
	}
	kernel.FddsSazKey = os.Getenv("EINSTEINOS_FDDS_SAZ_KEY")
	kernel.FddsSazURL = os.Getenv("EINSTEINOS_FDDS_SAZ_URL")
	if b := os.Getenv("EINSTEINOS_FDDS_SAZ_BRANCH"); b != "" {
		kernel.FddsSazBranch = b
	}
	for _, e := range []struct {
		name string
		to   *string
	}{{"EINSTEINOS_FDDS_DECODER", &kernel.FddsSazDecoder}, {"EINSTEINOS_FDDS_DECODER_SHA256", &kernel.FddsSazDecoderSHA256}, {"EINSTEINOS_FDDS_ANSWER_BRANCH", &kernel.FddsSazAnswerBranch}} {
		if v := os.Getenv(e.name); v != "" {
			*e.to = v
		}
	}
	// EINSTEINOS_FDDS_SAMPLE: the file each conversation of the pool is given before the game starts
	// (1215_majiang.saz); EINSTEINOS_FDDS_POOL_N: how many (3).  With no sample there is no pool.
	kernel.FddsSazSamplePath = os.Getenv("EINSTEINOS_FDDS_SAMPLE")
	if n, err := strconv.Atoi(os.Getenv("EINSTEINOS_FDDS_POOL_N")); err == nil && n > 0 {
		kernel.FddsSazPoolN = n
	}
	// EINSTEINOS_FDDS_LAYERS: the layers' git repository on this machine (/root/shared-storage/
	// fdds_layers): between hands the next layer is made here, in a hand the newest runs on each
	// commit and its line is pushed to EINSTEINOS_FDDS_LAYER_BRANCH (layers) for the decoder's
	// layer= (kernel/fdds_layers.go).  Unset: no layers, layer=- in every line.
	kernel.FddsLayersDir = os.Getenv("EINSTEINOS_FDDS_LAYERS")
	if b := os.Getenv("EINSTEINOS_FDDS_LAYER_BRANCH"); b != "" {
		kernel.FddsLayerBranch = b
	}
	if m, ok := mail.FromEnv(); ok {
		kernel.FddsDigest = func(s, b string) error { return mail.Send(m, s, b) }
	}
	// EINSTEINOS_FDDS_FEED: the loopback address each answer taken is sent on at once, with the state
	// it was made for (kernel/fdds_feed.go) — PC1 reaches it through `ssh -L`; "off": no feed.
	if a := os.Getenv("EINSTEINOS_FDDS_FEED"); a == "off" {
		kernel.FddsFeedAddr = ""
	} else if a != "" {
		kernel.FddsFeedAddr = a
	}
	if err := kernel.FddsFeedStart(); err != nil {
		log.Printf("fdds feed: %v", err)
	}
	go kernel.FddsSazWatch(context.Background())
}
