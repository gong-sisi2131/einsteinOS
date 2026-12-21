//go:build !windows

package main

import (
	"errors"
	"image"
)

func clientSize(string) (int, int, bool) { return 0, 0, false }

func screenshot(string) (image.Image, error) {
	return nil, errors.New("screenshots are taken on Windows")
}

func screenRegion(x, y, w, h int, layered bool) (image.Image, error) {
	return nil, errors.New("no screen off Windows")
}

func virtualScreen() (x, y, w, h int) { return 0, 0, 0, 0 }
