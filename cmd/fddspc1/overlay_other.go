//go:build !windows

package main

import "time"

func showMarker(x, y, r int, d time.Duration) {}

func clientOrigin(string) (int, int, bool) { return 0, 0, false }
