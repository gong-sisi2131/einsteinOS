//go:build windows

package main

import (
	"runtime"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

var (
	kernel32                       = syscall.NewLazyDLL("kernel32.dll")
	procGetModuleHandleW           = kernel32.NewProc("GetModuleHandleW")
	procRegisterClassExW           = user32.NewProc("RegisterClassExW")
	procCreateWindowExW            = user32.NewProc("CreateWindowExW")
	procDefWindowProcW             = user32.NewProc("DefWindowProcW")
	procShowWindow                 = user32.NewProc("ShowWindow")
	procSetTimer                   = user32.NewProc("SetTimer")
	procGetMessageW                = user32.NewProc("GetMessageW")
	procTranslateMessage           = user32.NewProc("TranslateMessage")
	procDispatchMessageW           = user32.NewProc("DispatchMessageW")
	procDestroyWindow              = user32.NewProc("DestroyWindow")
	procPostQuitMessage            = user32.NewProc("PostQuitMessage")
	procBeginPaint                 = user32.NewProc("BeginPaint")
	procEndPaint                   = user32.NewProc("EndPaint")
	procFillRect                   = user32.NewProc("FillRect")
	procSetLayeredWindowAttributes = user32.NewProc("SetLayeredWindowAttributes")
	procCreateSolidBrush           = gdi32.NewProc("CreateSolidBrush")
	procEllipse                    = gdi32.NewProc("Ellipse")
	procGetStockObject             = gdi32.NewProc("GetStockObject")
)

const (
	wsPopup          = 0x80000000
	wsExLayered      = 0x00080000
	wsExTransparent  = 0x00000020 // the mouse goes through to the game
	wsExTopmost      = 0x00000008
	wsExToolwindow   = 0x00000080 // no taskbar button
	wsExNoactivate   = 0x08000000 // the game keeps the focus
	swShowNoActivate = 4
	lwaColorkey      = 0x1
	lwaAlpha         = 0x2
	wmPaint          = 0x000F
	wmTimer          = 0x0113
	wmDestroy        = 0x0002
	blackBrush       = 4
	nullPen          = 8
	markerAlpha      = 130 // of 255: the card stays visible under the disc
)

type wndClassEx struct {
	Size, Style                        uint32
	WndProc                            uintptr
	ClsExtra, WndExtra                 int32
	Instance, Icon, Cursor, Background uintptr
	MenuName, ClassName                *uint16
	IconSm                             uintptr
}

type msg struct {
	Hwnd     uintptr
	Message  uint32
	WParam   uintptr
	LParam   uintptr
	Time     uint32
	Pt       point
	LPrivate uint32
}

type paintStruct struct {
	Hdc                uintptr
	Erase              int32
	Paint              rect
	Restore, IncUpdate int32
	Reserved           [32]byte
}

var (
	classOnce sync.Once
	className = syscall.StringToUTF16Ptr("fddspc1Marker")
	hinst     uintptr
)

// wndProc: the disc painted in Tiffany blue on black (black the colour key: transparent), the window
// gone at its timer
func wndProc(h uintptr, m uint32, wp, lp uintptr) uintptr {
	switch m {
	case wmPaint:
		var ps paintStruct
		dc, _, _ := procBeginPaint.Call(h, uintptr(unsafe.Pointer(&ps)))
		var r rect
		procGetClientRect.Call(h, uintptr(unsafe.Pointer(&r)))
		bk, _, _ := procGetStockObject.Call(blackBrush)
		procFillRect.Call(dc, uintptr(unsafe.Pointer(&r)), bk)
		br, _, _ := procCreateSolidBrush.Call(uintptr(tiffanyR) | uintptr(tiffanyG)<<8 | uintptr(tiffanyB)<<16)
		np, _, _ := procGetStockObject.Call(nullPen)
		oldPen, _, _ := procSelectObject.Call(dc, np)
		oldBr, _, _ := procSelectObject.Call(dc, br)
		procEllipse.Call(dc, uintptr(r.Left), uintptr(r.Top), uintptr(r.Right), uintptr(r.Bottom))
		procSelectObject.Call(dc, oldBr)
		procSelectObject.Call(dc, oldPen)
		procDeleteObject.Call(br)
		procEndPaint.Call(h, uintptr(unsafe.Pointer(&ps)))
		return 0
	case wmTimer:
		procDestroyWindow.Call(h)
		return 0
	case wmDestroy:
		procPostQuitMessage.Call(0)
		return 0
	}
	r, _, _ := procDefWindowProcW.Call(h, uintptr(m), wp, lp)
	return r
}

// showMarker: a semi-transparent Tiffany-blue disc of radius r at (x, y) on the screen, on top, the
// mouse passing through it and the focus left to the game, gone after d — it marks, it does not click
func showMarker(x, y, r int, d time.Duration) {
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		classOnce.Do(func() {
			hinst, _, _ = procGetModuleHandleW.Call(0)
			wc := wndClassEx{WndProc: syscall.NewCallback(wndProc), Instance: hinst, ClassName: className}
			wc.Size = uint32(unsafe.Sizeof(wc))
			procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
		})
		h, _, _ := procCreateWindowExW.Call(wsExLayered|wsExTransparent|wsExTopmost|wsExToolwindow|wsExNoactivate,
			uintptr(unsafe.Pointer(className)), 0, wsPopup,
			uintptr(x-r), uintptr(y-r), uintptr(2*r), uintptr(2*r), 0, 0, hinst, 0)
		if h == 0 {
			return
		}
		procSetLayeredWindowAttributes.Call(h, 0, markerAlpha, lwaColorkey|lwaAlpha)
		procShowWindow.Call(h, swShowNoActivate)
		procSetTimer.Call(h, 1, uintptr(d.Milliseconds()), 0)
		var m msg
		for {
			ret, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
			if int32(ret) <= 0 {
				return
			}
			procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
			procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
		}
	}()
}

// clientOrigin: the game window's client area's top left on the screen
func clientOrigin(pattern string) (int, int, bool) {
	_, _, p, ok := clientRect(pattern)
	return int(p.X), int(p.Y), ok
}
