package claudeweb

// conv_dump: the transcript of a conversation whose commands run in its sandbox, saved to the log
// directory — every message, every tool call and the sandbox's output of it, as the server has them —
// because this machine sees what such a conversation did only as its tool calls' commands (the log)
// and nothing of what came back: 12/21 what the conversations' tools answered — a decoder fetched
// or not, a sample found or not, a push refused — was read from nowhere.

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
)

// logDir is where this run's files go: EINSTEINOS_LOG_DIR, else ~/.einsteinos/logs.
func logDir() string {
	if d := os.Getenv("EINSTEINOS_LOG_DIR"); d != "" {
		return d
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".einsteinos", "logs")
}

// dumpConversation saves the conversation's transcript as conv-<role>-<its first 8 characters>.json,
// replacing the one before it (written beside it and renamed: a collection of the logs in the middle
// of a write takes the whole of the earlier one).
func (m *Model) dumpConversation(convID, role string) {
	short := convID
	if len(short) > 8 {
		short = short[:8]
	}
	b, err := m.client.DownloadConversationRaw(convID)
	if err != nil {
		log.Printf("claudeweb: %s: its transcript was not saved: %v", short, err)
		return
	}
	dir := logDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		log.Printf("claudeweb: %s: its transcript was not saved: %v", short, err)
		return
	}
	name := filepath.Join(dir, fmt.Sprintf("conv-%s-%s.json", role, short))
	tmp := name + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		log.Printf("claudeweb: %s: its transcript was not saved: %v", short, err)
		return
	}
	if err := os.Rename(tmp, name); err != nil {
		log.Printf("claudeweb: %s: its transcript was not saved: %v", short, err)
		return
	}
	log.Printf("claudeweb: %s: its transcript saved: %s (%d bytes)", short, name, len(b))
}
