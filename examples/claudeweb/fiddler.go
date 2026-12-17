package main

import (
	"context"
	"io"
	"log"
	"os"
	"path/filepath"
	"time"

	"google.golang.org/adk/v2/net/mail"
	"google.golang.org/adk/v2/net/nnmj"
)

// startFiddlerWatch: with EINSTEINOS_FIDDLER_TAP naming fiddler_tap (fiddler_dds), einsteinOS reads
// what Fiddler captures as it arrives on the DDS topics and writes each hand of 南宁麻将, a line an
// event, to EINSTEINOS_FIDDLER_LOG (default ~/.einsteinos/nnmj.log); with EINSTEINOS_SMTP_USER and
// EINSTEINOS_SMTP_PASS it mails each hand (EINSTEINOS_MAIL_EVERY, default 30s, while it is played).
// The tap is a DDS reader of its own: started late it is sent the history, and it is started again
// if it exits.  Nothing else in the kernel waits on it.
func startFiddlerWatch() {
	tap := os.Getenv("EINSTEINOS_FIDDLER_TAP")
	if tap == "" {
		return
	}
	path := os.Getenv("EINSTEINOS_FIDDLER_LOG")
	if path == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			log.Printf("[nnmj] no home for the log: %v", err)
			return
		}
		path = filepath.Join(home, ".einsteinos", "nnmj.log")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		log.Printf("[nnmj] %v", err)
		return
	}
	out, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		log.Printf("[nnmj] %v", err)
		return
	}
	every := 30 * time.Second
	if v := os.Getenv("EINSTEINOS_MAIL_EVERY"); v != "" {
		if d, err := time.ParseDuration(v); err == nil {
			every = d
		}
	}
	m, mailOn := mail.FromEnv()
	log.Printf("[nnmj] reading Fiddler's capture through %s, each hand to %s; mail %v", tap, path, mailOn)
	go nnmj.Tap(context.Background(), tap, nil, func(r io.Reader) error {
		w := &nnmj.Watcher{Out: out, Every: every}
		if mailOn {
			w.Mail = func(s, b string) error { return mail.Send(m, s, b) }
		}
		return w.Run(context.Background(), r)
	})
}
