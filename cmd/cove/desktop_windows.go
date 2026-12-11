//go:build windows

package main

import (
	_ "embed"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

func init() {
	// Enable Per-Monitor DPI Awareness v2 so GetSystemMetrics(SM_CXSMICON/SM_CXICON) returns
	// exact physical pixels (e.g. 20px/40px at 125%, 24px/48px at 150%, 32px/64px at 200%)
	// instead of virtualized 16px bitmaps that Windows DWM blurry-upscales in the tray & taskbar.
	if procSetProcessDpiAwarenessContext.Find() == nil {
		// DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2 = (DPI_AWARENESS_CONTEXT)-4
		_, _, _ = procSetProcessDpiAwarenessContext.Call(^uintptr(3))
		return
	}
	if procSetProcessDPIAware.Find() == nil {
		_, _, _ = procSetProcessDPIAware.Call()
	}
}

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
	procLoadIconW                     = user32DLL.NewProc("LoadIconW")
	procLoadImageW                    = user32DLL.NewProc("LoadImageW")
	procGetSystemMetrics              = user32DLL.NewProc("GetSystemMetrics")
	procSetProcessDpiAwarenessContext = user32DLL.NewProc("SetProcessDpiAwarenessContext")
	procSetProcessDPIAware            = user32DLL.NewProc("SetProcessDPIAware")
	procEnumWindows                   = user32DLL.NewProc("EnumWindows")
	procIsWindowVisible               = user32DLL.NewProc("IsWindowVisible")
	procGetWindowTextW                = user32DLL.NewProc("GetWindowTextW")
	procGetClassNameW                 = user32DLL.NewProc("GetClassNameW")
	procSendMessageTimeoutW           = user32DLL.NewProc("SendMessageTimeoutW")
	procCreateIconFromResourceEx      = user32DLL.NewProc("CreateIconFromResourceEx")
	procDestroyIcon                   = user32DLL.NewProc("DestroyIcon")
	procMessageBoxW              = user32DLL.NewProc("MessageBoxW")
	procShellNotifyIconW         = shell32DLL.NewProc("Shell_NotifyIconW")
	procGetModuleHandleW         = kernel32DLL.NewProc("GetModuleHandleW")
)

