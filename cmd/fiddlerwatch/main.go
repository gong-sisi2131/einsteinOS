// fiddlerwatch: the kernel's fdds device (kernel/fdds.go) on its own, without the conversations —
// the claudeweb REPL starts the same when EINSTEINOS_FIDDLER_TAP is set.  It boots the kernel's
// clock, makes fiddler_tap (fiddler_dds) the device's line, opens one reader and prints each 5 Hz
// frame's events as lines; with EINSTEINOS_SMTP_USER and EINSTEINOS_SMTP_PASS each settled hand is
// mailed.
//
//	fiddlerwatch -tap /root/fiddler-dds/build/fiddler_tap [-events]
//	fiddlerwatch -in records.bin [-events]      fiddler_tap's output, saved
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"google.golang.org/adk/v2/kernel"
	"google.golang.org/adk/v2/net/mail"
	"google.golang.org/adk/v2/net/nnmj"
)

func main() {
	tap := flag.String("tap", os.Getenv("EINSTEINOS_FIDDLER_TAP"), "fiddler_tap to run as the device's line")
	in := flag.String("in", "", "records from this file instead (then exit once they are framed)")
	events := flag.Bool("events", false, "print each event as JSON, with the tick of its frame")
	flag.Parse()
	if *tap == "" && *in == "" {
		fmt.Fprintln(os.Stderr, "fiddlerwatch: -tap (or EINSTEINOS_FIDDLER_TAP) or -in")
		os.Exit(2)
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	kernel.Init() // the clock the device frames on
	if c, ok := mail.FromEnv(); ok && !*events {
		kernel.FddsDigest = func(s, b string) error { return mail.Send(c, s, b) }
		log.Printf("[fiddlerwatch] each settled hand mailed to %s", c.To)
	}
	id := kernel.FddsOpen()
	done := make(chan struct{})
	go func() {
		defer close(done)
		enc := json.NewEncoder(os.Stdout)
		enc.SetEscapeHTML(false)
		for {
			f, ok := kernel.FddsRead(id)
			if !ok {
				return
			}
			for _, e := range f.Events {
				if *events {
					e["tick"] = f.Tick
					enc.Encode(e)
				} else if l := nnmj.Line(e); l != "" {
					fmt.Println(l)
				}
			}
		}
	}()
	if *in != "" {
		r, err := os.Open(*in)
		if err != nil {
			log.Fatal(err)
		}
		if err := kernel.FddsAttachReader(r); err != nil {
			log.Fatal(err)
		}
		time.Sleep(2 * time.Second / kernel.FddsHz) // the next tick frames them
		kernel.FddsClose(id)
	} else {
		kernel.FddsAttach(ctx, *tap)
		kernel.FddsClose(id)
	}
	<-done
	log.Print(kernel.FddsStat())
}
