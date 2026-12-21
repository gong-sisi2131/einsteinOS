package main

// logfile: what this program logs goes to a file as well as to the screen — a run on the machine is
// the one chance, and the screen's scrollback is not a log.  EINSTEINOS_LOG_DIR, else
// ~/.einsteinos/logs, eos-<start>.log; with the conversations' transcripts (model/claudeweb).

import (
	"io"
	"log"
	"os"
	"path/filepath"
	"time"
)

func init() {
	dir := os.Getenv("EINSTEINOS_LOG_DIR")
	if dir == "" {
		home, _ := os.UserHomeDir()
		dir = filepath.Join(home, ".einsteinos", "logs")
	}
	if os.MkdirAll(dir, 0o755) != nil {
		return
	}
	f, err := os.OpenFile(filepath.Join(dir, "eos-"+time.Now().Format("20060102-150405")+".log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return
	}
	log.SetOutput(io.MultiWriter(os.Stderr, f))
	log.Printf("log file: %s", f.Name())
}
