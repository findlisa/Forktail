//go:build windows

package main

import (
	_ "embed"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

//go:embed cove_tray_icon.png
var coveTrayIconPNG []byte

var (
	user32DLL                    = windows.NewLazySystemDLL("user32.dll")
	shell32DLL                   = windows.NewLazySystemDLL("shell32.dll")
	kernel32DLL                  = windows.NewLazySystemDLL("kernel32.dll")
	procRegisterClassExW         = user32DLL.NewProc("RegisterClassExW")
	procCreateWindowExW          = user32DLL.NewProc("CreateWindowExW")
	procDefWindowProcW           = user32DLL.NewProc("DefWindowProcW")
	procDestroyWindow            = user32DLL.NewProc("DestroyWindow")
	procPostQuitMessage          = user32DLL.NewProc("PostQuitMessage")
	procPostMessageW             = user32DLL.NewProc("PostMessageW")
	procGetMessageW              = user32DLL.NewProc("GetMessageW")
	procTranslateMessage         = user32DLL.NewProc("TranslateMessage")
	procDispatchMessageW         = user32DLL.NewProc("DispatchMessageW")
	procCreatePopupMenu          = user32DLL.NewProc("CreatePopupMenu")
	procAppendMenuW              = user32DLL.NewProc("AppendMenuW")
	procTrackPopupMenu           = user32DLL.NewProc("TrackPopupMenu")
	procDestroyMenu              = user32DLL.NewProc("DestroyMenu")
	procSetForegroundWindow      = user32DLL.NewProc("SetForegroundWindow")
	procGetCursorPos             = user32DLL.NewProc("GetCursorPos")
	procLoadIconW                = user32DLL.NewProc("LoadIconW")
	procCreateIconFromResourceEx = user32DLL.NewProc("CreateIconFromResourceEx")
	procDestroyIcon              = user32DLL.NewProc("DestroyIcon")
	procMessageBoxW              = user32DLL.NewProc("MessageBoxW")
	procShellNotifyIconW         = shell32DLL.NewProc("Shell_NotifyIconW")
	procGetModuleHandleW         = kernel32DLL.NewProc("GetModuleHandleW")
)

const (
	wmDestroy     = 0x0002
	wmCommand     = 0x0111
	wmApp         = 0x8000
	wmTrayEvent   = wmApp + 1
	wmLButtonUp   = 0x0202
	wmLButtonDbl  = 0x0203
	wmRButtonUp   = 0x0205
	wmContextMenu = 0x007B

	nimAdd    = 0x00000000
	nimDelete = 0x00000002

	nifMessage = 0x00000001
	nifIcon    = 0x00000002
	nifTip     = 0x00000004

	mfString    = 0x00000000
	mfSeparator = 0x00000800

	tpmLeftAlign   = 0x0000
	tpmBottomAlign = 0x0020
	tpmRightButton = 0x0002

	mbOK        = 0x00000000
	mbIconError = 0x00000010

	idiApplication = 32512

	menuIDOpenUI      = 1001
	menuIDOpenDataDir = 1002
	menuIDQuit        = 1003
)

type wndClassExW struct {
	cbSize        uint32
	style         uint32
	lpfnWndProc   uintptr
	cbClsExtra    int32
	cbWndExtra    int32
	hInstance     windows.Handle
	hIcon         windows.Handle
	hCursor       windows.Handle
	hbrBackground windows.Handle
	lpszMenuName  *uint16
	lpszClassName *uint16
	hIconSm       windows.Handle
}

type point struct {
	X int32
	Y int32
}

type winMsg struct {
	HWnd    windows.Handle
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      point
}

type notifyIconDataW struct {
	cbSize           uint32
	hWnd             windows.Handle
	uID              uint32
	uFlags           uint32
	uCallbackMessage uint32
	hIcon            windows.Handle
	szTip            [128]uint16
	dwState          uint32
	dwStateMask      uint32
	szInfo           [256]uint16
	uVersion         uint32
	szInfoTitle      [64]uint16
	dwInfoFlags      uint32
	guidItem         windows.GUID
	hBalloonIcon     windows.Handle
}

func showFatalError(mode, msg string) {
	if mode == "cli" {
		fmt.Fprintf(os.Stderr, "Cove 启动失败: %s\n", msg)
		return
	}
	titlePtr, _ := windows.UTF16PtrFromString("Cove 启动失败")
	msgPtr, _ := windows.UTF16PtrFromString(msg)
	_, _, _ = procMessageBoxW.Call(0, uintptr(unsafe.Pointer(msgPtr)), uintptr(unsafe.Pointer(titlePtr)), mbOK|mbIconError)
}

func openFolderInExplorer(dir string) {
	if dir == "" {
		return
	}
	verb, _ := windows.UTF16PtrFromString("open")
	target, _ := windows.UTF16PtrFromString(filepath.Clean(dir))
	_ = windows.ShellExecute(0, verb, target, nil, nil, windows.SW_SHOWNORMAL)
}

func openURLInDefaultBrowser(rawURL string) {
	if rawURL == "" {
		return
	}
	verb, _ := windows.UTF16PtrFromString("open")
	target, _ := windows.UTF16PtrFromString(rawURL)
	_ = windows.ShellExecute(0, verb, target, nil, nil, windows.SW_SHOWNORMAL)
}

// findDesktopBrowser locates pre-installed Microsoft Edge (or Chrome fallback) on Windows
// for zero-install portable standalone desktop app mode (`--app=...`).
func findDesktopBrowser() (string, string) {
	candidates := []struct {
		name string
		path string
	}{
		{"edge", filepath.Join(os.Getenv("ProgramFiles(x86)"), "Microsoft", "Edge", "Application", "msedge.exe")},
		{"edge", filepath.Join(os.Getenv("ProgramFiles"), "Microsoft", "Edge", "Application", "msedge.exe")},
		{"edge", filepath.Join(os.Getenv("LocalAppData"), "Microsoft", "Edge", "Application", "msedge.exe")},
		{"chrome", filepath.Join(os.Getenv("ProgramFiles"), "Google", "Chrome", "Application", "chrome.exe")},
		{"chrome", filepath.Join(os.Getenv("ProgramFiles(x86)"), "Google", "Chrome", "Application", "chrome.exe")},
		{"chrome", filepath.Join(os.Getenv("LocalAppData"), "Google", "Chrome", "Application", "chrome.exe")},
	}
	for _, c := range candidates {
		if c.path == "" {
			continue
		}
		if fi, err := os.Stat(c.path); err == nil && !fi.IsDir() {
			return c.path, c.name
		}
	}
	for _, bin := range []struct {
		exe  string
		name string
	}{
		{"msedge.exe", "edge"},
		{"chrome.exe", "chrome"},
	} {
		if p, err := exec.LookPath(bin.exe); err == nil {
			return p, bin.name
		}
	}
	return "", ""
}

// launchDesktopApp opens Cove in a dedicated frameless standalone desktop window using Edge/Chrome --app
// with a portable isolated --user-data-dir inside <dataDir>/app-profile (zero AppData/Registry pollution).
// When the standalone window closes cleanly (after running >= 2s), onClosed is invoked to shut down the local server.
func launchDesktopApp(launchURL, profileDir string, onClosed func()) {
	browserExe, kind := findDesktopBrowser()
	if browserExe == "" {
		// Graceful fallback to default browser if neither Edge nor Chrome is present.
		openBrowser(launchURL)
		return
	}

	if profileDir != "" {
		_ = os.MkdirAll(profileDir, 0o755)
	}

	args := []string{
		"--app=" + launchURL,
		"--window-size=1360,860",
		"--no-first-run",
		"--no-default-browser-check",
		"--new-window",
	}
	if profileDir != "" {
		args = append(args, "--user-data-dir="+filepath.Clean(profileDir))
	}
	if kind == "edge" {
		args = append(args, "--disable-features=msEdgeSidebarV2")
	}

	cmd := exec.Command(browserExe, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: false}
	startedAt := time.Now()
	if err := cmd.Start(); err != nil {
		openBrowser(launchURL)
		return
	}

	go func() {
		_ = cmd.Wait()
		// If the browser process stayed alive for >= 2s, this was the active Cove app window closing.
		// If it returned almost immediately (delegated to an existing profile window), stay alive in tray.
		if time.Since(startedAt) >= 2*time.Second && onClosed != nil {
			onClosed()
		}
	}()
}

// trayController manages a pure-Go Win32 notification area icon without CGO or external DLLs.
type trayController struct {
	mu      sync.Mutex
	hwnd    windows.Handle
	stopped bool
	onOpen  func()
	onDir   func()
	onQuit  func()
	tip     string
}

var (
	activeTrayMu sync.Mutex
	activeTray   *trayController
)

func startSystemTray(tip string, onOpen, onDir, onQuit func()) *trayController {
	tc := &trayController{
		tip:    tip,
		onOpen: onOpen,
		onDir:  onDir,
		onQuit: onQuit,
	}
	activeTrayMu.Lock()
	activeTray = tc
	activeTrayMu.Unlock()

	go tc.runLoop()
	return tc
}

func (t *trayController) Close() {
	t.mu.Lock()
	if t.stopped {
		t.mu.Unlock()
		return
	}
	t.stopped = true
	hwnd := t.hwnd
	t.mu.Unlock()
	if hwnd != 0 {
		_, _, _ = procPostMessageW.Call(uintptr(hwnd), wmDestroy, 0, 0)
	}
}

func (t *trayController) runLoop() {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	hInstRet, _, _ := procGetModuleHandleW.Call(0)
	hInst := windows.Handle(hInstRet)

	className, _ := windows.UTF16PtrFromString("CoveTrayHiddenWindowClass")
	wndProc := syscall.NewCallback(trayWndProc)

	wc := wndClassExW{
		cbSize:        uint32(unsafe.Sizeof(wndClassExW{})),
		lpfnWndProc:   wndProc,
		hInstance:     hInst,
		lpszClassName: className,
	}
	_, _, _ = procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))

	hwndRet, _, _ := procCreateWindowExW.Call(
		0,
		uintptr(unsafe.Pointer(className)),
		uintptr(unsafe.Pointer(className)),
		0,
		0, 0, 0, 0,
		0, 0,
		uintptr(hInst),
		0,
	)
	hwnd := windows.Handle(hwndRet)
	if hwnd == 0 {
		return
	}

	t.mu.Lock()
	if t.stopped {
		t.mu.Unlock()
		_, _, _ = procDestroyWindow.Call(uintptr(hwnd))
		return
	}
	t.hwnd = hwnd
	t.mu.Unlock()

	hIcon, customIcon := createCoveTrayIcon()
	defer func() {
		if customIcon && hIcon != 0 {
			_, _, _ = procDestroyIcon.Call(uintptr(hIcon))
		}
	}()

	nid := notifyIconDataW{
		cbSize:           uint32(unsafe.Sizeof(notifyIconDataW{})),
		hWnd:             hwnd,
		uID:              1,
		uFlags:           nifMessage | nifIcon | nifTip,
		uCallbackMessage: wmTrayEvent,
		hIcon:            hIcon,
	}
	tipUTF16, _ := windows.UTF16FromString(t.tip)
	copy(nid.szTip[:len(nid.szTip)-1], tipUTF16)

	_, _, _ = procShellNotifyIconW.Call(nimAdd, uintptr(unsafe.Pointer(&nid)))
	defer func() {
		_, _, _ = procShellNotifyIconW.Call(nimDelete, uintptr(unsafe.Pointer(&nid)))
	}()

	var m winMsg
	for {
		ret, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(ret) <= 0 {
			break
		}
		_, _, _ = procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		_, _, _ = procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}
}

