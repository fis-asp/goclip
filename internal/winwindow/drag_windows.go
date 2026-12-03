//go:build windows

// Package winwindow handles native Windows activation and typing-target filters.
package winwindow

import (
	"errors"
	"log"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/driver"
	"golang.org/x/sys/windows"
)

const (
	wmMouseActivate   = 0x0021
	wmNCDestroy       = 0x0082
	wmNCLButtonDown   = 0x00A1
	wmSysCommand      = 0x0112
	wmLButtonDown     = 0x0201
	htCaption         = 2
	maNoActivate      = 3
	scMove            = 0xF010
	whCBT             = 5
	hcbtActivate      = 5
	captionSubclassID = 1
)

var (
	comctl32                 = windows.NewLazySystemDLL("comctl32.dll")
	procSetWindowSubclass    = comctl32.NewProc("SetWindowSubclass")
	procRemoveWindowSubclass = comctl32.NewProc("RemoveWindowSubclass")
	procDefSubclassProc      = comctl32.NewProc("DefSubclassProc")
	procSendMessageW         = user32.NewProc("SendMessageW")
	procSetWindowsHookExW    = user32.NewProc("SetWindowsHookExW")
	procUnhookWindowsHookEx  = user32.NewProc("UnhookWindowsHookEx")
	procCallNextHookEx       = user32.NewProc("CallNextHookEx")

	captionSubclassCallback uintptr
	captionDragHookCallback = windows.NewCallback(captionDragHook)
	captionDragWindow       uintptr // accessed only on the owning UI thread
)

func init() {
	captionSubclassCallback = windows.NewCallback(captionWindowProc)
}

// InstallInactiveCaptionDrag makes title-bar dragging preserve focus on the owning UI thread.
func InstallInactiveCaptionDrag(w fyne.Window) error {
	native, ok := w.(driver.NativeWindow)
	if !ok {
		return errors.New("Fyne window does not expose a native handle")
	}
	var installErr error
	native.RunNative(func(context any) {
		win, ok := context.(driver.WindowsWindowContext)
		if !ok || win.HWND == 0 {
			installErr = errors.New("Fyne did not provide a Windows window handle")
			return
		}
		installErr = installCaptionSubclass(win.HWND)
	})
	return installErr
}

func installCaptionSubclass(hwnd uintptr) error {
	if ok, _, _ := procSetWindowSubclass.Call(hwnd, captionSubclassCallback, captionSubclassID, 0); ok == 0 {
		return errors.New("SetWindowSubclass failed")
	}
	return nil
}

func captionWindowProc(hwnd, message, wParam, lParam, subclassID, _ uintptr) uintptr {
	switch message {
	case wmMouseActivate:
		mouseMessage := (lParam >> 16) & 0xFFFF
		if lParam&0xFFFF == htCaption && (mouseMessage == wmLButtonDown || mouseMessage == wmNCLButtonDown) {
			return maNoActivate
		}
	case wmNCLButtonDown:
		// The default caption handler activates the window before starting its move loop.
		if wParam == htCaption && Foreground() != windows.Handle(hwnd) && moveInactiveWindow(hwnd, lParam) {
			return 0
		}
	case wmNCDestroy:
		if ok, _, _ := procRemoveWindowSubclass.Call(hwnd, captionSubclassCallback, subclassID); ok == 0 {
			log.Print("Could not remove title-bar handler")
		}
	}
	result, _, _ := procDefSubclassProc.Call(hwnd, message, wParam, lParam)
	return result
}

func moveInactiveWindow(hwnd, point uintptr) bool {
	if captionDragWindow == hwnd {
		return true
	}
	// The native move loop may also activate the window as it changes position.
	// Veto activation of this HWND only, for the duration of the move.
	hook, _, err := procSetWindowsHookExW.Call(whCBT, captionDragHookCallback, 0, uintptr(windows.GetCurrentThreadId()))
	if hook == 0 {
		log.Printf("Could not prevent activation during title-bar drag: %v", err)
		return false
	}
	captionDragWindow = hwnd
	procSendMessageW.Call(hwnd, wmSysCommand, scMove|htCaption, point)
	captionDragWindow = 0
	if ok, _, err := procUnhookWindowsHookEx.Call(hook); ok == 0 {
		log.Printf("Could not remove title-bar activation hook: %v", err)
	}
	return true
}

func captionDragHook(code int32, wParam, lParam uintptr) uintptr {
	if code == hcbtActivate && captionDragWindow != 0 && wParam == captionDragWindow {
		return 1
	}
	result, _, _ := procCallNextHookEx.Call(0, uintptr(code), wParam, lParam)
	return result
}
