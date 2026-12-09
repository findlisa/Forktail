//go:build windows

package pty

import (
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	modKernel32                   = windows.NewLazySystemDLL("kernel32.dll")
	procCreatePseudoConsole       = modKernel32.NewProc("CreatePseudoConsole")
	procResizePseudoConsole       = modKernel32.NewProc("ResizePseudoConsole")
	procClosePseudoConsole        = modKernel32.NewProc("ClosePseudoConsole")
	procUpdateProcThreadAttribute = modKernel32.NewProc("UpdateProcThreadAttribute")
)

// ConPTY represents a running Windows Pseudo Console process bound to a Job Object.
type ConPTY struct {
	mu      sync.Mutex
	hpc     windows.Handle
	inPipe  *os.File
	outPipe *os.File
	proc    windows.Handle
	pid     int
	job     *JobObject
	closed  bool
}

func packCoord(cols, rows int) uintptr {
	if cols <= 0 {
		cols = 120
	}
	if rows <= 0 {
		rows = 32
	}
	if cols > 32767 {
		cols = 32767
	}
	if rows > 32767 {
		rows = 32767
	}
	return uintptr(uint32(uint16(cols)) | (uint32(uint16(rows)) << 16))
}

// StartConPTY spawns an executable attached to a Windows ConPTY and a Job Object.
func StartConPTY(exe string, args []string, cwd string, env []string, cols, rows int) (*ConPTY, error) {
	if err := procCreatePseudoConsole.Find(); err != nil {
		return nil, fmt.Errorf("Windows ConPTY API is unavailable (requires Windows 10 1809+): %w", err)
	}

	var inRead, inWrite windows.Handle
	var outRead, outWrite windows.Handle
	if err := windows.CreatePipe(&inRead, &inWrite, nil, 0); err != nil {
		return nil, fmt.Errorf("CreatePipe(in): %w", err)
	}
	if err := windows.CreatePipe(&outRead, &outWrite, nil, 0); err != nil {
		_ = windows.CloseHandle(inRead)
		_ = windows.CloseHandle(inWrite)
		return nil, fmt.Errorf("CreatePipe(out): %w", err)
	}

	var hpc windows.Handle
	hr, _, _ := procCreatePseudoConsole.Call(
		packCoord(cols, rows),
		uintptr(inRead),
		uintptr(outWrite),
		0,
		uintptr(unsafe.Pointer(&hpc)),
	)
	// ConPTY duplicates the pipe ends it owns; close our copies immediately so EOF propagates cleanly.
	_ = windows.CloseHandle(inRead)
	_ = windows.CloseHandle(outWrite)

	if hr != 0 {
		_ = windows.CloseHandle(inWrite)
		_ = windows.CloseHandle(outRead)
		return nil, fmt.Errorf("CreatePseudoConsole failed: HRESULT 0x%x", uint32(hr))
	}

	attrList, err := windows.NewProcThreadAttributeList(1)
	if err != nil {
		procClosePseudoConsole.Call(uintptr(hpc))
		_ = windows.CloseHandle(inWrite)
		_ = windows.CloseHandle(outRead)
		return nil, fmt.Errorf("NewProcThreadAttributeList: %w", err)
	}
	defer attrList.Delete()

	// Note: for PROC_THREAD_ATTRIBUTE_PSEUDOCONSOLE, lpValue is the HPCON handle value itself.
	ok, _, lastErr := procUpdateProcThreadAttribute.Call(
		uintptr(unsafe.Pointer(attrList.List())),
		0,
		windows.PROC_THREAD_ATTRIBUTE_PSEUDOCONSOLE,
		uintptr(hpc),
		unsafe.Sizeof(hpc),
		0,
		0,
	)
	if ok == 0 {
		procClosePseudoConsole.Call(uintptr(hpc))
		_ = windows.CloseHandle(inWrite)
		_ = windows.CloseHandle(outRead)
		return nil, fmt.Errorf("UpdateProcThreadAttribute: %w", lastErr)
	}

	job, err := NewJobObject()
	if err != nil {
		procClosePseudoConsole.Call(uintptr(hpc))
		_ = windows.CloseHandle(inWrite)
		_ = windows.CloseHandle(outRead)
		return nil, err
	}

	cmdArgs := make([]string, 0, len(args)+1)
	cmdArgs = append(cmdArgs, exe)
	cmdArgs = append(cmdArgs, args...)
	cmdLineStr := windows.ComposeCommandLine(cmdArgs)
	cmdLinePtr, err := windows.UTF16PtrFromString(cmdLineStr)
	if err != nil {
		_ = job.Close()
		procClosePseudoConsole.Call(uintptr(hpc))
		_ = windows.CloseHandle(inWrite)
		_ = windows.CloseHandle(outRead)
		return nil, fmt.Errorf("encode command line: %w", err)
	}

	var cwdPtr *uint16
	if strings.TrimSpace(cwd) != "" {
		cwdPtr, err = windows.UTF16PtrFromString(cwd)
		if err != nil {
			_ = job.Close()
			procClosePseudoConsole.Call(uintptr(hpc))
			_ = windows.CloseHandle(inWrite)
			_ = windows.CloseHandle(outRead)
			return nil, fmt.Errorf("encode cwd: %w", err)
		}
	}

	var envBlock *uint16
	var envUTF16 []uint16
	if len(env) > 0 {
		envUTF16 = encodeEnvBlock(env)
		envBlock = &envUTF16[0]
	}

	var siEx windows.StartupInfoEx
	siEx.StartupInfo.Cb = uint32(unsafe.Sizeof(siEx))
	// Explicitly set STARTF_USESTDHANDLES with zero handles so Windows attaches the child
	// to the PseudoConsole instead of inheriting the parent's redirected stdout/stderr pipes.
	siEx.StartupInfo.Flags = windows.STARTF_USESTDHANDLES
	siEx.ProcThreadAttributeList = attrList.List()

	var pi windows.ProcessInformation
	flags := uint32(windows.EXTENDED_STARTUPINFO_PRESENT | windows.CREATE_UNICODE_ENVIRONMENT | windows.CREATE_SUSPENDED)

	err = windows.CreateProcess(
		nil,
		cmdLinePtr,
		nil,
		nil,
		false,
		flags,
		envBlock,
		cwdPtr,
		&siEx.StartupInfo,
		&pi,
	)
	if err != nil {
		_ = job.Close()
		procClosePseudoConsole.Call(uintptr(hpc))
		_ = windows.CloseHandle(inWrite)
		_ = windows.CloseHandle(outRead)
		return nil, fmt.Errorf("CreateProcess(%s): %w", exe, err)
	}

	if err := job.AssignProcess(pi.Process); err != nil {
		_ = windows.TerminateProcess(pi.Process, 1)
		_ = windows.CloseHandle(pi.Thread)
		_ = windows.CloseHandle(pi.Process)
		_ = job.Close()
		procClosePseudoConsole.Call(uintptr(hpc))
		_ = windows.CloseHandle(inWrite)
		_ = windows.CloseHandle(outRead)
		return nil, err
	}

	if _, err := windows.ResumeThread(pi.Thread); err != nil {
		_ = windows.TerminateProcess(pi.Process, 1)
		_ = windows.CloseHandle(pi.Thread)
		_ = windows.CloseHandle(pi.Process)
		_ = job.Close()
		procClosePseudoConsole.Call(uintptr(hpc))
		_ = windows.CloseHandle(inWrite)
		_ = windows.CloseHandle(outRead)
		return nil, fmt.Errorf("ResumeThread: %w", err)
	}
	_ = windows.CloseHandle(pi.Thread)

	return &ConPTY{
		hpc:     hpc,
		inPipe:  os.NewFile(uintptr(inWrite), "conpty-in"),
		outPipe: os.NewFile(uintptr(outRead), "conpty-out"),
		proc:    pi.Process,
		pid:     int(pi.ProcessId),
		job:     job,
	}, nil
}

