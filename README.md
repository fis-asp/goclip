<div align="center">
<p align="center">
  <img src="assets/logo/app.png" alt="Logo" width="200">
</p>



[![GitHub release (latest by date)](https://img.shields.io/github/v/release/fis-asp/goclip?color=blueviolet&logoColor=blueviolet&logo=github&style=flat-square)]()
[![GitHub all releases](https://img.shields.io/github/downloads/fis-asp/goclip/total?label=Downloads&color=blue&logo=github&logoColor=blue&style=flat-square)]()
[![GitHub Repo stars](https://img.shields.io/github/stars/fis-asp/goclip?color=lightblue&logoColor=lightblue&logo=github&style=flat-square)]()
[![GitHub top language](https://img.shields.io/github/languages/top/fis-asp/goclip?color=yellow&logo=python&logoColor=yellow&style=flat-square)]()
[![GitHub last commit](https://img.shields.io/github/last-commit/fis-asp/goclip?color=brightgreen&logo=git&logoColor=brightgreen&style=flat-square)]()
[![Build goclip (Windows)](https://github.com/fis-asp/goclip/actions/workflows/build-windows.yml/badge.svg)](https://github.com/fis-asp/goclip/actions/workflows/build-windows.yml)
[![Build goclip (macOS)](https://github.com/fis-asp/goclip/actions/workflows/build-macos.yml/badge.svg)](https://github.com/fis-asp/goclip/actions/workflows/build-macos.yml)
</div>



# goclip

A cross-platform tool (Windows & macOS) that types text into any focused window (even web/VNC/VM consoles) using real keyboard events.  
Built with [Fyne](https://fyne.io/) for a clean dark-mode GUI.

<img width="800" height="460" alt="image" src="https://github.com/user-attachments/assets/d71dd2de-addf-4e4e-b22c-73b8c244f3a7" />

---

## Why?

Some apps and browser-embedded consoles (e.g. VMware/KVM) ignore Unicode paste or `WM_CHAR` messages. goclip simulates physical key presses using OS-native APIs, so those consoles receive input exactly like a real keyboard would.

- **Windows**: Uses scan codes via `SendInput` with `VkKeyScanExW`/`MapVirtualKeyExW`
- **macOS**: Uses Core Graphics events (`CGEvent`) for keyboard simulation

---

## Features

- **Target window selection** from a dropdown  
  - Or click **Clear** → nothing selected means **“use last active window”** automatically.
  - On Windows, dragging GoClip by its title bar does not take focus from the previous window. GoClip and the `EAWorkWindow` helper are excluded from target tracking regardless of the UI language.
- **Layout-aware typing** using OS keyboard layouts
  - **Windows**: Multiple keyboard layouts supported via `VkKeyScanExW`/`MapVirtualKeyExW` with scan codes
  - **macOS**: Uses system keyboard layout with Unicode character injection
  - **Unicode fallback** for unmappable characters.
- **Modifier compatibility mode** that sends Alt/Shift/AltGr via hardware scan codes for stubborn consoles (Citrix Workspace, HPE iLO, etc.)
- **Modern dark-mode GUI** (Fyne)
- **Localized UI** – auto-detects your OS language with an in-app dropdown to switch (currently English & German)
- **No install required** – portable executables, with an optional Windows Mesa fallback
- **Cross-platform** – Windows and macOS supported

### Modifier Compatibility Mode

Many remote console apps swallow modifier keys, so goclip exposes a dedicated **Modifier Compatibility** selector (Auto / Force On / Force Off). The Auto mode watches the selected/last active window and seamlessly flips to hardware scan-code modifiers for known problematic apps, including:

- **Citrix Workspace / Viewer** (`wfica32.exe`, `CitrixWorkspace.exe`, `CDViewer.exe`, etc.)
- **HPE iLO Integrated Remote Console** (all native and rebranded console launchers)

If another tool misbehaves, simply set the selector to **Force On** to keep modifiers in scan-code mode for that session.

---

## Example Demo (VMware VM Console)
- the example shows, how the multilanguage input works
- the starting point is USA Layout, and a chain of random test comands and at the end a loadkey to change to german keyboard layout
- then a quick change in the GUI to german target language
- and firing the same commands again
- (the purple bar around gui is for always on top)
![chrome_2025 08 13_20 05_1016](https://github.com/user-attachments/assets/776b43b0-fcda-458e-b40a-13eeacd5600f)




---
## Supported keyboard layouts

### Windows

- Auto (Use System)
- English (US)
- US International
- English (UK)
- German (DE)
- French (FR)
- Spanish (ES)
- Italian (IT)
- Dutch (NL)
- Portuguese (BR - ABNT2)
- Portuguese (PT)
- Danish (DA)
- Swedish (SV)
- Finnish (FI)
- Norwegian (NO)
- Swiss German (DE-CH)
- Swiss French (FR-CH)
- Polish (Programmers)
- Czech (CS)
- Slovak (SK)
- Hungarian (HU)
- Turkish (Q)
- Russian (RU)
- Ukrainian (UK)
- Hebrew (HE)
- Arabic (AR)
- Japanese (JP)
- Korean (KO)

### macOS
macOS automatically uses the system keyboard layout. All Unicode characters are supported.

> Tip: If your target system uses a different layout than your local PC, pick the layout that matches the **target**. The mapping is performed using that layout’s OS keyboard table.

---

## How it works (high level)

### Windows
- Resolves each character (based on the chosen layout) with `VkKeyScanExW` → **virtual key** + required **modifiers**.
- Converts VK → hardware **scan code** via `MapVirtualKeyExW`.
- Sends **press/release** events with `SendInput` and `KEYEVENTF_SCANCODE`.
- If mapping fails (e.g., emoji), falls back to **Unicode injection**.

### macOS
- Uses Core Graphics (`CGEvent`) to create keyboard events
- Directly injects Unicode characters for maximum compatibility
- Activates target application before typing
- Uses `CGWindowListCopyWindowInfo` to enumerate windows

This is why web consoles and VMs that ignore paste/Unicode still receive keystrokes.

---

## Requirements

### Windows
- Windows 10/11 (x64)
- Go 1.27.5 or later (to build)
- CGO toolchain (MinGW-w64) for Fyne

### macOS
- macOS 13 (Ventura) or later
- Go 1.27.5 or later (to build)
- Xcode Command Line Tools (for CGO)

---

## Build

### Windows

```powershell
# in the project root
go mod tidy
go build -trimpath -ldflags="-H=windowsgui -s -w" -o goclip.exe .
```

> The `-H=windowsgui` flag hides the console window for a cleaner UX.

If you need MinGW-w64 for CGO on the GitHub runner, see the provided workflow.

To also build `goclip-windows-amd64-mesa.exe`, use PowerShell 7 and 7-Zip:

```powershell
New-Item -ItemType Directory -Force dist | Out-Null
go build -mod=readonly -trimpath -ldflags="-H=windowsgui -s -w" -o dist/goclip-windows-amd64.exe .
./scripts/build-windows-mesa.ps1 -NativeExe dist/goclip-windows-amd64.exe -Version dev -SevenZip "C:\Program Files\7-Zip\7z.exe"
```

The script verifies the pinned Mesa archive and bundles only its two x64 OpenGL DLLs, the native goclip executable, and third-party notices. It also produces a notices archive and a CycloneDX SBOM for the Mesa payload.

### macOS

```bash
# in the project root
go mod tidy
go build -trimpath -ldflags="-s -w" -o goclip .
```

The built binary can be run directly or packaged into an `.app` bundle for distribution.

---

## Run

**Windows:** Use `goclip-windows-amd64.exe` if native OpenGL works. On a VM or when you want automatic fallback, use `goclip-windows-amd64-mesa.exe`. It checks for a native OpenGL 2.1 window in the current session first. If that context is unsupported, it runs goclip with Mesa LLVMpipe (CPU rendering). The launcher stages the executable in a temporary directory under `%LOCALAPPDATA%`, stages the Mesa DLLs only for fallback, and cleans up after goclip exits. It does not modify system OpenGL files or require administrator access. If Windows application control blocks the staged executable or DLLs, use an approved deployment rather than disabling the policy.

1. Launch **goclip** (on Windows: `goclip.exe`, on macOS: `./goclip` or double-click the app).
2. Pick **Keyboard Layout** (Windows only - or keep "Auto (Use System)"). On macOS, the system layout is used automatically.
3. Select a **Target Window** from the dropdown, or press **Clear** so no selection → it will use the **last active** window.
4. Type your text in the big box.
5. Click **Type**.  
   goclip briefly focuses the target window and injects keystrokes.

---

## GitHub Actions (preconfigured)

This repo includes workflows to build and publish binaries on push and tags:

### Windows workflow
```
.github/workflows/build-windows.yml
```

- Runs on `windows-latest`
- Installs **MinGW-w64** for CGO
- Builds `goclip-windows-amd64.exe` and the optional `goclip-windows-amd64-mesa.exe` launcher
- Uploads both builds for testing, including on pull requests (which do not publish releases)
- On tags (`v*`) also creates a **GitHub Release** and attaches the files
- Publishes the Mesa launcher, notices, and SBOM only when the repository variable `PUBLISH_WINDOWS_MESA` is `true`. The release includes both `goclip-windows-amd64-mesa.exe` and a versioned copy named `goclip-v<version>-windows-amd64-mesa.exe`. Before enabling publication, review the bundled dependency notices and verify that the launcher opens and types into the intended target both on a native Windows PC and in the affected VM session. On the PC, the child process should load the system `opengl32.dll`; on the VM, it should load `opengl32.dll` and `libgallium_wgl.dll` from the staged `mesa` directory.

### macOS workflow
```
.github/workflows/build-macos.yml
```

- Runs on `macos-latest`
- Builds for both `arm64` (Apple Silicon) and `amd64` (Intel)
- Creates a universal binary that works on both architectures
- Uploads all variants as artifacts
- On tags (`v*`) also creates a **GitHub Release** and attaches the files


---

## GitLab CI/CD Pipeline

This repository includes a GitLab CI/CD pipeline that automatically generates a Software Bill of Materials (SBOM) using [CycloneDX](https://github.com/CycloneDX/cyclonedx-gomod) and uploads it to the internal Dependency-Track system.

### Pipeline Behavior

The pipeline consists of two stages:
1. **dependency-track-generate**: Generates SBOM from `go.mod` using CycloneDX
2. **dependency-track-upload**: Uploads the generated SBOM to Dependency-Track

---

## Notes & limitations

### Windows
- **Elevation:** Windows blocks sending input from a non-elevated process to an **elevated** target (UAC). If you need to type into admin apps, run goclip **as Administrator**.
- **Focus rules:** Windows sometimes restricts focus changes. We try to foreground the target just before typing, but if the target is stubborn, click it once to focus, then press **Type**.
- **CJK/IME:** For Japanese/Korean/Chinese and other IME-based input, ASCII works via scan codes. Composed characters may require IME state; Unicode fallback helps, but some web consoles ignore Unicode entirely.

### macOS
- **Accessibility permissions:** macOS may prompt for accessibility permissions the first time you run goclip. Grant access in **System Preferences > Security & Privacy > Privacy > Accessibility**.
- **App activation:** Some apps may not activate properly. If typing doesn't work, click the target window first, then press **Type**.
- **Unicode support:** macOS uses Unicode character injection for all characters, which works in most applications.

### Common (both platforms)
- **Browser consoles:** Ensure the console iframe has focus (click into it once).

---

## Add / customize layouts (Windows only)

On Windows, layouts are loaded by **KLID** (keyboard layout ID) using `LoadKeyboardLayoutW`. To add more entries, extend the `loadHKLByName` switch in `main.go` with the appropriate KLID:

```go
func loadHKLByName(name string) windows.Handle {
  if name == "Auto (Use System)" || name == "" {
    h, _, _ := procGetKeyboardLayout.Call(0)
    return windows.Handle(h)
  }
  klid := ""
  switch name {
  case "Belgian (Period)":
    klid = "0000080C" // example
  // add more here...
  default:
    h, _, _ := procGetKeyboardLayout.Call(0)
    return windows.Handle(h)
  }
  ptr, _ := windows.UTF16PtrFromString(klid)
  h, _, _ := procLoadKeyboardLayoutW.Call(uintptr(unsafe.Pointer(ptr)), uintptr(0))
  return windows.Handle(h)
}
```

---

## License

MIT
