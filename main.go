//go:build windows

package main

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unsafe"

	// #include <windows.h>
	"C"

	"goclip/config"
	"goclip/internal/mesalaunch"
	"goclip/localization"

	_ "embed"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/app"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/data/binding"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
	"golang.org/x/sys/windows"
)

//go:embed assets/logo/app.ico
var embeddedAppIco []byte

type statusKey string

const (
	statusKeyReady                statusKey = "ready"
	statusKeySelectionCleared     statusKey = "selectionCleared"
	statusKeyFoundWindows         statusKey = "foundWindows"
	statusKeyWatcherWarning       statusKey = "watcherWarning"
	statusKeyWindowUnavailable    statusKey = "windowUnavailable"
	statusKeyNoWindow             statusKey = "noWindow"
	statusKeyNothingToType        statusKey = "nothingToType"
	statusKeyTyping               statusKey = "typing"
	statusKeyStopping             statusKey = "stopping"
	statusKeyTypingStopped        statusKey = "typingStopped"
	statusKeyTypingError          statusKey = "typingError"
	statusKeyTypedTo              statusKey = "typedTo"
	statusKeyClipboardEmpty       statusKey = "clipboardEmpty"
	statusKeyTypingClipboard      statusKey = "typingClipboard"
	statusKeyTypingClipboardError statusKey = "typingClipboardError"
	statusKeyTypedClipboard       statusKey = "typedClipboard"
)

type statusMessage struct {
	key  statusKey
	args []any
}

type statusController struct {
	label *widget.Label
	mu    sync.Mutex
	last  statusMessage
}

func newStatusController(label *widget.Label) *statusController {
	return &statusController{
		label: label,
		last:  statusMessage{key: statusKeyReady},
	}
}

func (sc *statusController) Set(key statusKey, args ...any) {
	sc.mu.Lock()
	sc.last = statusMessage{key: key, args: args}
	sc.mu.Unlock()
	sc.renderAsync()
}

func (sc *statusController) Refresh() {
	sc.mu.Lock()
	msg := sc.last
	sc.mu.Unlock()
	sc.label.SetText(renderStatusText(msg, getCurrentLabelSet()))
}

func (sc *statusController) renderAsync() {
	sc.mu.Lock()
	msg := sc.last
	sc.mu.Unlock()
	labels := getCurrentLabelSet()
	text := renderStatusText(msg, labels)
	fyne.Do(func() {
		sc.label.SetText(text)
	})
}

func renderStatusText(msg statusMessage, labels localization.LabelSet) string {
	switch msg.key {
	case statusKeyReady:
		return labels.StatusReady
	case statusKeySelectionCleared:
		return labels.StatusSelectionCleared
	case statusKeyFoundWindows:
		return fmt.Sprintf(labels.FoundWindowsFormat, statusArgInt(msg.args))
	case statusKeyWatcherWarning:
		return fmt.Sprintf(labels.StatusWatcherWarningFormat, statusArgString(msg.args))
	case statusKeyWindowUnavailable:
		return labels.StatusWindowUnavailable
	case statusKeyNoWindow:
		return labels.StatusNoWindow
	case statusKeyNothingToType:
		return labels.StatusNothingToType
	case statusKeyTyping:
		return labels.StatusTyping
	case statusKeyStopping:
		return labels.StatusStopping
	case statusKeyTypingStopped:
		return labels.StatusTypingStopped
	case statusKeyTypingError:
		return fmt.Sprintf(labels.StatusTypingErrorFormat, statusArgString(msg.args))
	case statusKeyTypedTo:
		return fmt.Sprintf(labels.StatusTypedToFormat, statusArgString(msg.args))
	case statusKeyClipboardEmpty:
		return labels.StatusClipboardEmpty
	case statusKeyTypingClipboard:
		return labels.StatusTypingClipboard
	case statusKeyTypingClipboardError:
		return fmt.Sprintf(labels.StatusTypingClipboardErrorFormat, statusArgString(msg.args))
	case statusKeyTypedClipboard:
		return fmt.Sprintf(labels.StatusTypedClipboardFormat, statusArgString(msg.args))
	default:
		return labels.StatusReady
	}
}

func statusArgInt(args []any) int {
	if len(args) == 0 {
		return 0
	}
	switch v := args[0].(type) {
	case int:
		return v
	case int32:
		return int(v)
	case int64:
		return int(v)
	default:
		return 0
	}
}

func statusArgString(args []any) string {
	if len(args) == 0 {
		return ""
	}
	return fmt.Sprint(args[0])
}

var (
	labelSetMu      sync.RWMutex
	currentLabelSet localization.LabelSet
)

func setCurrentLabelSet(ls localization.LabelSet) {
	labelSetMu.Lock()
	currentLabelSet = ls
	labelSetMu.Unlock()
}

func getCurrentLabelSet() localization.LabelSet {
	labelSetMu.RLock()
	defer labelSetMu.RUnlock()
	return currentLabelSet
}

type speedOptionID string

const (
	speedOptionDefault   speedOptionID = "default"
	speedOptionMedium    speedOptionID = "medium"
	speedOptionSlow      speedOptionID = "slow"
	speedOptionSuperSlow speedOptionID = "superSlow"
	speedOptionCustom    speedOptionID = "custom"
)

var speedOptionOrder = []speedOptionID{
	speedOptionDefault,
	speedOptionMedium,
	speedOptionSlow,
	speedOptionSuperSlow,
	speedOptionCustom,
}

type compatibilityModeSetting string

const (
	compatibilityModeAuto     compatibilityModeSetting = "auto"
	compatibilityModeForceOn  compatibilityModeSetting = "forceOn"
	compatibilityModeForceOff compatibilityModeSetting = "forceOff"
)

var compatibilityModeOrder = []compatibilityModeSetting{
	compatibilityModeAuto,
	compatibilityModeForceOn,
	compatibilityModeForceOff,
}

// Version is set at build time via ldflags
var Version = "dev"

type windowInfo struct {
	Hwnd  windows.Handle
	Title string
}

// Pool of UTF-16 buffers for GetWindowText
var windowTextBufPool = sync.Pool{
	New: func() any {
		// Most window titles are well under 256 runes, so 512 UTF-16 chars suffices
		buf := make([]uint16, 512)
		return &buf
	},
}

// Pool of UTF-16 buffers for QueryFullProcessImageNameW
var exePathBufPool = sync.Pool{
	New: func() any {
		buf := make([]uint16, 1024) // ~2KB default, enough for most paths
		return &buf
	},
}

var (
	user32   = windows.NewLazySystemDLL("user32.dll")
	kernel32 = windows.NewLazySystemDLL("kernel32.dll")

	procEnumWindows              = user32.NewProc("EnumWindows")
	procIsWindowVisible          = user32.NewProc("IsWindowVisible")
	procGetWindowTextW           = user32.NewProc("GetWindowTextW")
	procGetWindowTextLengthW     = user32.NewProc("GetWindowTextLengthW")
	procSetForegroundWindow      = user32.NewProc("SetForegroundWindow")
	procSendInput                = user32.NewProc("SendInput")
	procVkKeyScanExW             = user32.NewProc("VkKeyScanExW")
	procMapVirtualKeyExW         = user32.NewProc("MapVirtualKeyExW")
	procLoadKeyboardLayoutW      = user32.NewProc("LoadKeyboardLayoutW")
	procGetKeyboardLayout        = user32.NewProc("GetKeyboardLayout")
	procGetWindowThreadProcessId = user32.NewProc("GetWindowThreadProcessId")
	procGetForegroundWindow      = user32.NewProc("GetForegroundWindow")
	procSetWindowPos             = user32.NewProc("SetWindowPos")
	procFindWindowW              = user32.NewProc("FindWindowW")
	procGetClassNameW            = user32.NewProc("GetClassNameW")

	procQueryFullProcessImageNameW = kernel32.NewProc("QueryFullProcessImageNameW")
)

const (
	inputKeyboard     = 1
	keyeventfExtended = 0x0001
	keyeventfKeyUp    = 0x0002
	keyeventfUnicode  = 0x0004
	keyeventfScancode = 0x0008

	vkShift    = 0x10
	vkControl  = 0x11
	vkMenu     = 0x12
	vkRControl = 0xA3
	vkRMenu    = 0xA5
	vkReturn   = 0x0D

	mapvkVKToVSC = 0

	processQueryLimitedInformation = 0x1000

	// SetWindowPos flags
	swpNoSize     = 0x0001
	swpNoMove     = 0x0002
	swpNoActivate = 0x0010
	hwndTopmost   = ^uintptr(0) // -1 (HWND_TOPMOST)
	hwndNoTopmost = ^uintptr(1) // -2 (HWND_NOTOPMOST)
)

// ---------- Ignore lists (lowercased) ----------
var ignoredProcessNamesLower = map[string]struct{}{
	"goclip.exe": {}, // ignore itself
	// add more exe names here if needed, e.g. some.exe
}

var ignoredTitleSubstringsLower = []string{
	"task switch",                // EN: "Task Switching"
	"task view",                  // EN: "Task View" (Win+Tab)
	"program manager",            // desktop shell surface
	"aufgabenansicht",            // DE: Task View
	"aufgabenumschaltung",        // DE: Task Switching
	"vue des tâches",             // FR: Task View
	"changement de tâches",       // FR: Task Switching
	"vista de tareas",            // ES: Task View
	"visualizzazione attività",   // IT: Task View
	"taakweergave",               // NL: Task View
	"visão de tarefas",           // PT: Task View
	"vista de tarefas",           // PT-BR: Task View
	"aktivitetsvy",               // SV: Task View
	"tehtävänäkymä",              // FI: Task View
	"oppgavevisning",             // NO: Task View
}

// ignoredClassNamesLower contains window class names (language-independent)
// that should always be ignored. This is the most reliable way to filter
// system UI like the Alt+Tab switcher across all Windows languages.
var ignoredClassNamesLower = map[string]struct{}{
	"taskswitcherwnd":            {}, // Classic Alt+Tab
	"taskswitcheroverlaywnd":     {}, // Alt+Tab overlay
	"multitaskingviewframe":      {}, // Win10/11 modern Alt+Tab & Task View
	"windows.ui.core.corewindow": {}, // UWP system windows (Start menu, Task View)
}

