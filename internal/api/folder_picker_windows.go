//go:build windows

package api

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	ole32DLL                        = windows.NewLazySystemDLL("ole32.dll")
	shell32DLL                      = windows.NewLazySystemDLL("shell32.dll")
	user32DLL                       = windows.NewLazySystemDLL("user32.dll")
	procCoInitializeEx              = ole32DLL.NewProc("CoInitializeEx")
	procCoUninitialize              = ole32DLL.NewProc("CoUninitialize")
	procCoCreateInstance            = ole32DLL.NewProc("CoCreateInstance")
	procCoTaskMemFree               = ole32DLL.NewProc("CoTaskMemFree")
	procSHCreateItemFromParsingName = shell32DLL.NewProc("SHCreateItemFromParsingName")
	procGetForegroundWindow         = user32DLL.NewProc("GetForegroundWindow")
)

const (
	coinitApartmentThreaded = 0x2
	coinitDisableOLE1DDE    = 0x4
	clsctxInprocServer      = 0x1

	fosNoChangeDir     = 0x00000008
	fosPickFolders     = 0x00000020
	fosForceFileSystem = 0x00000040
	fosPathMustExist   = 0x00000800

	sigdnFileSysPath = 0x80058000

	hrErrorCancelled = 0x800704C7
	hrRPCChangedMode = 0x80010106
)

var (
	clsidFileOpenDialog = windows.GUID{
		Data1: 0xDC1C5A9C,
		Data2: 0xE88A,
		Data3: 0x4DDE,
		Data4: [8]byte{0xA5, 0xA1, 0x60, 0xF8, 0x2A, 0x20, 0xAE, 0xF7},
	}
	iidIFileDialog = windows.GUID{
		Data1: 0x42F85136,
		Data2: 0xDB7E,
		Data3: 0x439C,
		Data4: [8]byte{0x85, 0xF1, 0xE4, 0x07, 0x5D, 0x13, 0x5F, 0xC8},
	}
	iidIShellItem = windows.GUID{
		Data1: 0x43826D1E,
		Data2: 0xE718,
		Data3: 0x42EE,
		Data4: [8]byte{0xBC, 0x55, 0xA1, 0xE2, 0x61, 0xC3, 0x7B, 0xFE},
	}
)

type iFileDialogVtbl struct {
	QueryInterface      uintptr // 0
	AddRef              uintptr // 1
	Release             uintptr // 2
	Show                uintptr // 3
	SetFileTypes        uintptr // 4
	SetFileTypeIndex    uintptr // 5
	GetFileTypeIndex    uintptr // 6
	Advise              uintptr // 7
	Unadvise            uintptr // 8
	SetOptions          uintptr // 9
	GetOptions          uintptr // 10
	SetDefaultFolder    uintptr // 11
	SetFolder           uintptr // 12
	GetFolder           uintptr // 13
	GetCurrentSelection uintptr // 14
	SetFileName         uintptr // 15
	GetFileName         uintptr // 16
	SetTitle            uintptr // 17
	SetOkButtonLabel    uintptr // 18
	SetFileNameLabel    uintptr // 19
	GetResult           uintptr // 20
}

type iFileDialog struct {
	vtbl *iFileDialogVtbl
}

type iShellItemVtbl struct {
	QueryInterface uintptr // 0
	AddRef         uintptr // 1
	Release        uintptr // 2
	BindToHandler  uintptr // 3
	GetParent      uintptr // 4
	GetDisplayName uintptr // 5
	GetAttributes  uintptr // 6
	Compare        uintptr // 7
}

type iShellItem struct {
	vtbl *iShellItemVtbl
}

func (d *iFileDialog) release() {
	if d != nil && d.vtbl != nil {
		_, _, _ = syscall.SyscallN(d.vtbl.Release, uintptr(unsafe.Pointer(d)))
	}
}

func (s *iShellItem) release() {
	if s != nil && s.vtbl != nil {
		_, _, _ = syscall.SyscallN(s.vtbl.Release, uintptr(unsafe.Pointer(s)))
	}
}

