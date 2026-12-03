//go:build windows

// Regression tests for Windows caption activation and typing-target filters.
package winwindow

import (
	"runtime"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

func TestCaptionActivationAndOwnWindowFiltering(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	const wsOverlappedWindow = 0x00CF0000
	class := windows.StringToUTF16Ptr("STATIC")
	title := windows.StringToUTF16Ptr("Texteingabe")
	hwnd, _, err := user32.NewProc("CreateWindowExW").Call(0,
		uintptr(unsafe.Pointer(class)), uintptr(unsafe.Pointer(title)),
		wsOverlappedWindow, 0, 0, 100, 100, 0, 0, 0, 0)
	if hwnd == 0 {
		t.Fatalf("CreateWindowExW: %v", err)
	}
	defer func() {
		if ok, _, err := user32.NewProc("DestroyWindow").Call(hwnd); ok == 0 {
			t.Errorf("DestroyWindow: %v", err)
		}
	}()

	if !IgnoreTarget(windows.Handle(hwnd), "Texteingabe", "different-name.exe") {
		t.Error("window owned by GoClip was accepted despite a mismatched executable name")
	}

	const htClient, htClose = 1, 20
	mouseActivate := func(hit, mouseMessage uintptr) uintptr {
		result, _, _ := procSendMessageW.Call(hwnd, wmMouseActivate, hwnd, mouseMessage<<16|hit)
		return result
	}
	clientActivation := mouseActivate(htClient, wmLButtonDown)
	closeActivation := mouseActivate(htClose, wmNCLButtonDown)

	if err := installCaptionSubclass(hwnd); err != nil {
		t.Fatal(err)
	}
	if got := mouseActivate(htCaption, wmNCLButtonDown); got != maNoActivate {
		t.Errorf("caption mouse down returned %d; want MA_NOACTIVATE", got)
	}
	if got := mouseActivate(htClient, wmLButtonDown); got != clientActivation {
		t.Errorf("client area activation changed from %d to %d", clientActivation, got)
	}
	if got := mouseActivate(htClose, wmNCLButtonDown); got != closeActivation {
		t.Errorf("close button activation changed from %d to %d", closeActivation, got)
	}
}

func TestArrangementHelperTitle(t *testing.T) {
	tests := map[string]bool{
		"EAWorkWindow":                true,
		" eaworkwindow ":              true,
		"EAWorkWindow notes - Editor": false,
		"Verbindung zur VM":           false,
	}
	for title, want := range tests {
		if got := isIgnoredWindowTitle(title); got != want {
			t.Errorf("isIgnoredWindowTitle(%q) = %t; want %t", title, got, want)
		}
	}
}