type appCompatibilityRule struct {
	Name            string
	ProcessNames    []string
	TitleSubstrings []string
}

var modifierCompatibilityRules = []appCompatibilityRule{
	{
		Name: "Citrix Workspace / Viewer",
		ProcessNames: []string{
			"wfica32.exe",
			"wfcrun32.exe",
			"selfservice.exe",
			"citrixworkspace.exe",
			"cdviewer.exe",
			"receiver.exe",
		},
		TitleSubstrings: []string{
			"citrix workspace",
			"citrix viewer",
			"cdviewer",
			"virtual apps and desktops",
		},
	},
	{
		Name: "HPE iLO Integrated Remote Console",
		ProcessNames: []string{
			"integratedremoteconsole.exe",
			"hpilo-integrated-rc.exe",
			"hpilo-integrated-remote-console.exe",
			"hpremoteconsole.exe",
			"hpiloremoteconsole.exe",
		},
		TitleSubstrings: []string{
			"integrated remote console",
			"hpe ilo",
			"hp ilo",
			"ilo remote console",
			"ilo:",
		},
	},
}

// ------------------------------------------------

func (r appCompatibilityRule) matches(title string, exe string) bool {
	if exe != "" {
		for _, proc := range r.ProcessNames {
			if exe == proc {
				return true
			}
		}
	}
	if title != "" {
		for _, sub := range r.TitleSubstrings {
			if sub == "" {
				continue
			}
			if strings.Contains(title, sub) {
				return true
			}
		}
	}
	return false
}

type keyboardInput struct {
	WVK         uint16
	WScan       uint16
	DwFlags     uint32
	Time        uint32
	DwExtraInfo uintptr
}

type input struct {
	Type  uint32
	_pad1 uint32
	Ki    keyboardInput
	_pad2 uint64
}

// ------------------------- ForegroundWatcher.go -------------------------
//
// Foreground window watcher using Windows SetWinEventHook API.
// Replaces polling loop with an event-driven system.
//
// Monitors EVENT_SYSTEM_FOREGROUND and calls the user-provided callback
// whenever the active/focused window changes.
//

var (
	procSetWinEventHook = user32.NewProc("SetWinEventHook")
	procUnhookWinEvent  = user32.NewProc("UnhookWinEvent")

	// handle to the installed hook, needed for cleanup
	foregroundEventHook windows.Handle

	// prevent GC of the callback by holding reference globally
	foregroundCallbackRef uintptr
)

const (
	eventSystemForeground = 0x0003
	winEventOutOfContext  = 0x0000
)

// startForegroundWatcher sets up a WinEventHook for EVENT_SYSTEM_FOREGROUND.
// It accepts the executable name of this process (lower-cased, to skip self),
// and a callback function to notify when the foreground window changes.
func startForegroundWatcher(
	selfExeLower string,
	onChange func(hwnd windows.Handle, title string),
) error {
	// Wrap the callback in a syscall callback
	cb := windows.NewCallback(func(
		hWinEventHook uintptr,
		event uint32,
		hwnd uintptr,
		idObject, idChild, idThread, dwmsEventTime uintptr,
	) uintptr {
		if hwnd == 0 {
			return 0
		}

		h := windows.Handle(hwnd)
		title := strings.TrimSpace(getWindowText(h))

		// Call client callback only if meaningful
		if title != "" && !shouldIgnoreWindow(h, title, selfExeLower) {
			onChange(h, title)
		}
		return 0
	})

	// GC safekeeping
	foregroundCallbackRef = cb

	// Install the Windows hook
	r, _, err := procSetWinEventHook.Call(
		uintptr(eventSystemForeground), // eventMin
		uintptr(eventSystemForeground), // eventMax
		0,                              // hModule (not using DLL injection)
		cb,                             // callback
		0,                              // processId
		0,                              // threadId
		uintptr(winEventOutOfContext),  // flags -> don't inject into processes
	)
	if r == 0 {
		return fmt.Errorf("SetWinEventHook failed: %v", err)
	}
	foregroundEventHook = windows.Handle(r)
	return nil
}

// stopForegroundWatcher removes the foreground watcher hook.
// Should be called at program exit.
func stopForegroundWatcher() {
	if foregroundEventHook != 0 {
		procUnhookWinEvent.Call(uintptr(foregroundEventHook))
		foregroundEventHook = 0
	}
	foregroundCallbackRef = 0
}

// ------------------------- Global Hotkey Support -------------------------
//
// Uses Windows RegisterHotKey API for global hotkey registration.
// Only the registered key combination triggers the callback.
//

var (
	procRegisterHotKey     = user32.NewProc("RegisterHotKey")
	procUnregisterHotKey   = user32.NewProc("UnregisterHotKey")
	procPeekMessageW       = user32.NewProc("PeekMessageW")
	procPostThreadMessageW = user32.NewProc("PostThreadMessageW")

	hotkeyListenerDone chan struct{}
	hotkeyThreadID     uint32
	hotkeyMu           sync.Mutex

	// Track which hotkeys are registered
	hotkeyClipboardRegistered bool
	hotkeyTextRegistered      bool
)

const (
	modAlt     = 0x0001
	modControl = 0x0002
	modShift   = 0x0004
	modNoRep   = 0x4000 // prevent repeated hotkey messages while held

	wmHotkey          = 0x0312
	wmQuit            = 0x0012
	pmRemove          = 0x0001
	hotkeyIDClipboard = 1 // ID for clipboard hotkey
	hotkeyIDText      = 2 // ID for text hotkey
)

// hotkeyModifierToFlags converts our string modifier format to Windows flags
func hotkeyModifierToFlags(modifier string) uint32 {
	var flags uint32 = modNoRep // always prevent repeat
	switch modifier {
	case "ctrl+alt":
		flags |= modControl | modAlt
	case "ctrl+shift":
		flags |= modControl | modShift
	case "alt+shift":
		flags |= modAlt | modShift
	case "ctrl+alt+shift":
		flags |= modControl | modAlt | modShift
	default:
		flags |= modControl | modAlt // default
	}
	return flags
}

// hotkeyKeyToVK converts a key string to Windows virtual key code
func hotkeyKeyToVK(key string) uint32 {
	if len(key) == 1 {
		r := rune(key[0])
		// Letters A-Z
		if r >= 'A' && r <= 'Z' {
			return uint32(r)
		}
		if r >= 'a' && r <= 'z' {
			return uint32(r - 32) // convert to uppercase VK
		}
		// Digits 0-9
		if r >= '0' && r <= '9' {
			return uint32(r)
		}
	}
	// Default to 'V' if invalid
	return uint32('V')
}

type msg struct {
	Hwnd    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      struct{ X, Y int32 }
}

// Hotkey callbacks
var (
	hotkeyClipboardCallback func()
	hotkeyTextCallback      func()
)

// registerHotkeyWithID registers a hotkey with a specific ID
func registerHotkeyWithID(id uintptr, modifier string, key string) error {
	modFlags := hotkeyModifierToFlags(modifier)
	vk := hotkeyKeyToVK(key)

	r, _, err := procRegisterHotKey.Call(0, id, uintptr(modFlags), uintptr(vk))
	if r == 0 {
		return fmt.Errorf("RegisterHotKey failed for ID %d: %v", id, err)
	}
	return nil
}

// unregisterHotkeyWithID unregisters a hotkey with a specific ID
func unregisterHotkeyWithID(id uintptr) {
	procUnregisterHotKey.Call(0, id)
}

// startHotkeyListener starts the hotkey listener for both hotkeys
func startHotkeyListener(
	clipboardCfg config.HotkeyConfig, clipboardCallback func(),
	textCfg config.HotkeyConfig, textCallback func(),
) error {
	stopHotkeyListener()

	// Check if at least one hotkey is enabled
	if !clipboardCfg.Enabled && !textCfg.Enabled {
		return nil
	}

	hotkeyListenerDone = make(chan struct{})
	errChan := make(chan error, 1)

	// Store callbacks
	hotkeyClipboardCallback = clipboardCallback
	hotkeyTextCallback = textCallback

	go func() {
		// Lock this goroutine to the current OS thread.
		// This is CRITICAL for Windows hotkey registration:
		// - RegisterHotKey must be called on a thread with a message queue
		// - The message loop must run on the same thread that registered the hotkey
		// - PostThreadMessage sends messages to a specific thread's queue
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		defer close(hotkeyListenerDone)

		// Store current thread ID for posting quit message later
		hotkeyMu.Lock()
		hotkeyThreadID = windows.GetCurrentThreadId()
		hotkeyMu.Unlock()

		// Register clipboard hotkey if enabled
		if clipboardCfg.Enabled {
			if err := registerHotkeyWithID(hotkeyIDClipboard, clipboardCfg.Modifier, clipboardCfg.Key); err != nil {
				errChan <- err
				return
			}
			hotkeyClipboardRegistered = true
		}

		// Register text hotkey if enabled
		if textCfg.Enabled {
			if err := registerHotkeyWithID(hotkeyIDText, textCfg.Modifier, textCfg.Key); err != nil {
				// Unregister clipboard hotkey if text registration fails
				if hotkeyClipboardRegistered {
					unregisterHotkeyWithID(hotkeyIDClipboard)
					hotkeyClipboardRegistered = false
				}
				errChan <- err
				return
			}
			hotkeyTextRegistered = true
		}

		errChan <- nil

		// Message loop
		var m msg
		for {
			r, _, _ := procPeekMessageW.Call(
				uintptr(unsafe.Pointer(&m)),
				0, 0, 0,
				uintptr(pmRemove),
			)

			if r != 0 {
				if m.Message == wmQuit {
					break
				}
				if m.Message == wmHotkey {
					switch m.WParam {
					case hotkeyIDClipboard:
						if hotkeyClipboardCallback != nil {
							hotkeyClipboardCallback()
						}
					case hotkeyIDText:
						if hotkeyTextCallback != nil {
							hotkeyTextCallback()
						}
					}
				}
			} else {
				time.Sleep(10 * time.Millisecond)
			}
		}

		// Unregister hotkeys on the same thread
		hotkeyMu.Lock()
		if hotkeyClipboardRegistered {
			unregisterHotkeyWithID(hotkeyIDClipboard)
			hotkeyClipboardRegistered = false
		}
		if hotkeyTextRegistered {
			unregisterHotkeyWithID(hotkeyIDText)
			hotkeyTextRegistered = false
		}
		hotkeyMu.Unlock()
	}()

	return <-errChan
}