// pickFolderNative opens the modern Windows Vista+/10/11 Explorer folder picker
// directly via COM IFileOpenDialog (FOS_PICKFOLDERS), returning in milliseconds
// without spawning PowerShell or legacy WinForms dialogs.
func pickFolderNative(ctx context.Context, title, initialPath string) (string, bool, error) {
	type result struct {
		path      string
		cancelled bool
		err       error
	}
	ch := make(chan result, 1)

	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()

		hr, _, _ := procCoInitializeEx.Call(0, coinitApartmentThreaded|coinitDisableOLE1DDE)
		if uint32(hr) == 0 || uint32(hr) == 1 {
			defer procCoUninitialize.Call()
		} else if uint32(hr) != hrRPCChangedMode {
			ch <- result{err: fmt.Errorf("CoInitializeEx failed: 0x%08x", uint32(hr))}
			return
		}

		var dlg *iFileDialog
		hr, _, _ = procCoCreateInstance.Call(
			uintptr(unsafe.Pointer(&clsidFileOpenDialog)),
			0,
			clsctxInprocServer,
			uintptr(unsafe.Pointer(&iidIFileDialog)),
			uintptr(unsafe.Pointer(&dlg)),
		)
		if int32(hr) < 0 || dlg == nil {
			ch <- result{err: fmt.Errorf("CoCreateInstance(FileOpenDialog) failed: 0x%08x", uint32(hr))}
			return
		}
		defer dlg.release()

		var opts uint32
		hr, _, _ = syscall.SyscallN(dlg.vtbl.GetOptions, uintptr(unsafe.Pointer(dlg)), uintptr(unsafe.Pointer(&opts)))
		if int32(hr) >= 0 {
			opts |= fosPickFolders | fosForceFileSystem | fosPathMustExist | fosNoChangeDir
			_, _, _ = syscall.SyscallN(dlg.vtbl.SetOptions, uintptr(unsafe.Pointer(dlg)), uintptr(opts))
		}

		if strings.TrimSpace(title) != "" {
			if titleUTF16, err := windows.UTF16PtrFromString(title); err == nil {
				_, _, _ = syscall.SyscallN(dlg.vtbl.SetTitle, uintptr(unsafe.Pointer(dlg)), uintptr(unsafe.Pointer(titleUTF16)))
			}
		}

		if initDir := strings.TrimSpace(initialPath); initDir != "" {
			cleanInit := filepath.Clean(initDir)
			if st, statErr := os.Stat(cleanInit); statErr == nil && st.IsDir() {
				if initUTF16, err := windows.UTF16PtrFromString(cleanInit); err == nil {
					var psiInit *iShellItem
					hrInit, _, _ := procSHCreateItemFromParsingName.Call(
						uintptr(unsafe.Pointer(initUTF16)),
						0,
						uintptr(unsafe.Pointer(&iidIShellItem)),
						uintptr(unsafe.Pointer(&psiInit)),
					)
					if int32(hrInit) >= 0 && psiInit != nil {
						_, _, _ = syscall.SyscallN(dlg.vtbl.SetFolder, uintptr(unsafe.Pointer(dlg)), uintptr(unsafe.Pointer(psiInit)))
						psiInit.release()
					}
				}
			}
		}

		hwndOwner, _, _ := procGetForegroundWindow.Call()
		hr, _, _ = syscall.SyscallN(dlg.vtbl.Show, uintptr(unsafe.Pointer(dlg)), hwndOwner)
		if uint32(hr) == hrErrorCancelled {
			ch <- result{cancelled: true}
			return
		}
		if int32(hr) < 0 {
			ch <- result{err: fmt.Errorf("IFileDialog.Show failed: 0x%08x", uint32(hr))}
			return
		}

		var psiRes *iShellItem
		hr, _, _ = syscall.SyscallN(dlg.vtbl.GetResult, uintptr(unsafe.Pointer(dlg)), uintptr(unsafe.Pointer(&psiRes)))
		if int32(hr) < 0 || psiRes == nil {
			ch <- result{cancelled: true}
			return
		}
		defer psiRes.release()

		var pszPath *uint16
		hr, _, _ = syscall.SyscallN(
			psiRes.vtbl.GetDisplayName,
			uintptr(unsafe.Pointer(psiRes)),
			uintptr(sigdnFileSysPath),
			uintptr(unsafe.Pointer(&pszPath)),
		)
		if int32(hr) < 0 || pszPath == nil {
			ch <- result{err: fmt.Errorf("IShellItem.GetDisplayName failed: 0x%08x", uint32(hr))}
			return
		}
		defer procCoTaskMemFree.Call(uintptr(unsafe.Pointer(pszPath)))

		picked := strings.TrimSpace(windows.UTF16PtrToString(pszPath))
		if picked == "" {
			ch <- result{cancelled: true}
			return
		}
		ch <- result{path: filepath.Clean(picked)}
	}()

	select {
	case <-ctx.Done():
		return "", true, nil
	case res := <-ch:
		return res.path, res.cancelled, res.err
	}
}