const (
	wmDestroy     = 0x0002
	wmSetIcon     = 0x0080
	wmCommand     = 0x0111
	wmApp         = 0x8000
	wmTrayEvent   = wmApp + 1
	wmLButtonUp   = 0x0202
	wmLButtonDbl  = 0x0203
	wmRButtonUp   = 0x0205
	wmContextMenu = 0x007B

	iconSmall = 0
	iconBig   = 1

	imageIcon       = 1
	lrDefaultColor  = 0x00000000
	lrShared        = 0x00008000
	smCxIcon        = 11
	smCyIcon        = 12
	smCxSmIcon      = 49
	smCySmIcon      = 50
	smtoAbortIfHung = 0x0002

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

	// Reinforce crisp native HiDPI taskbar & titlebar icons on the Edge/Chrome --app window
	// from our embedded multi-resolution Win32 icon resource (16/20/24/32/40/48/64/256px).
	go applyCrispAppWindowIcon()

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

// loadCoveResourceIcon loads the exact physical-DPI icon from our embedded Win32 RT_GROUP_ICON
// resource (16/20/24/32/40/48/64/96/128/256px) so Windows never blurry-scales the tray or taskbar icon.
// Returns (handle, shouldDestroy).
func loadCoveResourceIcon(small bool, shared bool) (windows.Handle, bool) {
	cxMetric, cyMetric := uintptr(smCxIcon), uintptr(smCyIcon)
	if small {
		cxMetric, cyMetric = uintptr(smCxSmIcon), uintptr(smCySmIcon)
	}
	cx, _, _ := procGetSystemMetrics.Call(cxMetric)
	cy, _, _ := procGetSystemMetrics.Call(cyMetric)
	if cx == 0 || cy == 0 {
		if small {
			cx, cy = 24, 24
		} else {
			cx, cy = 48, 48
		}
	}

	hInst, _, _ := procGetModuleHandleW.Call(0)
	flags := uintptr(lrDefaultColor)
	if shared {
		flags |= lrShared
	}
	if hInst != 0 {
		// Resource ID 1 matches RT_GROUP_ICON ID 1 built by scripts/gen_icon.go into rsrc_windows_amd64.syso.
		hRet, _, _ := procLoadImageW.Call(hInst, 1, imageIcon, cx, cy, flags)
		if hRet != 0 {
			return windows.Handle(hRet), !shared
		}
	}

	// Fallback (e.g. `go run` without .syso): decode the embedded 256x256 PNG directly at exact cx x cy.
	if len(coveTrayIconPNG) > 0 {
		hRet, _, _ := procCreateIconFromResourceEx.Call(
			uintptr(unsafe.Pointer(&coveTrayIconPNG[0])),
			uintptr(len(coveTrayIconPNG)),
			1,
			0x00030000,
			cx,
			cy,
			lrDefaultColor,
		)
		if hRet != 0 {
			return windows.Handle(hRet), true
		}
	}

	defRet, _, _ := procLoadIconW.Call(0, uintptr(idiApplication))
	return windows.Handle(defRet), false
}

// createCoveTrayIcon loads a crisp exact-DPI HICON for the Windows 11 notification area.
func createCoveTrayIcon() (windows.Handle, bool) {
	return loadCoveResourceIcon(true, false)
}

// applyCrispAppWindowIcon finds the newly opened Cove Edge/Chrome --app top-level window
// and assigns our native multi-resolution Win32 HICONs (ICON_BIG & ICON_SMALL) so the
// Windows 11 taskbar and titlebar stay razor sharp regardless of browser favicon caching.
func applyCrispAppWindowIcon() {
	bigIcon, _ := loadCoveResourceIcon(false, true)
	smallIcon, _ := loadCoveResourceIcon(true, true)
	if bigIcon == 0 && smallIcon == 0 {
		return
	}

	applyOnce := func() bool {
		found := false
		cb := syscall.NewCallback(func(hwnd windows.Handle, _ uintptr) uintptr {
			vis, _, _ := procIsWindowVisible.Call(uintptr(hwnd))
			if vis == 0 {
				return 1
			}
			var clsBuf [64]uint16
			cLen, _, _ := procGetClassNameW.Call(uintptr(hwnd), uintptr(unsafe.Pointer(&clsBuf[0])), uintptr(len(clsBuf)))
			if cLen == 0 {
				return 1
			}
			cls := windows.UTF16ToString(clsBuf[:cLen])
			if !strings.HasPrefix(cls, "Chrome_WidgetWin_") {
				return 1
			}
			var titleBuf [256]uint16
			tLen, _, _ := procGetWindowTextW.Call(uintptr(hwnd), uintptr(unsafe.Pointer(&titleBuf[0])), uintptr(len(titleBuf)))
			if tLen == 0 {
				return 1
			}
			title := strings.TrimSpace(windows.UTF16ToString(titleBuf[:tLen]))
			if title == "Cove" || strings.HasPrefix(title, "Cove ") || strings.HasPrefix(title, "● (") && strings.HasSuffix(title, ") Cove") {
				var res uintptr
				if bigIcon != 0 {
					_, _, _ = procSendMessageTimeoutW.Call(uintptr(hwnd), wmSetIcon, iconBig, uintptr(bigIcon), smtoAbortIfHung, 400, uintptr(unsafe.Pointer(&res)))
				}
				if smallIcon != 0 {
					_, _, _ = procSendMessageTimeoutW.Call(uintptr(hwnd), wmSetIcon, iconSmall, uintptr(smallIcon), smtoAbortIfHung, 400, uintptr(unsafe.Pointer(&res)))
				}
				found = true
			}
			return 1
		})
		_, _, _ = procEnumWindows.Call(cb, 0)
		return found
	}

	// Poll briefly as Edge spawns and again right after initial page load finishes.
	for i := 0; i < 12; i++ {
		time.Sleep(350 * time.Millisecond)
		if applyOnce() {
			// Re-apply once more after favicon settling in case Edge swaps it during initial navigation.
			time.Sleep(1200 * time.Millisecond)
			_ = applyOnce()
			return
		}
	}
}
