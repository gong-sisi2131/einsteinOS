//go:build windows

// Package console: what a command run in a Windows console has to turn off.
package console

import "syscall"

// DisableQuickEdit turns the console's QuickEdit off: a click or a selection in the window stops
// the process at its next write to it until the selection is cleared — 12/17 a sender's window
// pushed nothing for two minutes so, and a relay or a watcher that waits on its console is as
// stuck.  Errors are ignored: with no console there is nothing to turn off.
func DisableQuickEdit() {
	k32 := syscall.NewLazyDLL("kernel32.dll")
	getStdHandle, getMode, setMode := k32.NewProc("GetStdHandle"), k32.NewProc("GetConsoleMode"), k32.NewProc("SetConsoleMode")
	h, _, _ := getStdHandle.Call(uintptr(0xFFFFFFF6)) // STD_INPUT_HANDLE, -10
	if h == 0 || h == ^uintptr(0) {
		return
	}
	var mode uint32
	if r, _, _ := getMode.Call(h, uintptr(unsafePointer(&mode))); r == 0 {
		return
	}
	mode = (mode &^ 0x40) | 0x80 // ~ENABLE_QUICK_EDIT_MODE, ENABLE_EXTENDED_FLAGS
	setMode.Call(h, uintptr(mode))
}