func trayWndProc(hwnd windows.Handle, msg uint32, wParam, lParam uintptr) uintptr {
	activeTrayMu.Lock()
	tc := activeTray
	activeTrayMu.Unlock()

	switch msg {
	case wmTrayEvent:
		ev := uint32(lParam & 0xFFFF)
		switch ev {
		case wmLButtonUp, wmLButtonDbl:
			if tc != nil && tc.onOpen != nil {
				go tc.onOpen()
			}
			return 0
		case wmRButtonUp, wmContextMenu:
			showTrayContextMenu(hwnd)
			return 0
		}
	case wmCommand:
		cmdID := uint32(wParam & 0xFFFF)
		if tc != nil {
			switch cmdID {
			case menuIDOpenUI:
				if tc.onOpen != nil {
					go tc.onOpen()
				}
			case menuIDOpenDataDir:
				if tc.onDir != nil {
					go tc.onDir()
				}
			case menuIDQuit:
				if tc.onQuit != nil {
					go tc.onQuit()
				}
			}
		}
		return 0
	case wmDestroy:
		_, _, _ = procPostQuitMessage.Call(0)
		return 0
	}
	ret, _, _ := procDefWindowProcW.Call(uintptr(hwnd), uintptr(msg), wParam, lParam)
	return ret
}