// stopHotkeyListener stops the hotkey listener goroutine
func stopHotkeyListener() {
	hotkeyMu.Lock()
	threadID := hotkeyThreadID
	done := hotkeyListenerDone
	hotkeyMu.Unlock()

	if done == nil {
		return
	}

	if threadID != 0 {
		procPostThreadMessageW.Call(uintptr(threadID), wmQuit, 0, 0)
	}

	<-done

	hotkeyMu.Lock()
	hotkeyListenerDone = nil
	hotkeyThreadID = 0
	hotkeyClipboardCallback = nil
	hotkeyTextCallback = nil
	hotkeyMu.Unlock()
}

func getForegroundWindow() windows.Handle {
	r, _, _ := procGetForegroundWindow.Call()
	return windows.Handle(r)
}

// setWindowAlwaysOnTop sets the given window handle to always on top or removes that state
func setWindowAlwaysOnTop(hwnd windows.Handle, topmost bool) {
	var insertAfter uintptr
	if topmost {
		insertAfter = hwndTopmost
	} else {
		insertAfter = hwndNoTopmost
	}
	procSetWindowPos.Call(
		uintptr(hwnd),
		insertAfter,
		0, 0, 0, 0,
		uintptr(swpNoMove|swpNoSize|swpNoActivate),
	)
}

// findWindowByTitle finds a window by its title (exact match)
func findWindowByTitle(title string) windows.Handle {
	ptr, _ := windows.UTF16PtrFromString(title)
	r, _, _ := procFindWindowW.Call(0, uintptr(unsafe.Pointer(ptr)))
	return windows.Handle(r)
}

func isWindowVisible(hwnd windows.Handle) bool {
	r, _, _ := procIsWindowVisible.Call(uintptr(hwnd))
	return r != 0
}

func getWindowText(hwnd windows.Handle) string {
	l, _, _ := procGetWindowTextLengthW.Call(uintptr(hwnd))
	length := int(l)
	if length == 0 {
		return ""
	}

	// get buffer from pool
	p := windowTextBufPool.Get().(*[]uint16)
	buf := *p

	// if too small, grow (don’t return shrunk buffer to pool)
	if cap(buf) < length+1 {
		buf = make([]uint16, length+1)
	} else {
		buf = buf[:length+1]
	}

	// call GetWindowTextW
	procGetWindowTextW.Call(
		uintptr(hwnd),
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(length+1),
	)

	// convert to string
	text := windows.UTF16ToString(buf[:length])

	// put buffer back if it's a reasonable size
	if cap(buf) <= 4096 {
		windowTextBufPool.Put(&buf)
	}

	return text
}

func getWindowProcessExeBase(hwnd windows.Handle) string {
	// Get PID for window
	var pid uint32
	procGetWindowThreadProcessId.Call(uintptr(hwnd), uintptr(unsafe.Pointer(&pid)))
	if pid == 0 {
		return ""
	}

	// Open process with minimal rights
	h, err := windows.OpenProcess(processQueryLimitedInformation, false, pid)
	if err != nil {
		return ""
	}
	defer windows.CloseHandle(h)

	// Get buffer from pool
	p := exePathBufPool.Get().(*[]uint16)
	buf := *p
	size := uint32(len(buf))

	// Query the full process path
	r1, _, _ := procQueryFullProcessImageNameW.Call(
		uintptr(h),
		uintptr(0),
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(unsafe.Pointer(&size)),
	)

	var exe string
	if r1 != 0 && size > 0 {
		exe = strings.ToLower(filepath.Base(windows.UTF16ToString(buf[:size])))
	}

	// Put back if not grown too large
	if cap(buf) <= 8192 { // e.g. ~16KB characters ~32KB memory
		exePathBufPool.Put(&buf)
	}

	return exe
}

