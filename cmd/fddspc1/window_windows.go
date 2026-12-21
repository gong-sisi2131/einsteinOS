//go:build windows

package main

import (
	"errors"
	"image"
	"path/filepath"
	"syscall"
	"unsafe"
)

var (
	user32                 = syscall.NewLazyDLL("user32.dll")
	gdi32                  = syscall.NewLazyDLL("gdi32.dll")
	procEnumWindows        = user32.NewProc("EnumWindows")
	procGetWindowTextW     = user32.NewProc("GetWindowTextW")
	procIsWindowVisible    = user32.NewProc("IsWindowVisible")
	procIsIconic           = user32.NewProc("IsIconic")
	procGetClientRect      = user32.NewProc("GetClientRect")
	procClientToScreen     = user32.NewProc("ClientToScreen")
	procSetProcessDPIAware = user32.NewProc("SetProcessDPIAware")
	procGetDC              = user32.NewProc("GetDC")
	procReleaseDC          = user32.NewProc("ReleaseDC")
	procCreateCompatibleDC = gdi32.NewProc("CreateCompatibleDC")
	procCreateCompatibleBM = gdi32.NewProc("CreateCompatibleBitmap")
	procSelectObject       = gdi32.NewProc("SelectObject")
	procBitBlt             = gdi32.NewProc("BitBlt")
	procGetDIBits          = gdi32.NewProc("GetDIBits")
	procDeleteObject       = gdi32.NewProc("DeleteObject")
	procDeleteDC           = gdi32.NewProc("DeleteDC")
	procGetSystemMetrics   = user32.NewProc("GetSystemMetrics")
)

func init() { procSetProcessDPIAware.Call() }

type rect struct{ Left, Top, Right, Bottom int32 }
type point struct{ X, Y int32 }

func findWindow(pattern string) uintptr {
	var found uintptr
	cb := syscall.NewCallback(func(h uintptr, _ uintptr) uintptr {
		if v, _, _ := procIsWindowVisible.Call(h); v == 0 {
			return 1
		}
		buf := make([]uint16, 256)
		n, _, _ := procGetWindowTextW.Call(h, uintptr(unsafe.Pointer(&buf[0])), 256)
		if n == 0 {
			return 1
		}
		if ok, _ := filepath.Match(pattern, syscall.UTF16ToString(buf[:n])); ok {
			if ic, _, _ := procIsIconic.Call(h); ic == 0 {
				found = h
				return 0
			}
		}
		return 1
	})
	procEnumWindows.Call(cb, 0)
	return found
}

func clientRect(pattern string) (uintptr, rect, point, bool) {
	h := findWindow(pattern)
	if h == 0 {
		return 0, rect{}, point{}, false
	}
	var r rect
	if ok, _, _ := procGetClientRect.Call(h, uintptr(unsafe.Pointer(&r))); ok == 0 {
		return 0, rect{}, point{}, false
	}
	var p point
	procClientToScreen.Call(h, uintptr(unsafe.Pointer(&p)))
	return h, r, p, true
}

func clientSize(pattern string) (int, int, bool) {
	_, r, _, ok := clientRect(pattern)
	return int(r.Right - r.Left), int(r.Bottom - r.Top), ok
}

type bitmapInfoHeader struct {
	Size                         uint32
	Width, Height                int32
	Planes, BitCount             uint16
	Compression, SizeImage       uint32
	XPelsPerMeter, YPelsPerMeter int32
	ClrUsed, ClrImportant        uint32
}

func screenshot(pattern string) (image.Image, error) {
	_, r, p, ok := clientRect(pattern)
	if !ok {
		return nil, errors.New("no game window")
	}
	return screenRegion(int(p.X), int(p.Y), int(r.Right-r.Left), int(r.Bottom-r.Top), false)
}

// screenRegion: w x h screen pixels from (x, y); with layered the layered windows too (the marker's disc
// is one: without CAPTUREBLT a BitBlt leaves it out)
func screenRegion(x, y, w, h int, layered bool) (image.Image, error) {
	if w <= 0 || h <= 0 {
		return nil, errors.New("an empty region")
	}
	sdc, _, _ := procGetDC.Call(0)
	defer procReleaseDC.Call(0, sdc)
	mdc, _, _ := procCreateCompatibleDC.Call(sdc)
	defer procDeleteDC.Call(mdc)
	bm, _, _ := procCreateCompatibleBM.Call(sdc, uintptr(w), uintptr(h))
	defer procDeleteObject.Call(bm)
	old, _, _ := procSelectObject.Call(mdc, bm)
	rop := uintptr(0x00CC0020) // SRCCOPY
	if layered {
		rop |= 0x40000000 // CAPTUREBLT
	}
	procBitBlt.Call(mdc, 0, 0, uintptr(w), uintptr(h), sdc, uintptr(int32(x)), uintptr(int32(y)), rop)
	procSelectObject.Call(mdc, old)
	bi := bitmapInfoHeader{Size: 40, Width: int32(w), Height: -int32(h), Planes: 1, BitCount: 32}
	buf := make([]byte, w*h*4)
	if n, _, _ := procGetDIBits.Call(mdc, bm, 0, uintptr(h), uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&bi)), 0); n == 0 {
		return nil, errors.New("GetDIBits failed")
	}
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := 0; i < w*h; i++ {
		img.Pix[4*i], img.Pix[4*i+1], img.Pix[4*i+2], img.Pix[4*i+3] = buf[4*i+2], buf[4*i+1], buf[4*i], 255
	}
	return img, nil
}

// virtualScreen: the whole desktop, screen pixels (DPI-aware)
func virtualScreen() (x, y, w, h int) {
	m := func(i uintptr) int { v, _, _ := procGetSystemMetrics.Call(i); return int(int32(v)) }
	return m(76), m(77), m(78), m(79)
}