func showTrayContextMenu(hwnd windows.Handle) {
	menuRet, _, _ := procCreatePopupMenu.Call()
	if menuRet == 0 {
		return
	}
	defer procDestroyMenu.Call(menuRet)

	openLabel, _ := windows.UTF16PtrFromString("打开 Cove 工作台")
	dirLabel, _ := windows.UTF16PtrFromString("打开数据目录")
	quitLabel, _ := windows.UTF16PtrFromString("退出 Cove")

	_, _, _ = procAppendMenuW.Call(menuRet, mfString, menuIDOpenUI, uintptr(unsafe.Pointer(openLabel)))
	_, _, _ = procAppendMenuW.Call(menuRet, mfString, menuIDOpenDataDir, uintptr(unsafe.Pointer(dirLabel)))
	_, _, _ = procAppendMenuW.Call(menuRet, mfSeparator, 0, 0)
	_, _, _ = procAppendMenuW.Call(menuRet, mfString, menuIDQuit, uintptr(unsafe.Pointer(quitLabel)))

	var pt point
	_, _, _ = procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	_, _, _ = procSetForegroundWindow.Call(uintptr(hwnd))
	_, _, _ = procTrackPopupMenu.Call(menuRet, tpmLeftAlign|tpmBottomAlign|tpmRightButton, uintptr(pt.X), uintptr(pt.Y), 0, uintptr(hwnd), 0)
}

// createCoveTrayIcon loads the embedded Proposal A Sculpted Harbor (Obsidian) PNG icon
// as a crisp HiDPI HICON via CreateIconFromResourceEx.
func createCoveTrayIcon() (windows.Handle, bool) {
	if len(coveTrayIconPNG) > 0 {
		hRet, _, _ := procCreateIconFromResourceEx.Call(
			uintptr(unsafe.Pointer(&coveTrayIconPNG[0])),
			uintptr(len(coveTrayIconPNG)),
			1,
			0x00030000,
			0,
			0,
			0,
		)
		if hRet != 0 {
			return windows.Handle(hRet), true
		}
	}

	// Fallback to standard system application icon.
	defRet, _, _ := procLoadIconW.Call(0, uintptr(idiApplication))
	return windows.Handle(defRet), false
}
