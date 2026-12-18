//go:build !windows

package main

import (
	"errors"
	"image"
)

// clientSize and screenshot need Win32: off Windows there is no game window
func clientSize(string) (int, int, bool) { return 0, 0, false }

func screenshot(string) (image.Image, error) {
	return nil, errors.New("screenshots are taken on Windows")
}
