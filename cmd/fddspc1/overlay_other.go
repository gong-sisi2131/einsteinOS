//go:build !windows

package main

import "time"

// showMarker and clientOrigin need Win32: off Windows nothing is shown
func showMarker(x, y, r int, d time.Duration) {}

func clientOrigin(string) (int, int, bool) { return 0, 0, false }
