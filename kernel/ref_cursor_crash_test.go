package kernel

import (
	"os"
	"path/filepath"
	"testing"
)

// 12/16 02:14 pod 091c4f44 was reset and the cursor in its home went with it: with
// EINSTEINOS_CRASH_DIR the cursor is kept there, and survives the home
func TestTheCursorOutlivesTheMachine(t *testing.T) {
	old := cursorPath // TestMain points every test at a temporary cursor; this one tests where it is
	cursorPath = cursorPathDefault
	defer func() { cursorPath = old }()
	crash, home := t.TempDir(), t.TempDir()
	t.Setenv("EINSTEINOS_CRASH_DIR", crash)
	t.Setenv("HOME", home)
	legacy := filepath.Join(home, ".einsteinOS", "cursor.json")
	os.MkdirAll(filepath.Dir(legacy), 0o755)
	os.WriteFile(legacy, []byte(`{"next":{"gong-sisi2131/einsteinOS":3},"bases":{}}`), 0o644)

	if got := loadCursor().Next["gong-sisi2131/einsteinOS"]; got != 3 {
		t.Fatalf("the home's cursor of the run before is not read: next %d", got)
	}
	saveCursor(func(st *cursorState) { st.Next["eProsima/Fast-DDS"] = 2 })
	if _, err := os.Stat(filepath.Join(crash, "cursor.json")); err != nil {
		t.Fatalf("the cursor is not written to the crash directory: %v", err)
	}
	os.RemoveAll(home) // the machine is reset
	st := loadCursor()
	if st.Next["gong-sisi2131/einsteinOS"] != 3 || st.Next["eProsima/Fast-DDS"] != 2 {
		t.Errorf("after the home is gone the cursor is %v", st.Next)
	}

	t.Setenv("EINSTEINOS_CRASH_DIR", "")
	if cursorPathDefault() != filepath.Join(os.Getenv("HOME"), ".einsteinOS", "cursor.json") || cursorLegacyPath() != "" {
		t.Errorf("without a crash directory the cursor is the home's, as before: %s", cursorPath())
	}
}