func encodeEnvBlock(env []string) []uint16 {
	var block []uint16
	for _, kv := range env {
		if kv == "" {
			continue
		}
		block = append(block, utf16.Encode([]rune(kv))...)
		block = append(block, 0)
	}
	if len(block) == 0 {
		block = append(block, 0)
	}
	block = append(block, 0)
	return block
}

// PID returns the root child process ID.
func (c *ConPTY) PID() int {
	return c.pid
}

// Read reads terminal output bytes from the ConPTY output pipe.
func (c *ConPTY) Read(p []byte) (int, error) {
	if c.outPipe == nil {
		return 0, io.EOF
	}
	return c.outPipe.Read(p)
}

// Write writes user input bytes into the ConPTY input pipe.
func (c *ConPTY) Write(p []byte) (int, error) {
	c.mu.Lock()
	in := c.inPipe
	closed := c.closed
	c.mu.Unlock()
	if closed || in == nil {
		return 0, io.ErrClosedPipe
	}
	return in.Write(p)
}

// Resize updates the ConPTY terminal dimensions.
func (c *ConPTY) Resize(cols, rows int) error {
	c.mu.Lock()
	hpc := c.hpc
	closed := c.closed
	c.mu.Unlock()
	if closed || hpc == 0 {
		return nil
	}
	hr, _, _ := procResizePseudoConsole.Call(uintptr(hpc), packCoord(cols, rows))
	if hr != 0 {
		return fmt.Errorf("ResizePseudoConsole: HRESULT 0x%x", uint32(hr))
	}
	return nil
}

// Wait blocks until the child process exits and returns its exit code.
func (c *ConPTY) Wait() (int, error) {
	_, err := windows.WaitForSingleObject(c.proc, windows.INFINITE)
	if err != nil {
		return -1, err
	}
	var code uint32
	if err := windows.GetExitCodeProcess(c.proc, &code); err != nil {
		return -1, err
	}
	return int(code), nil
}

// Close kills the process tree via the Job Object and closes the ConPTY and pipes.
func (c *ConPTY) Close() error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil
	}
	c.closed = true
	hpc := c.hpc
	c.hpc = 0
	inPipe := c.inPipe
	outPipe := c.outPipe
	job := c.job
	proc := c.proc
	c.proc = 0
	c.mu.Unlock()

	if job != nil {
		_ = job.Close()
	}
	if inPipe != nil {
		_ = inPipe.Close()
	}
	if hpc != 0 {
		procClosePseudoConsole.Call(uintptr(hpc))
	}
	if outPipe != nil {
		_ = outPipe.Close()
	}
	if proc != 0 {
		_ = windows.CloseHandle(proc)
	}
	return nil
}