// getWindowClassName retrieves the window class name (language-independent).
func getWindowClassName(hwnd windows.Handle) string {
	var buf [256]uint16
	n, _, _ := procGetClassNameW.Call(uintptr(hwnd), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if n == 0 {
		return ""
	}
	return strings.ToLower(windows.UTF16ToString(buf[:n]))
}

func shouldIgnoreWindow(hwnd windows.Handle, title string, selfExeLower string) bool {
	t := strings.ToLower(strings.TrimSpace(title))
	if t == "" {
		return true
	}
	// Check window class name first (language-independent, most reliable)
	if cls := getWindowClassName(hwnd); cls != "" {
		if _, ok := ignoredClassNamesLower[cls]; ok {
			return true
		}
	}
	for _, sub := range ignoredTitleSubstringsLower {
		if strings.Contains(t, sub) {
			return true
		}
	}
	exe := getWindowProcessExeBase(hwnd)
	if exe != "" {
		if exe == selfExeLower {
			return true
		}
		if _, ok := ignoredProcessNamesLower[exe]; ok {
			return true
		}
	}
	return false
}

func matchesModifierCompatibilityWindow(hwnd windows.Handle) bool {
	title := strings.ToLower(strings.TrimSpace(getWindowText(hwnd)))
	exe := getWindowProcessExeBase(hwnd)
	if title == "" && exe == "" {
		return false
	}
	for _, rule := range modifierCompatibilityRules {
		if rule.matches(title, exe) {
			return true
		}
	}
	return false
}

func resolveModifierCompatibility(hwnd windows.Handle, setting compatibilityModeSetting) bool {
	switch setting {
	case compatibilityModeForceOn:
		return true
	case compatibilityModeForceOff:
		return false
	default:
		if hwnd == 0 {
			return false
		}
		return matchesModifierCompatibilityWindow(hwnd)
	}
}

func enumWindows(selfExeLower string) []windowInfo {
	var wins []windowInfo
	cb := windows.NewCallback(func(h uintptr, _ uintptr) uintptr {
		hwnd := windows.Handle(h)
		if !isWindowVisible(hwnd) {
			return 1
		}
		title := strings.TrimSpace(getWindowText(hwnd))
		if shouldIgnoreWindow(hwnd, title, selfExeLower) {
			return 1
		}
		wins = append(wins, windowInfo{Hwnd: hwnd, Title: title})
		return 1
	})
	procEnumWindows.Call(cb, 0)
	sort.Slice(wins, func(i, j int) bool {
		return strings.ToLower(wins[i].Title) < strings.ToLower(wins[j].Title)
	})
	return wins
}

func setForegroundWindow(hwnd windows.Handle) bool {
	r, _, _ := procSetForegroundWindow.Call(uintptr(hwnd))
	return r != 0
}

func sendInputCall(ins []input) (uint32, error) {
	if len(ins) == 0 {
		return 0, nil
	}
	ret, _, err := procSendInput.Call(
		uintptr(len(ins)),
		uintptr(unsafe.Pointer(&ins[0])),
		unsafe.Sizeof(input{}),
	)
	if ret == 0 {
		return 0, err
	}
	return uint32(ret), nil
}

func sendUnicodeUnit(u uint16) error {
	inDown := input{
		Type: inputKeyboard,
		Ki: keyboardInput{
			WScan:   u,
			DwFlags: keyeventfUnicode,
		},
	}
	inUp := input{
		Type: inputKeyboard,
		Ki: keyboardInput{
			WScan:   u,
			DwFlags: keyeventfUnicode | keyeventfKeyUp,
		},
	}
	_, err := sendInputCall([]input{inDown, inUp})
	return err
}

func pressVK(vk uint16, down bool) error {
	flags := uint32(0)
	if !down {
		flags = keyeventfKeyUp
	}
	in := input{
		Type: inputKeyboard,
		Ki: keyboardInput{
			WVK:     vk,
			DwFlags: flags,
		},
	}
	_, err := sendInputCall([]input{in})
	return err
}

func pressVKExtended(vk uint16, down bool) error {
	flags := uint32(keyeventfExtended)
	if !down {
		flags |= keyeventfKeyUp
	}
	in := input{
		Type: inputKeyboard,
		Ki: keyboardInput{
			WVK:     vk,
			DwFlags: flags,
		},
	}
	_, err := sendInputCall([]input{in})
	return err
}

func pressShift(down bool, compat bool) error {
	if compat {
		return sendScan(0x2A, false, down)
	}
	return pressVK(vkShift, down)
}

func pressCtrl(down bool, compat bool) error {
	if compat {
		return sendScan(0x1D, false, down)
	}
	return pressVK(vkControl, down)
}

func pressAlt(down bool, compat bool) error {
	if compat {
		return sendScan(0x38, false, down)
	}
	return pressVK(vkMenu, down)
}

func sendScan(sc uint16, extended bool, down bool) error {
	flags := uint32(keyeventfScancode)
	if !down {
		flags |= keyeventfKeyUp
	}
	if extended {
		flags |= keyeventfExtended
	}
	in := input{
		Type: inputKeyboard,
		Ki: keyboardInput{
			WScan:   sc,
			DwFlags: flags,
		},
	}
	_, err := sendInputCall([]input{in})
	return err
}

func tapScan(sc uint16, extended bool) error {
	if err := sendScan(sc, extended, true); err != nil {
		return err
	}
	if err := sendScan(sc, extended, false); err != nil {
		return err
	}
	return nil
}

func mapVirtualKeyEx(vk uint16, hkl windows.Handle) uint16 {
	r, _, _ := procMapVirtualKeyExW.Call(uintptr(vk), uintptr(mapvkVKToVSC), uintptr(hkl))
	return uint16(r & 0xFFFF)
}

func loadHKLByName(name string) windows.Handle {
	if name == "Auto (Use System)" || name == "" {
		h, _, _ := procGetKeyboardLayout.Call(0)
		return windows.Handle(h)
	}

	klid := ""
	switch name {
	case "English (US)":
		klid = "00000409"
	case "US International":
		klid = "00020409"
	case "English (UK)":
		klid = "00000809"
	case "German (DE)":
		klid = "00000407"
	case "French (FR)":
		klid = "0000040C"
	case "Spanish (ES)":
		klid = "0000040A"
	case "Italian (IT)":
		klid = "00000410"
	case "Dutch (NL)":
		klid = "00000413"
	case "Portuguese (BR - ABNT2)":
		klid = "00010416"
	case "Portuguese (PT)":
		klid = "00000816"
	case "Danish (DA)":
		klid = "00000406"
	case "Swedish (SV)":
		klid = "0000041D"
	case "Finnish (FI)":
		klid = "0000040B"
	case "Norwegian (NO)":
		klid = "00000414"
	case "Swiss German (DE-CH)":
		klid = "00000807"
	case "Swiss French (FR-CH)":
		klid = "0000100C"
	case "Polish (Programmers)":
		klid = "00000415"
	case "Czech (CS)":
		klid = "00000405"
	case "Slovak (SK)":
		klid = "0000041B"
	case "Hungarian (HU)":
		klid = "0000040E"
	case "Turkish (Q)":
		klid = "0000041F"
	case "Russian (RU)":
		klid = "00000419"
	case "Ukrainian (UK)":
		klid = "00000422"
	case "Hebrew (HE)":
		klid = "0000040D"
	case "Arabic (AR)":
		klid = "00000401"
	case "Japanese (JP)":
		klid = "00000411"
	case "Korean (KO)":
		klid = "00000412"
	default:
		h, _, _ := procGetKeyboardLayout.Call(0)
		return windows.Handle(h)
	}

	ptr, _ := windows.UTF16PtrFromString(klid)
	h, _, _ := procLoadKeyboardLayoutW.Call(uintptr(unsafe.Pointer(ptr)), uintptr(0))
	return windows.Handle(h)
}

func vkKeyScanEx(r rune, hkl windows.Handle) (vk uint16, shift byte, ok bool) {
	if r > 0xFFFF {
		return 0, 0, false
	}
	ch := uint16(r)
	res, _, _ := procVkKeyScanExW.Call(uintptr(ch), uintptr(hkl))
	v := int16(res)
	if v == -1 {
		return 0, 0, false
	}
	vk = uint16(byte(v & 0xFF))
	shift = byte((v >> 8) & 0xFF)
	return vk, shift, true
}

func sendEnter(hkl windows.Handle) error {
	sc := mapVirtualKeyEx(vkReturn, hkl)
	if sc == 0 {
		return tapScan(28, false)
	}
	return tapScan(sc, false)
}

func sendCharPhysicalFallback(r rune, perCharDelay time.Duration) error {
	s := string(r)
	utf16, err := windows.UTF16FromString(s)
	if err != nil {
		return err
	}
	for _, u := range utf16 {
		if u == 0 {
			continue
		}
		if err := sendUnicodeUnit(u); err != nil {
			return err
		}
		time.Sleep(perCharDelay)
	}
	return nil
}

func releaseModifiers(shift byte, compat bool) {
	// Check if AltGr (Ctrl+Alt = 0x06)
	if (shift & 0x06) == 0x06 {
		// Release Right Alt (AltGr) - scan code 0x38 with extended flag
		_ = sendScan(0x38, true, false)
	} else {
		// Release individual modifiers
		if (shift & 0x04) != 0 {
			_ = pressAlt(false, compat)
		}
		if (shift & 0x02) != 0 {
			_ = pressCtrl(false, compat)
		}
	}
	if (shift & 0x01) != 0 {
		_ = pressShift(false, compat)
	}
}

func isExtendedVK(vk uint16) bool {
	switch vk {
	case 0x25, 0x26, 0x27, 0x28:
		return true
	case 0x21, 0x22, 0x23, 0x24:
		return true
	case 0x2D, 0x2E:
		return true
	default:
		return false
	}
}

func sendCharPhysical(r rune, hkl windows.Handle, perCharDelay time.Duration, useModifierCompat bool) error {
	vk, shift, ok := vkKeyScanEx(r, hkl)
	if !ok {
		return sendCharPhysicalFallback(r, perCharDelay)
	}
	sc := mapVirtualKeyEx(vk, hkl)
	if sc == 0 {
		return sendCharPhysicalFallback(r, perCharDelay)
	}
	if (shift & 0x01) != 0 {
		if err := pressShift(true, useModifierCompat); err != nil {
			return err
		}
	}
	// Check if AltGr is needed (Ctrl+Alt = 0x06)
	if (shift & 0x06) == 0x06 {
		// Use Right Alt (AltGr) - scan code 0x38 with extended flag for better web console compatibility
		if err := sendScan(0x38, true, true); err != nil {
			releaseModifiers(shift, useModifierCompat)
			return err
		}
	} else {
		// Press Ctrl and/or Alt individually if needed
		if (shift & 0x02) != 0 {
			if err := pressCtrl(true, useModifierCompat); err != nil {
				return err
			}
		}
		if (shift & 0x04) != 0 {
			if err := pressAlt(true, useModifierCompat); err != nil {
				releaseModifiers(shift, useModifierCompat)
				return err
			}
		}
	}
	if err := tapScan(sc, isExtendedVK(vk)); err != nil {
		releaseModifiers(shift, useModifierCompat)
		return err
	}
	releaseModifiers(shift, useModifierCompat)
	time.Sleep(perCharDelay)
	return nil
}

func sendText(text string, layout string, perCharDelay time.Duration, useModifierCompat bool, shouldStop func() bool) error {
	hkl := loadHKLByName(layout)
	text = strings.ReplaceAll(text, "\r\n", "\n")

	for _, r := range text {
		if shouldStop != nil && shouldStop() {
			// cancelled by user
			return nil
		}

		if r == '\n' {
			if err := sendEnter(hkl); err != nil {
				return err
			}
			time.Sleep(perCharDelay)
			continue
		}

		if err := sendCharPhysical(r, hkl, perCharDelay, useModifierCompat); err != nil {
			return err
		}
	}

	return nil
}

// truncateRunes limits to n runes, appends "..." if truncated.
func truncateRunes(s string, n int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= n {
		return s
	}
	if n <= 3 {
		return string(r[:n])
	}
	return string(r[:n]) + "..."
}

// load ICO from embedded bytes, with a dev-time disk fallback
func loadAppIcon() fyne.Resource {
	if len(embeddedAppIco) > 0 {
		return fyne.NewStaticResource("app.ico", embeddedAppIco)
	}
	// fallback for `go run` from source
	data, err := os.ReadFile("assets/logo/app.ico")
	if err == nil {
		return fyne.NewStaticResource("app.ico", data)
	}
	return nil
}

// Global variables to hold the type actions (set in main)
var (
	triggerTypeClipboard func()
	triggerTypeText      func()
)

// applyHotkeySettings registers or unregisters the global hotkeys based on config
func applyHotkeySettings(clipboardCfg, textCfg config.HotkeyConfig) {
	stopHotkeyListener()

	if !clipboardCfg.Enabled && !textCfg.Enabled {
		return
	}

	err := startHotkeyListener(
		clipboardCfg, func() {
			if triggerTypeClipboard != nil {
				fyne.Do(func() {
					time.Sleep(1 * time.Second)
					triggerTypeClipboard()
				})
			}
		},
		textCfg, func() {
			if triggerTypeText != nil {
				fyne.Do(func() {
					time.Sleep(1 * time.Second)
					triggerTypeText()
				})
			}
		},
	)
	if err != nil {
		// Hotkey registration failed - continue without hotkeys
		_ = err
	}
}

func main() {
	if len(os.Args) == 2 && (os.Args[1] == mesalaunch.ProbeNativeArg || os.Args[1] == mesalaunch.ProbeMesaArg) {
		status, err := probeOpenGL(os.Args[1] == mesalaunch.ProbeMesaArg)
		if err != nil {
			log.Printf("OpenGL probe: %v", err)
		}
		os.Exit(status)
	}

	// Load configuration from disk
	if err := config.Load(); err != nil {
		// Config load failed, continue with defaults
		_ = err
	}
	cfg := config.Get()

	systemLanguageCode := localization.DetectSystemLanguage()
	// Use saved language preference if set
	selectedLanguageCode := cfg.Language
	effectiveLanguage := selectedLanguageCode
	if effectiveLanguage == "" {
		effectiveLanguage = systemLanguageCode
	}
	setCurrentLabelSet(localization.Labels(effectiveLanguage))
	languageMetas := localization.SupportedLanguages()

	var applyLocalization func(localization.LabelSet)
	var applyLanguageSelection func()

	myApp := app.New()
	myApp.Settings().SetTheme(theme.DarkTheme())

	// set runtime icon (taskbar/window) from embedded resource
	if res := loadAppIcon(); res != nil {
		myApp.SetIcon(res)
	}

	// our own exe base name (lower) to avoid listing ourselves
	selfPath, _ := os.Executable()
	selfExeLower := strings.ToLower(filepath.Base(selfPath))

	w := myApp.NewWindow("goclip")
	w.Resize(fyne.NewSize(800, 460))

	// also set it on the window explicitly
	if res := loadAppIcon(); res != nil {
		w.SetIcon(res)
	}

	// --- Input field with Hide/Show (eye) toggle ---
	inputEntry := widget.NewMultiLineEntry()
	inputEntry.Wrapping = fyne.TextWrapWord

	masked := false
	var eyeBtn *widget.Button
	eyeBtn = widget.NewButtonWithIcon("", theme.VisibilityIcon(), func() {
		masked = !masked
		inputEntry.Password = masked
		if masked {
			eyeBtn.SetIcon(theme.VisibilityOffIcon())
		} else {
			eyeBtn.SetIcon(theme.VisibilityIcon())
		}
		inputEntry.Refresh()
	})
	eyeBtn.Importance = widget.LowImportance

	inputRow := container.NewBorder(nil, nil, nil, eyeBtn, inputEntry)

	statusLabel := widget.NewLabel("")
	statusLabel.Truncation = fyne.TextTruncateEllipsis
	statusCtrl := newStatusController(statusLabel)

	layoutSelect := widget.NewSelect([]string{
		"Auto (Use System)",
		"English (US)",
		"US International",
		"English (UK)",
		"German (DE)",
		"French (FR)",
		"Spanish (ES)",
		"Italian (IT)",
		"Dutch (NL)",
		"Portuguese (BR - ABNT2)",
		"Portuguese (PT)",
		"Danish (DA)",
		"Swedish (SV)",
		"Finnish (FI)",
		"Norwegian (NO)",
		"Swiss German (DE-CH)",
		"Swiss French (FR-CH)",
		"Polish (Programmers)",
		"Czech (CS)",
		"Slovak (SK)",
		"Hungarian (HU)",
		"Turkish (Q)",
		"Russian (RU)",
		"Ukrainian (UK)",
		"Hebrew (HE)",
		"Arabic (AR)",
		"Japanese (JP)",
		"Korean (KO)",
	}, nil)
	layoutSelect.Selected = cfg.KeyboardLayout
	if layoutSelect.Selected == "" {
		layoutSelect.Selected = "Auto (Use System)"
	}

	languageSelect := widget.NewSelect([]string{}, nil)
	languageLabelToCode := make(map[string]string)
	languageSelectUpdating := false
	languageNativeName := func(code string) string {
		for _, meta := range languageMetas {
			if meta.Code == code {
				return meta.NativeName
			}
		}
		return ""
	}

	languageSelect.OnChanged = func(label string) {
		if languageSelectUpdating {
			return
		}
		code, ok := languageLabelToCode[label]
		if !ok {
			return
		}
		if code == selectedLanguageCode {
			return
		}
		selectedLanguageCode = code
		applyLanguageSelection()
	}

	refreshLanguageSelectOptions := func(labels localization.LabelSet) {
		languageSelectUpdating = true
		autoLabel := labels.LanguageAutoOption
		options := make([]string, 0, len(languageMetas)+1)
		languageLabelToCode = map[string]string{autoLabel: ""}
		options = append(options, autoLabel)
		for _, meta := range languageMetas {
			options = append(options, meta.NativeName)
			languageLabelToCode[meta.NativeName] = meta.Code
		}
		selectedLabel := autoLabel
		if selectedLanguageCode != "" {
			if native := languageNativeName(selectedLanguageCode); native != "" {
				selectedLabel = native
			}
		}
		languageSelect.Options = options
		languageSelect.SetSelected(selectedLabel)
		languageSelectUpdating = false
	}

	// --- Typing speed controls (dropdown + optional custom ms field) ---
	speedSelect := widget.NewSelect([]string{}, nil)
	// Initialize speed from config
	currentSpeedOption := speedOptionID(cfg.DefaultSpeedOption)
	if currentSpeedOption == "" {
		currentSpeedOption = speedOptionDefault
	}
	speedLabelToID := make(map[string]speedOptionID)
	speedIDToLabel := make(map[speedOptionID]string)
	speedSelectUpdating := false

	customMsEntry := widget.NewEntry()
	// Initialize custom ms entry with saved value if custom speed is set
	if cfg.CustomSpeedMs > 0 {
		customMsEntry.SetText(strconv.Itoa(cfg.CustomSpeedMs))
	}
	if currentSpeedOption != speedOptionCustom {
		customMsEntry.Hide()
	}

	// Dynamic per-character delay selection
	getPerCharDelay := func(text string) time.Duration {
		switch currentSpeedOption {
		case speedOptionDefault:
			runeCount := 0
			lines := 1
			for _, ch := range text {
				runeCount++
				if ch == '\n' {
					lines++
				}
			}

			if runeCount <= 200 && lines <= 5 {
				return 0
			}

			msByLines := lines
			msByChars := runeCount / 200
			ms := msByLines
			if msByChars > ms {
				ms = msByChars
			}
			if ms < 10 {
				ms = 10
			}
			if ms > 50 {
				ms = 50
			}
			return time.Duration(ms) * time.Millisecond
		case speedOptionMedium:
			return 50 * time.Millisecond
		case speedOptionSlow:
			return 100 * time.Millisecond
		case speedOptionSuperSlow:
			return 250 * time.Millisecond
		case speedOptionCustom:
			v := strings.TrimSpace(customMsEntry.Text)
			if v == "" {
				return 0
			}
			var acc int64
			for _, ch := range v {
				if ch < '0' || ch > '9' {
					return 0
				}
				acc = acc*10 + int64(ch-'0')
				if acc > 10000 {
					acc = 10000
					break
				}
			}
			return time.Duration(acc) * time.Millisecond
		default:
			return 0
		}
	}

	delayLabel := widget.NewLabel("")

	updateDelayLabel := func() {
		if currentSpeedOption != speedOptionDefault {
			delayLabel.Hide()
			return
		}
		delayLabel.Show()
		d := getPerCharDelay(inputEntry.Text)
		labels := getCurrentLabelSet()
		delayLabel.SetText(fmt.Sprintf(labels.DelayLabelFormat, d.Milliseconds()))
	}

	speedSelect.OnChanged = func(label string) {
		if speedSelectUpdating {
			return
		}
		id, ok := speedLabelToID[label]
		if !ok {
			id = speedOptionDefault
		}
		if currentSpeedOption == id {
			return
		}
		currentSpeedOption = id
		if id == speedOptionCustom {
			customMsEntry.Show()
		} else {
			customMsEntry.Hide()
		}
		updateDelayLabel()
	}

	customMsEntry.OnChanged = func(string) {
		updateDelayLabel()
	}

	inputEntry.OnChanged = func(string) {
		updateDelayLabel()
	}

	compatibilityModeSelect := widget.NewSelect([]string{}, nil)
	// Initialize compatibility mode from config
	currentCompatibilitySetting := compatibilityModeSetting(cfg.CompatibilityMode)
	if currentCompatibilitySetting == "" {
		currentCompatibilitySetting = compatibilityModeAuto
	}
	compatibilityLabelToSetting := make(map[string]compatibilityModeSetting)
	compatibilitySettingToLabel := make(map[compatibilityModeSetting]string)
	compatibilitySelectUpdating := false
	compatibilityStatusLabel := widget.NewLabel("")

	// Create a small tappable icon for help
	helpSize := fyne.NewSize(18, 18)

	helpImg := canvas.NewImageFromResource(theme.QuestionIcon())
	helpImg.FillMode = canvas.ImageFillContain
	helpImg.SetMinSize(helpSize)

	compatibilityHelpBtn := widget.NewButton("", func() {
		labels := getCurrentLabelSet()
		dialog.NewInformation(labels.CompatibilityHelpTitle, labels.CompatibilityHelpMessage, w).Show()
	})
	compatibilityHelpBtn.Importance = widget.LowImportance

	// Force the clickable area and the icon to the same fixed size
	compatibilityHelpContainer := container.NewGridWrap(
		helpSize,
		container.NewMax(compatibilityHelpBtn, helpImg),
	)

	var updateCompatibilityStatus func()

	refreshSpeedSelectOptions := func(labels localization.LabelSet) {
		speedSelectUpdating = true
		speedIDToLabel = map[speedOptionID]string{
			speedOptionDefault:   labels.SpeedDefault,
			speedOptionMedium:    labels.SpeedMedium,
			speedOptionSlow:      labels.SpeedSlow,
			speedOptionSuperSlow: labels.SpeedSuperSlow,
			speedOptionCustom:    labels.SpeedCustom,
		}
		speedLabelToID = make(map[string]speedOptionID, len(speedIDToLabel))
		options := make([]string, 0, len(speedOptionOrder))
		for _, id := range speedOptionOrder {
			label := speedIDToLabel[id]
			options = append(options, label)
			speedLabelToID[label] = id
		}
		speedSelect.Options = options
		targetID := currentSpeedOption
		if _, ok := speedIDToLabel[targetID]; !ok {
			targetID = speedOptionDefault
			currentSpeedOption = targetID
		}
		if label, ok := speedIDToLabel[targetID]; ok {
			speedSelect.SetSelected(label)
		}
		if currentSpeedOption == speedOptionCustom {
			customMsEntry.Show()
		} else {
			customMsEntry.Hide()
		}
		speedSelectUpdating = false
	}

	refreshCompatibilitySelectOptions := func(labels localization.LabelSet) {
		compatibilitySelectUpdating = true
		compatibilitySettingToLabel = map[compatibilityModeSetting]string{
			compatibilityModeAuto:     labels.CompatibilityModeAuto,
			compatibilityModeForceOn:  labels.CompatibilityModeOn,
			compatibilityModeForceOff: labels.CompatibilityModeOff,
		}
		compatibilityLabelToSetting = make(map[string]compatibilityModeSetting, len(compatibilityModeOrder))
		options := make([]string, 0, len(compatibilityModeOrder))
		for _, setting := range compatibilityModeOrder {
			label := compatibilitySettingToLabel[setting]
			options = append(options, label)
			compatibilityLabelToSetting[label] = setting
		}
		compatibilityModeSelect.Options = options
		target := currentCompatibilitySetting
		if _, ok := compatibilitySettingToLabel[target]; !ok {
			target = compatibilityModeAuto
			currentCompatibilitySetting = target
		}
		if label, ok := compatibilitySettingToLabel[target]; ok {
			compatibilityModeSelect.SetSelected(label)
		}
		compatibilitySelectUpdating = false
		updateCompatibilityStatus()
	}

	winOptions := []string{}
	winMap := map[string]windows.Handle{}

	var laMu sync.RWMutex
	lastActiveHandle := windows.Handle(0)
	lastActiveTitle := ""
	lastActiveText := binding.NewString()
	updateLastActiveLabel := func() {
		labels := getCurrentLabelSet()
		laMu.RLock()
		title := strings.TrimSpace(lastActiveTitle)
		laMu.RUnlock()
		if title == "" {
			title = labels.LastActiveNone
		}
		_ = lastActiveText.Set(fmt.Sprintf(labels.LastActiveFormat, title))
	}
	updateLastActiveLabel()
	lastActiveLabel := widget.NewLabelWithData(lastActiveText)

	windowSelect := widget.NewSelect(winOptions, nil)

	updateCompatibilityStatus = func() {
		labels := getCurrentLabelSet()
		text := labels.CompatibilityStatusUnknown

		var hwnd windows.Handle
		selected := windowSelect.Selected
		if selected == "" {
			laMu.RLock()
			hwnd = lastActiveHandle
			laMu.RUnlock()
		} else {
			if h, ok := winMap[selected]; ok {
				hwnd = h
			}
		}

		switch currentCompatibilitySetting {
		case compatibilityModeForceOn:
			text = fmt.Sprintf(labels.CompatibilityStatusFormat, labels.CompatibilityStatusActive)
		case compatibilityModeForceOff:
			text = fmt.Sprintf(labels.CompatibilityStatusFormat, labels.CompatibilityStatusInactive)
		default:
			if hwnd == 0 {
				text = labels.CompatibilityStatusUnknown
			} else if matchesModifierCompatibilityWindow(hwnd) {
				text = fmt.Sprintf(labels.CompatibilityStatusFormat, labels.CompatibilityStatusActive)
			} else {
				text = fmt.Sprintf(labels.CompatibilityStatusFormat, labels.CompatibilityStatusInactive)
			}
		}

		fyne.Do(func() {
			compatibilityStatusLabel.SetText(text)
		})
	}

	windowSelect.OnChanged = func(string) {
		updateCompatibilityStatus()
	}

	updateCompatibilityStatus()

	compatibilityModeSelect.OnChanged = func(label string) {
		if compatibilitySelectUpdating {
			return
		}
		setting, ok := compatibilityLabelToSetting[label]
		if !ok {
			setting = compatibilityModeAuto
		}
		if currentCompatibilitySetting == setting {
			return
		}
		currentCompatibilitySetting = setting
		updateCompatibilityStatus()
	}

	clearBtn := widget.NewButton("", func() {
		windowSelect.Selected = ""
		windowSelect.Refresh()
		statusCtrl.Set(statusKeySelectionCleared)
		updateCompatibilityStatus()
	})

	refreshWindows := func() {
		wins := enumWindows(selfExeLower)
		winOptions = []string{}
		winMap = map[string]windows.Handle{}
		for _, wi := range wins {
			short := truncateRunes(wi.Title, 30) // limit to 30 chars in list
			label := fmt.Sprintf("%s (0x%X)", short, uintptr(wi.Hwnd))
			winOptions = append(winOptions, label)
			winMap[label] = wi.Hwnd
		}
		windowSelect.Options = winOptions
		windowSelect.Refresh()
		statusCtrl.Set(statusKeyFoundWindows, len(wins))
		updateCompatibilityStatus()
	}

	refreshBtn := widget.NewButton("", refreshWindows)

	// Start event-driven watcher of foreground windows
	err := startForegroundWatcher(selfExeLower, func(hwnd windows.Handle, title string) {
		t := truncateRunes(title, 30)

		laMu.Lock()
		lastActiveHandle = hwnd
		lastActiveTitle = t
		laMu.Unlock()

		updateLastActiveLabel()
		updateCompatibilityStatus()
	})
	if err != nil {
		statusCtrl.Set(statusKeyWatcherWarning, err.Error())
	}

	// Ensure cleanup when main exits
	defer stopForegroundWatcher()

	// --- Typing state / stop handling ---
	var typingMu sync.Mutex
	typingStopRequested := false

	setStopRequested := func(v bool) {
		typingMu.Lock()
		typingStopRequested = v
		typingMu.Unlock()
	}

	shouldStop := func() bool {
		typingMu.Lock()
		v := typingStopRequested
		typingMu.Unlock()
		return v
	}

	// focus-change abort flag and checkbox
	abortOnFocusChange := cfg.AbortOnFocusChange
	abortFocusCheck := widget.NewCheck("", func(b bool) {
		abortOnFocusChange = b
	})
	abortFocusCheck.SetChecked(cfg.AbortOnFocusChange)

	// always on top flag and checkbox
	var applyAlwaysOnTop func(bool)
	alwaysOnTopCheck := widget.NewCheck("", nil)
	applyAlwaysOnTop = func(topmost bool) {
		// Find our own window by title and apply always on top setting
		// We need to do this on the main thread after the window is created
		go func() {
			// Small delay to ensure the window title is set
			time.Sleep(50 * time.Millisecond)
			hwnd := findWindowByTitle(w.Title())
			if hwnd != 0 {
				setWindowAlwaysOnTop(hwnd, topmost)
			}
		}()
	}
	alwaysOnTopCheck.OnChanged = func(b bool) {
		applyAlwaysOnTop(b)
	}
	alwaysOnTopCheck.SetChecked(cfg.AlwaysOnTop)
	// Apply initial always on top setting
	if cfg.AlwaysOnTop {
		// Set window to always on top on startup
	}

	var typeBtn *widget.Button
	var typeClipboardBtn *widget.Button
	var stopBtn *widget.Button
	var actionContainer *fyne.Container

	setTypingUI := func(active bool) {
		if actionContainer == nil {
			return
		}
		if active {
			if stopBtn != nil {
				actionContainer.Objects = []fyne.CanvasObject{stopBtn}
				actionContainer.Refresh()
			}
		} else {
			if typeBtn != nil && typeClipboardBtn != nil {
				actionContainer.Objects = []fyne.CanvasObject{typeBtn, typeClipboardBtn}
				actionContainer.Refresh()
			}
		}
	}

	// Stop button (shown while typing)
	stopBtn = widget.NewButton("", func() {
		setStopRequested(true)
		statusCtrl.Set(statusKeyStopping)
	})
	stopBtn.Importance = widget.DangerImportance

	// --- Type Button ---
	typeBtn = widget.NewButton("", func() {
		selected := windowSelect.Selected

		laMu.RLock()
		curH := lastActiveHandle
		curTitle := lastActiveTitle
		laMu.RUnlock()

		var hwnd windows.Handle
		if selected == "" {
			hwnd = curH
		} else {
			var ok bool
			hwnd, ok = winMap[selected]
			if !ok || hwnd == 0 {
				statusCtrl.Set(statusKeyWindowUnavailable)
				return
			}
		}

		if hwnd == 0 {
			statusCtrl.Set(statusKeyNoWindow)
			return
		}

		setForegroundWindow(hwnd)
		time.Sleep(150 * time.Millisecond)

		txt := inputEntry.Text
		if txt == "" {
			statusCtrl.Set(statusKeyNothingToType)
			return
		}

		useModifierCompat := resolveModifierCompatibility(hwnd, currentCompatibilitySetting)
		perChar := getPerCharDelay(txt)
		setStopRequested(false)
		setTypingUI(true)
		statusCtrl.Set(statusKeyTyping)

		go func(hwnd windows.Handle, curTitle string, txt string, perChar time.Duration, modifierCompat bool) {
			// stop on user cancel or focus change (if enabled)
			shouldStopWithFocus := func() bool {
				if shouldStop() {
					return true
				}
				if abortOnFocusChange {
					current := getForegroundWindow()
					if current != 0 && current != hwnd {
						return true
					}
				}
				return false
			}

			err := sendText(txt, layoutSelect.Selected, perChar, modifierCompat, shouldStopWithFocus)
			canceled := shouldStopWithFocus()

			title := strings.TrimSpace(getWindowText(hwnd))
			if title == "" {
				title = curTitle
			}
			title = truncateRunes(title, 30)

			fyne.Do(func() {
				if canceled {
					statusCtrl.Set(statusKeyTypingStopped)
				} else if err != nil {
					statusCtrl.Set(statusKeyTypingError, err.Error())
				} else {
					statusCtrl.Set(statusKeyTypedTo, title)
				}
				setTypingUI(false)
				setStopRequested(false)
			})
		}(hwnd, curTitle, txt, perChar, useModifierCompat)
	})

	// --- Type Clipboard Button ---
	typeClipboardBtn = widget.NewButton("", func() {
		selected := windowSelect.Selected

		laMu.RLock()
		curH := lastActiveHandle
		curTitle := lastActiveTitle
		laMu.RUnlock()

		var hwnd windows.Handle
		if selected == "" {
			hwnd = curH
		} else {
			var ok bool
			hwnd, ok = winMap[selected]
			if !ok || hwnd == 0 {
				statusCtrl.Set(statusKeyWindowUnavailable)
				return
			}
		}

		if hwnd == 0 {
			statusCtrl.Set(statusKeyNoWindow)
			return
		}

		setForegroundWindow(hwnd)
		time.Sleep(150 * time.Millisecond)

		txt := w.Clipboard().Content()
		if txt == "" {
			statusCtrl.Set(statusKeyClipboardEmpty)
			return
		}

		useModifierCompat := resolveModifierCompatibility(hwnd, currentCompatibilitySetting)
		perChar := getPerCharDelay(txt)
		setStopRequested(false)
		setTypingUI(true)
		statusCtrl.Set(statusKeyTypingClipboard)

		go func(hwnd windows.Handle, curTitle string, txt string, perChar time.Duration, modifierCompat bool) {
			// stop on user cancel or focus change (if enabled)
			shouldStopWithFocus := func() bool {
				if shouldStop() {
					return true
				}
				if abortOnFocusChange {
					current := getForegroundWindow()
					if current != 0 && current != hwnd {
						return true
					}
				}
				return false
			}

			err := sendText(txt, layoutSelect.Selected, perChar, modifierCompat, shouldStopWithFocus)
			canceled := shouldStopWithFocus()

			title := strings.TrimSpace(getWindowText(hwnd))
			if title == "" {
				title = curTitle
			}
			title = truncateRunes(title, 30)

			fyne.Do(func() {
				if canceled {
					statusCtrl.Set(statusKeyTypingStopped)
				} else if err != nil {
					statusCtrl.Set(statusKeyTypingClipboardError, err.Error())
				} else {
					statusCtrl.Set(statusKeyTypedClipboard, title)
				}
				setTypingUI(false)
				setStopRequested(false)
			})
		}(hwnd, curTitle, txt, perChar, useModifierCompat)
	})

	// Set the global trigger function for hotkey support
	triggerTypeClipboard = func() {
		typeClipboardBtn.OnTapped()
	}

	triggerTypeText = func() {
		typeBtn.OnTapped()
	}

	// Action container that switches between [Type, Type Clipboard] and [Stop]
	actionContainer = container.NewHBox(typeBtn, typeClipboardBtn)

	// Left side: window selector + buttons
	targetWindowLabel := widget.NewLabelWithStyle("", fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
	keyboardLayoutLabel := widget.NewLabelWithStyle("", fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
	typingSpeedLabel := widget.NewLabelWithStyle("", fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
	compatibilityModeLabel := widget.NewLabelWithStyle("", fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
	textToTypeLabel := widget.NewLabelWithStyle("", fyne.TextAlignLeading, fyne.TextStyle{Bold: true})

	// Version label in bottom right
	versionLabel := widget.NewLabel(Version)
	versionLabel.TextStyle = fyne.TextStyle{Italic: true}
	versionLabel.Alignment = fyne.TextAlignTrailing

	// top/header section
	// left side: window selector + buttons + last active
	left := container.NewVBox(
		targetWindowLabel,
		container.NewHBox(windowSelect, clearBtn),
		refreshBtn,
		lastActiveLabel,
	)
	// right side: split into two columns
	compatibilityHeader := container.NewHBox(
		compatibilityModeLabel,
		container.NewCenter(compatibilityHelpContainer),
	)

	// left column on the right side: layout + speed
	rightRight := container.NewVBox(
		keyboardLayoutLabel,
		layoutSelect,
		widget.NewSeparator(),
		typingSpeedLabel,
		speedSelect,
		customMsEntry,
	)

	// right column on the right side: compatibility controls
	rightLeft := container.NewVBox(
		compatibilityHeader,
		compatibilityModeSelect,
		compatibilityStatusLabel,
	)

	// combine into a two-column container
	right := container.NewHBox(
		rightLeft,
		rightRight,
	)
	// assemble header
	header := container.NewBorder(nil, nil, left, right, nil)

	// body/center section
	// center: text to type + input area
	body_center := container.NewBorder(
		textToTypeLabel,
		nil,
		nil,
		nil,
		inputRow,
	)
	// assemble body
	body := container.NewBorder(
		nil,
		nil,
		nil,
		nil,
		body_center,
	)

	//bottom/footer section
	//bottom left: delay label + checkbox + action buttons + status
	bottom_left := container.NewVBox(
		delayLabel,
		actionContainer,
		statusLabel,
	)

	// Settings button (gear icon)
	var settingsBtn *widget.Button
	showSettingsDialog := func() {
		labels := getCurrentLabelSet()

		// Create settings dialog
		settingsWindow := myApp.NewWindow(labels.SettingsTitle)
		settingsWindow.Resize(fyne.NewSize(600, 350))

		// Copy current config
		currentCfg := config.Get()

		// Speed option selector
		settingsSpeedSelect := widget.NewSelect([]string{}, nil)
		settingsSpeedLabelToID := make(map[string]speedOptionID)
		settingsSpeedIDToLabel := make(map[speedOptionID]string)
		settingsCurrentSpeedOption := speedOptionID(currentCfg.DefaultSpeedOption)
		if settingsCurrentSpeedOption == "" {
			settingsCurrentSpeedOption = speedOptionDefault
		}

		// Custom ms entry for settings
		settingsCustomMsEntry := widget.NewEntry()
		if currentCfg.CustomSpeedMs > 0 {
			settingsCustomMsEntry.SetText(strconv.Itoa(currentCfg.CustomSpeedMs))
		}
		settingsCustomMsEntry.SetPlaceHolder(labels.SettingsCustomSpeedMs)
		if settingsCurrentSpeedOption != speedOptionCustom {
			settingsCustomMsEntry.Hide()
		}

		settingsSpeedSelect.OnChanged = func(label string) {
			if id, ok := settingsSpeedLabelToID[label]; ok {
				settingsCurrentSpeedOption = id
				if id == speedOptionCustom {
					settingsCustomMsEntry.Show()
				} else {
					settingsCustomMsEntry.Hide()
				}
			}
		}

		// Populate speed options
		settingsSpeedIDToLabel = map[speedOptionID]string{
			speedOptionDefault:   labels.SpeedDefault,
			speedOptionMedium:    labels.SpeedMedium,
			speedOptionSlow:      labels.SpeedSlow,
			speedOptionSuperSlow: labels.SpeedSuperSlow,
			speedOptionCustom:    labels.SpeedCustom,
		}
		speedOptions := make([]string, 0, len(speedOptionOrder))
		for _, id := range speedOptionOrder {
			label := settingsSpeedIDToLabel[id]
			speedOptions = append(speedOptions, label)
			settingsSpeedLabelToID[label] = id
		}
		settingsSpeedSelect.Options = speedOptions
		if label, ok := settingsSpeedIDToLabel[settingsCurrentSpeedOption]; ok {
			settingsSpeedSelect.SetSelected(label)
		}

		// Keyboard layout selector
		settingsLayoutSelect := widget.NewSelect(layoutSelect.Options, nil)
		settingsLayoutSelect.SetSelected(currentCfg.KeyboardLayout)

		// Compatibility mode selector
		settingsCompatSelect := widget.NewSelect([]string{}, nil)
		settingsCompatLabelToSetting := make(map[string]compatibilityModeSetting)
		settingsCompatSettingToLabel := map[compatibilityModeSetting]string{
			compatibilityModeAuto:     labels.CompatibilityModeAuto,
			compatibilityModeForceOn:  labels.CompatibilityModeOn,
			compatibilityModeForceOff: labels.CompatibilityModeOff,
		}
		compatOptions := make([]string, 0, len(compatibilityModeOrder))
		for _, setting := range compatibilityModeOrder {
			label := settingsCompatSettingToLabel[setting]
			compatOptions = append(compatOptions, label)
			settingsCompatLabelToSetting[label] = setting
		}
		settingsCompatSelect.Options = compatOptions
		settingsCurrentCompatMode := compatibilityModeSetting(currentCfg.CompatibilityMode)
		if label, ok := settingsCompatSettingToLabel[settingsCurrentCompatMode]; ok {
			settingsCompatSelect.SetSelected(label)
		}

		// Abort on focus change checkbox
		settingsAbortFocusCheck := widget.NewCheck(labels.SettingsAbortFocusLabel, nil)
		settingsAbortFocusCheck.SetChecked(currentCfg.AbortOnFocusChange)

		// Always on top checkbox
		settingsAlwaysOnTopCheck := widget.NewCheck(labels.SettingsAlwaysOnTopLabel, nil)
		settingsAlwaysOnTopCheck.SetChecked(currentCfg.AlwaysOnTop)

		// --- Hotkey configuration (two hotkeys) ---
		hotkeyModLabelToValue := map[string]string{
			labels.HotkeyModCtrlAlt:      "ctrl+alt",
			labels.HotkeyModCtrlShift:    "ctrl+shift",
			labels.HotkeyModAltShift:     "alt+shift",
			labels.HotkeyModCtrlAltShift: "ctrl+alt+shift",
		}
		hotkeyModValueToLabel := map[string]string{
			"ctrl+alt":       labels.HotkeyModCtrlAlt,
			"ctrl+shift":     labels.HotkeyModCtrlShift,
			"alt+shift":      labels.HotkeyModAltShift,
			"ctrl+alt+shift": labels.HotkeyModCtrlAltShift,
		}
		modOptions := []string{
			labels.HotkeyModCtrlAlt,
			labels.HotkeyModCtrlShift,
			labels.HotkeyModAltShift,
			labels.HotkeyModCtrlAltShift,
		}

		// Helper to create key entry
		createKeyEntry := func(initial string, placeholder string) *widget.Entry {
			entry := widget.NewEntry()
			entry.SetText(initial)
			entry.SetPlaceHolder(placeholder)
			entry.OnChanged = func(s string) {
				if len(s) > 1 {
					entry.SetText(strings.ToUpper(s[:1]))
				} else if len(s) == 1 {
					entry.SetText(strings.ToUpper(s))
				}
			}
			return entry
		}

		// Clipboard hotkey
		settingsClipboardHotkeyEnabled := widget.NewCheck(labels.SettingsHotkeyClipboardLabel, nil)
		settingsClipboardHotkeyEnabled.SetChecked(currentCfg.HotkeyClipboard.Enabled)
		settingsClipboardModifier := widget.NewSelect(modOptions, nil)
		if lbl, ok := hotkeyModValueToLabel[currentCfg.HotkeyClipboard.Modifier]; ok {
			settingsClipboardModifier.SetSelected(lbl)
		} else {
			settingsClipboardModifier.SetSelected(labels.HotkeyModCtrlAlt)
		}
		settingsClipboardKey := createKeyEntry(currentCfg.HotkeyClipboard.Key, "V")

		// Text hotkey
		settingsTextHotkeyEnabled := widget.NewCheck(labels.SettingsHotkeyTextLabel, nil)
		settingsTextHotkeyEnabled.SetChecked(currentCfg.HotkeyText.Enabled)
		settingsTextModifier := widget.NewSelect(modOptions, nil)
		if lbl, ok := hotkeyModValueToLabel[currentCfg.HotkeyText.Modifier]; ok {
			settingsTextModifier.SetSelected(lbl)
		} else {
			settingsTextModifier.SetSelected(labels.HotkeyModCtrlAlt)
		}
		settingsTextKey := createKeyEntry(currentCfg.HotkeyText.Key, "T")

		// Language selector
		settingsLanguageSelect := widget.NewSelect(languageSelect.Options, nil)
		settingsLanguageLabelToCode := make(map[string]string)
		autoLabel := labels.LanguageAutoOption
		settingsLanguageLabelToCode[autoLabel] = ""
		for _, meta := range languageMetas {
			settingsLanguageLabelToCode[meta.NativeName] = meta.Code
		}

		selectedLabel := autoLabel
		if currentCfg.Language != "" {
			for _, meta := range languageMetas {
				if meta.Code == currentCfg.Language {
					selectedLabel = meta.NativeName
					break
				}
			}
		}
		settingsLanguageSelect.SetSelected(selectedLabel)

		// Status label for save confirmation
		settingsStatusLabel := widget.NewLabel("")

		// Save button
		saveBtn := widget.NewButton(labels.SettingsSaveButton, func() {
			// Get clipboard hotkey values
			clipboardMod := "ctrl+alt"
			if val, ok := hotkeyModLabelToValue[settingsClipboardModifier.Selected]; ok {
				clipboardMod = val
			}
			clipboardKey := strings.ToUpper(strings.TrimSpace(settingsClipboardKey.Text))
			if clipboardKey == "" {
				clipboardKey = "V"
			}

			// Get text hotkey values
			textMod := "ctrl+alt"
			if val, ok := hotkeyModLabelToValue[settingsTextModifier.Selected]; ok {
				textMod = val
			}
			textKey := strings.ToUpper(strings.TrimSpace(settingsTextKey.Text))
			if textKey == "" {
				textKey = "T"
			}

			// Build new config from form
			newCfg := config.Config{
				DefaultSpeedOption: config.SpeedOption(settingsCurrentSpeedOption),
				CustomSpeedMs:      0,
				KeyboardLayout:     settingsLayoutSelect.Selected,
				CompatibilityMode:  config.CompatibilityMode(settingsCurrentCompatMode),
				AbortOnFocusChange: settingsAbortFocusCheck.Checked,
				Language:           settingsLanguageLabelToCode[settingsLanguageSelect.Selected],
				AlwaysOnTop:        settingsAlwaysOnTopCheck.Checked,
				HotkeyClipboard: config.HotkeyConfig{
					Enabled:  settingsClipboardHotkeyEnabled.Checked,
					Modifier: clipboardMod,
					Key:      clipboardKey,
				},
				HotkeyText: config.HotkeyConfig{
					Enabled:  settingsTextHotkeyEnabled.Checked,
					Modifier: textMod,
					Key:      textKey,
				},
			}

			// Parse custom speed if custom is selected
			if settingsCurrentSpeedOption == speedOptionCustom {
				if val := strings.TrimSpace(settingsCustomMsEntry.Text); val != "" {
					if ms, err := strconv.Atoi(val); err == nil && ms >= 0 && ms <= 10000 {
						newCfg.CustomSpeedMs = ms
					}
				}
			}

			// Handle compatibility mode selection change
			if label := settingsCompatSelect.Selected; label != "" {
				if setting, ok := settingsCompatLabelToSetting[label]; ok {
					newCfg.CompatibilityMode = config.CompatibilityMode(setting)
				}
			}

			// Save config
			if err := config.SaveConfig(newCfg); err != nil {
				dialog.ShowError(err, settingsWindow)
				return
			}

			// Apply settings to main window
			currentSpeedOption = speedOptionID(newCfg.DefaultSpeedOption)
			if currentSpeedOption == speedOptionCustom && newCfg.CustomSpeedMs > 0 {
				customMsEntry.SetText(strconv.Itoa(newCfg.CustomSpeedMs))
				customMsEntry.Show()
			} else if currentSpeedOption != speedOptionCustom {
				customMsEntry.Hide()
			}
			if label, ok := speedIDToLabel[currentSpeedOption]; ok {
				speedSelect.SetSelected(label)
			}

			layoutSelect.SetSelected(newCfg.KeyboardLayout)

			currentCompatibilitySetting = compatibilityModeSetting(newCfg.CompatibilityMode)
			if label, ok := compatibilitySettingToLabel[currentCompatibilitySetting]; ok {
				compatibilityModeSelect.SetSelected(label)
			}

			abortOnFocusChange = newCfg.AbortOnFocusChange
			abortFocusCheck.SetChecked(newCfg.AbortOnFocusChange)

			// Apply always on top setting
			alwaysOnTopCheck.SetChecked(newCfg.AlwaysOnTop)
			applyAlwaysOnTop(newCfg.AlwaysOnTop)

			// Apply hotkey settings
			applyHotkeySettings(newCfg.HotkeyClipboard, newCfg.HotkeyText)

			// Apply language change
			selectedLanguageCode = newCfg.Language
			applyLanguageSelection()

			updateDelayLabel()
			updateCompatibilityStatus()

			settingsStatusLabel.SetText(labels.SettingsSavedStatus)
			settingsStatusLabel.Refresh()

			// Close the settings window after saving
			settingsWindow.Close()
		})
		saveBtn.Importance = widget.HighImportance

		// Cancel button
		cancelBtn := widget.NewButton(labels.SettingsCancelButton, func() {
			settingsWindow.Close()
		})

		// Reset button
		resetBtn := widget.NewButton(labels.SettingsResetButton, func() {
			dialog.ShowConfirm(
				labels.SettingsResetConfirmTitle,
				labels.SettingsResetConfirmMessage,
				func(confirmed bool) {
					if confirmed {
						defaultCfg := config.DefaultConfig()
						if err := config.SaveConfig(defaultCfg); err != nil {
							dialog.ShowError(err, settingsWindow)
							return
						}
						settingsWindow.Close()

						// Reload and apply defaults
						_ = config.Load()
						cfg := config.Get()

						currentSpeedOption = speedOptionID(cfg.DefaultSpeedOption)
						if label, ok := speedIDToLabel[currentSpeedOption]; ok {
							speedSelect.SetSelected(label)
						}
						customMsEntry.SetText("")
						customMsEntry.Hide()

						layoutSelect.SetSelected(cfg.KeyboardLayout)

						currentCompatibilitySetting = compatibilityModeSetting(cfg.CompatibilityMode)
						if label, ok := compatibilitySettingToLabel[currentCompatibilitySetting]; ok {
							compatibilityModeSelect.SetSelected(label)
						}

						abortOnFocusChange = cfg.AbortOnFocusChange
						abortFocusCheck.SetChecked(cfg.AbortOnFocusChange)

						// Reset always on top
						alwaysOnTopCheck.SetChecked(cfg.AlwaysOnTop)
						applyAlwaysOnTop(cfg.AlwaysOnTop)

						// Reset hotkeys
						applyHotkeySettings(cfg.HotkeyClipboard, cfg.HotkeyText)

						selectedLanguageCode = cfg.Language
						applyLanguageSelection()

						updateDelayLabel()
						updateCompatibilityStatus()
					}
				},
				settingsWindow,
			)
		})
		resetBtn.Importance = widget.WarningImportance

		// Create settings form with two-column layout
		// Left column
		leftColumn := container.NewVBox(
			widget.NewLabelWithStyle(labels.SettingsDefaultSpeedHeading, fyne.TextAlignLeading, fyne.TextStyle{Bold: true}),
			settingsSpeedSelect,
			settingsCustomMsEntry,
			widget.NewSeparator(),

			widget.NewLabelWithStyle(labels.SettingsKeyboardLayoutLabel, fyne.TextAlignLeading, fyne.TextStyle{Bold: true}),
			settingsLayoutSelect,
			widget.NewSeparator(),

			widget.NewLabelWithStyle(labels.SettingsCompatibilityLabel, fyne.TextAlignLeading, fyne.TextStyle{Bold: true}),
			settingsCompatSelect,
		)

		// Right column
		rightColumn := container.NewVBox(
			widget.NewLabelWithStyle(labels.SettingsHotkeysHeading, fyne.TextAlignLeading, fyne.TextStyle{Bold: true}),
			container.NewHBox(
				settingsClipboardHotkeyEnabled,
				settingsClipboardModifier,
				widget.NewLabel("+"),
				settingsClipboardKey,
			),
			container.NewHBox(
				settingsTextHotkeyEnabled,
				settingsTextModifier,
				widget.NewLabel("+"),
				settingsTextKey,
			),
			widget.NewSeparator(),

			widget.NewLabelWithStyle(labels.SettingsLanguageLabel, fyne.TextAlignLeading, fyne.TextStyle{Bold: true}),
			settingsLanguageSelect,
			widget.NewSeparator(),

			settingsAbortFocusCheck,
			settingsAlwaysOnTopCheck,
		)

		// Two-column layout
		columnsContainer := container.NewHBox(
			leftColumn,
			widget.NewSeparator(),
			rightColumn,
		)

		settingsContent := container.NewVBox(
			columnsContainer,
			widget.NewSeparator(),
			container.NewHBox(saveBtn, cancelBtn, resetBtn),
			settingsStatusLabel,
		)

		scrollContainer := container.NewVScroll(settingsContent)
		settingsWindow.SetContent(scrollContainer)
		settingsWindow.Show()
	}

	settingsBtn = widget.NewButtonWithIcon("", theme.SettingsIcon(), showSettingsDialog)
	settingsBtn.Importance = widget.LowImportance

	// bottom right: settings button + version
	bottom_right := container.NewVBox(
		abortFocusCheck,
		alwaysOnTopCheck,
		settingsBtn,
		versionLabel,
	)
	// assemble footer
	footer := container.NewBorder(
		nil,
		nil,
		bottom_left,
		bottom_right,
		nil,
	)

	content := container.NewBorder(header, footer, nil, nil, body)
	w.SetContent(content)

	applyLocalization = func(labels localization.LabelSet) {
		w.SetTitle(labels.AppTitle)
		inputEntry.SetPlaceHolder(labels.InputPlaceholder)
		targetWindowLabel.SetText(labels.TargetWindowHeading)
		keyboardLayoutLabel.SetText(labels.KeyboardLayoutHeading)
		typingSpeedLabel.SetText(labels.TypingSpeedHeading)
		compatibilityModeLabel.SetText(labels.CompatibilityModeHeading)
		textToTypeLabel.SetText(labels.TextToTypeHeading)
		clearBtn.SetText(labels.ClearButton)
		refreshBtn.SetText(labels.RefreshWindowsButton)
		typeBtn.SetText(labels.TypeButton)
		typeClipboardBtn.SetText(labels.TypeClipboardButton)
		stopBtn.SetText(labels.StopButton)
		settingsBtn.SetText(labels.SettingsButton)
		abortFocusCheck.SetText(labels.AbortOnFocusChange)
		alwaysOnTopCheck.SetText(labels.AlwaysOnTop)
		customMsEntry.SetPlaceHolder(labels.CustomMsPlaceholder)
		windowSelect.PlaceHolder = labels.WindowPlaceholder
		windowSelect.Refresh()
		refreshSpeedSelectOptions(labels)
		refreshCompatibilitySelectOptions(labels)
		refreshLanguageSelectOptions(labels)
		updateLastActiveLabel()
		updateDelayLabel()
		statusCtrl.Refresh()
		updateCompatibilityStatus()
	}

	applyLanguageSelection = func() {
		effectiveCode := selectedLanguageCode
		if effectiveCode == "" {
			effectiveCode = systemLanguageCode
		}
		effectiveCode = localization.ResolveCode(effectiveCode)
		labels := localization.Labels(effectiveCode)
		setCurrentLabelSet(labels)
		applyLocalization(labels)
	}

	applyLanguageSelection()

	updateDelayLabel()
	refreshWindows()

	// Apply initial always on top setting after window is shown
	if cfg.AlwaysOnTop {
		applyAlwaysOnTop(true)
	}

	// Apply initial hotkey settings
	applyHotkeySettings(cfg.HotkeyClipboard, cfg.HotkeyText)

	// Ensure hotkey cleanup on exit
	defer stopHotkeyListener()

	w.ShowAndRun()
}
