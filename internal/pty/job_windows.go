//go:build windows

package pty

import (
	"fmt"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

// JobObject wraps a Windows Job Object configured with JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
// so closing the handle or exiting Forktail.exe terminates the entire child process tree.
type JobObject struct {
	mu     sync.Mutex
	handle windows.Handle
	closed bool
}

// NewJobObject creates a Windows Job Object with KILL_ON_JOB_CLOSE enabled.
func NewJobObject() (*JobObject, error) {
	h, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return nil, fmt.Errorf("CreateJobObject: %w", err)
	}

	var info windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	_, err = windows.SetInformationJobObject(
		h,
		windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)),
		uint32(unsafe.Sizeof(info)),
	)
	if err != nil {
		_ = windows.CloseHandle(h)
		return nil, fmt.Errorf("SetInformationJobObject: %w", err)
	}

	return &JobObject{handle: h}, nil
}

// AssignProcess binds an existing process handle to the Job Object.
func (j *JobObject) AssignProcess(proc windows.Handle) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.closed || j.handle == 0 {
		return fmt.Errorf("job object already closed")
	}
	if err := windows.AssignProcessToJobObject(j.handle, proc); err != nil {
		return fmt.Errorf("AssignProcessToJobObject: %w", err)
	}
	return nil
}

// AssignPID opens the process by PID and assigns it to the Job Object.
func (j *JobObject) AssignPID(pid int) error {
	h, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(pid))
	if err != nil {
		return fmt.Errorf("OpenProcess(%d): %w", pid, err)
	}
	defer windows.CloseHandle(h)
	return j.AssignProcess(h)
}

// Close terminates all processes in the Job Object and closes its handle.
func (j *JobObject) Close() error {
	j.mu.Lock()
	if j.closed || j.handle == 0 {
		j.mu.Unlock()
		return nil
	}
	j.closed = true
	h := j.handle
	j.handle = 0
	j.mu.Unlock()

	_ = windows.TerminateJobObject(h, 1)
	return windows.CloseHandle(h)
}
