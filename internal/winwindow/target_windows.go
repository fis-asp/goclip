//go:build windows

// Win32 window identity and filtering for typing targets.
package winwindow

import (
	"path/filepath"
	"strings"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	user32 = windows.NewLazySystemDLL("user32.dll")

	procGetForegroundWindow      = user32.NewProc("GetForegroundWindow")
	procGetWindowThreadProcessId = user32.NewProc("GetWindowThreadProcessId")
	procGetClassNameW            = user32.NewProc("GetClassNameW")
)

var exePathBufPool = sync.Pool{
	New: func() any {
		buf := make([]uint16, 1024)
		return &buf
	},
}

// Internal name of the window-arrangement helper, not a translated caption.
const arrangementHelperNameLower = "eaworkwindow"

var ignoredTitleSubstringsLower = []string{
	"task switch",              // EN: Task Switching
	"task view",                // EN: Task View (Win+Tab)
	"program manager",          // desktop shell surface
	"aufgabenansicht",          // DE: Task View
	"aufgabenumschaltung",      // DE: Task Switching
	"vue des tâches",           // FR: Task View
	"changement de tâches",     // FR: Task Switching
	"vista de tareas",          // ES: Task View
	"visualizzazione attività", // IT: Task View
	"taakweergave",             // NL: Task View
	"visão de tarefas",         // PT: Task View
	"vista de tarefas",         // PT-BR: Task View
	"aktivitetsvy",             // SV: Task View
	"tehtävänäkymä",            // FI: Task View
	"oppgavevisning",           // NO: Task View
}

var ignoredClassNamesLower = map[string]struct{}{
	"taskswitcherwnd":            {}, // Classic Alt+Tab
	"taskswitcheroverlaywnd":     {}, // Alt+Tab overlay
	"multitaskingviewframe":      {}, // Win10/11 modern Alt+Tab & Task View
	"windows.ui.core.corewindow": {}, // UWP system windows (Start menu, Task View)
	arrangementHelperNameLower:   {},
}

// Foreground returns the current foreground window, or zero when there is none.
func Foreground() windows.Handle {
	hwnd, _, _ := procGetForegroundWindow.Call()
	return windows.Handle(hwnd)
}

func processID(hwnd windows.Handle) uint32 {
	var pid uint32
	procGetWindowThreadProcessId.Call(uintptr(hwnd), uintptr(unsafe.Pointer(&pid)))
	return pid
}

// ProcessExeBase returns the lowercase executable basename if it can be read.
func ProcessExeBase(hwnd windows.Handle) string {
	return processExeBase(processID(hwnd))
}

func processExeBase(pid uint32) string {
	if pid == 0 {
		return ""
	}
	process, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return ""
	}
	defer windows.CloseHandle(process)

	p := exePathBufPool.Get().(*[]uint16)
	defer exePathBufPool.Put(p)
	path := *p
	size := uint32(len(path))
	if err := windows.QueryFullProcessImageName(process, 0, &path[0], &size); err != nil || size == 0 {
		return ""
	}
	return strings.ToLower(filepath.Base(windows.UTF16ToString(path[:size])))
}

func windowClassName(hwnd windows.Handle) string {
	var buf [256]uint16
	n, _, _ := procGetClassNameW.Call(uintptr(hwnd), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	return strings.ToLower(windows.UTF16ToString(buf[:n]))
}

func isIgnoredWindowTitle(title string) bool {
	title = strings.ToLower(strings.TrimSpace(title))
	if title == "" || title == arrangementHelperNameLower {
		return true
	}
	for _, ignored := range ignoredTitleSubstringsLower {
		if strings.Contains(title, ignored) {
			return true
		}
	}
	return false
}

// IgnoreTarget reports whether a window is GoClip itself or an unsuitable typing target.
func IgnoreTarget(hwnd windows.Handle, title string, selfExeLower string) bool {
	pid := processID(hwnd)
	if pid == 0 || pid == windows.GetCurrentProcessId() || isIgnoredWindowTitle(title) {
		return true
	}
	if _, ignored := ignoredClassNamesLower[windowClassName(hwnd)]; ignored {
		return true
	}
	exe := processExeBase(pid)
	return exe != "" && (exe == selfExeLower || exe == "goclip.exe")
}
