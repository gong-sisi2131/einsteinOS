package kernel

// ref_cursor_store.go — the reference cursor and the next dev branch's base survive a restart.
//
// Both lived only in the process (refBound, devBases): on 11/04 a restart on another machine
// began again at commit 0 of 2438. They are now written to a file on this machine whenever
// they move, and read back when a run starts at the beginning.

import (
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"sync"
)

type cursorState struct {
	Next  map[string]int    `json:"next"`  // reference repo → index of the next commit to work on
	Bases map[string]string `json:"bases"` // dev repo → branch of its last completed pipeline
	// BasesByRef: dev repo → reference → branch of that reference's last completed pipeline
	BasesByRef map[string]map[string]string `json:"bases_by_ref,omitempty"`
	// Revs: reference → the revision the task names, unfolded up to instead of its default branch
	Revs map[string]string `json:"revs,omitempty"`
}

// The cursor outlives the machine. 12/16 02:14 pod 091c4f44 was reset, and with it
// ~/.einsteinOS/cursor.json — moonds' two references (einsteinOS at commit 3 of 1959, Fast-DDS
// in commit 2 of 6074), where each starts from and the revisions the task named: the run on the
// next machine would have begun both from commit 0. With EINSTEINOS_CRASH_DIR, what outlives
// the machine (dev_verify.go's crashDir), the cursor is kept there; one in the home of a run
// before it is read until the next save writes it there.
var (
	cursorMu   sync.Mutex
	cursorPath = cursorPathDefault
	// cursorLegacyPath: the home's cursor, read while the crash directory holds none ("" when the
	// cursor is the home's already)
	cursorLegacyPath = func() string {
		if crashDir() != "" {
			return homeCursorPath()
		}
		return ""
	}
)

// cursorPathDefault: the crash directory's cursor, or the home's when there is none.
func cursorPathDefault() string {
	if d := crashDir(); d != "" {
		return filepath.Join(d, "cursor.json")
	}
	return homeCursorPath()
}

func homeCursorPath() string {
	home, err := os.UserHomeDir()
	if err != nil {
		home = os.TempDir()
	}
	return filepath.Join(home, ".einsteinOS", "cursor.json")
}

func loadCursor() cursorState {
	st := cursorState{Next: map[string]int{}, Bases: map[string]string{}}
	b, err := os.ReadFile(cursorPath())
	if err != nil {
		if lp := cursorLegacyPath(); lp != "" {
			b, err = os.ReadFile(lp)
		}
	}
	if err == nil {
		_ = json.Unmarshal(b, &st)
	}
	if st.Next == nil {
		st.Next = map[string]int{}
	}
	if st.Bases == nil {
		st.Bases = map[string]string{}
	}
	if st.BasesByRef == nil {
		st.BasesByRef = map[string]map[string]string{}
	}
	if st.Revs == nil {
		st.Revs = map[string]string{}
	}
	return st
}

func saveCursor(update func(*cursorState)) {
	cursorMu.Lock()
	defer cursorMu.Unlock()
	st := loadCursor()
	update(&st)
	b, _ := json.MarshalIndent(st, "", "  ")
	p := cursorPath()
	_ = os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, b, 0o644); err != nil {
		log.Printf("ref_cursor: could not store the cursor at %s: %v", p, err)
	}
}

// storedNextIndex is where a run that starts at the beginning of repo resumes.
func storedNextIndex(repo string) int {
	cursorMu.Lock()
	defer cursorMu.Unlock()
	return loadCursor().Next[repo]
}

// storedBase is the stored base for a new dev branch of devRepo.
func storedBase(devRepo string) string {
	cursorMu.Lock()
	defer cursorMu.Unlock()
	return loadCursor().Bases[devRepo]
}

// storedBasesByRef: the stored bases of devRepo's references, by reference.
func storedBasesByRef(devRepo string) map[string]string {
	cursorMu.Lock()
	defer cursorMu.Unlock()
	return loadCursor().BasesByRef[devRepo]
}
