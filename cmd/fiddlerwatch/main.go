// fiddlerwatch: einsteinOS's reader of what Fiddler captures, on its own (the claudeweb REPL starts
// the same when EINSTEINOS_FIDDLER_TAP is set).  It runs fiddler_tap — a reader of the fiddler_dds
// topics — and prints each hand of 南宁麻将 as it is played; with EINSTEINOS_SMTP_USER and
// EINSTEINOS_SMTP_PASS set it mails each hand (net/mail).
//
//	fiddlerwatch -tap /root/fiddler-dds/build/fiddler_tap [-every 30s] [-events]
//	fiddlerwatch -in records.bin [-events]      records from a file (fiddler_tap's output, saved)
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"google.golang.org/adk/v2/net/fiddler"
	"google.golang.org/adk/v2/net/mail"
	"google.golang.org/adk/v2/net/nnmj"
)

func main() {
	tap := flag.String("tap", os.Getenv("EINSTEINOS_FIDDLER_TAP"), "fiddler_tap to run")
	in := flag.String("in", "", "read records from this file instead of running fiddler_tap")
	every := flag.Duration("every", 30*time.Second, "mail what is new this often while a hand is played (0: only when settled)")
	events := flag.Bool("events", false, "print each event as JSON instead of a line (no mail)")
	flag.Parse()
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	run := func(r io.Reader) error {
		if *events {
			tb := nnmj.NewTable()
			rd := fiddler.NewReader(r)
			enc := json.NewEncoder(os.Stdout)
			enc.SetEscapeHTML(false)
			for {
				rec, err := rd.Next()
				if err != nil {
					if err == io.EOF {
						return nil
					}
					return err
				}
				for _, e := range tb.Feed(rec) {
					enc.Encode(e)
				}
			}
		}
		w := &nnmj.Watcher{Out: os.Stdout, Every: *every}
		if c, ok := mail.FromEnv(); ok {
			w.Mail = func(s, b string) error { return mail.Send(c, s, b) }
			log.Printf("[fiddlerwatch] mailing each hand to %s", c.To)
		}
		return w.Run(ctx, r)
	}
	if *in != "" {
		f, err := os.Open(*in)
		if err != nil {
			log.Fatal(err)
		}
		if err := run(f); err != nil {
			log.Fatal(err)
		}
		return
	}
	if *tap == "" {
		fmt.Fprintln(os.Stderr, "fiddlerwatch: -tap or EINSTEINOS_FIDDLER_TAP, or -in")
		os.Exit(2)
	}
	nnmj.Tap(ctx, *tap, nil, run)
}
