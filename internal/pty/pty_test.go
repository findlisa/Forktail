package pty

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func TestRingBuffer(t *testing.T) {
	rb := NewRingBuffer(10)
	_, _ = rb.Write([]byte("123456"))
	if got := string(rb.Bytes()); got != "123456" {
		t.Fatalf("expected 123456, got %q", got)
	}
	_, _ = rb.Write([]byte("7890ABCD"))
	if got := string(rb.Bytes()); got != "567890ABCD" {
		t.Fatalf("expected 567890ABCD, got %q", got)
	}
	if got := string(rb.Tail(4)); got != "ABCD" {
		t.Fatalf("expected ABCD, got %q", got)
	}
}

func TestInferQuietStatus(t *testing.T) {
	if got := InferQuietStatus([]byte("\x1b[32mProceed with edits? [Y/n]\x1b[0m")); got != "waiting" {
		t.Fatalf("expected waiting, got %q", got)
	}
	if got := InferQuietStatus([]byte("PS C:\\Users\\dev> ")); got != "idle" {
		t.Fatalf("expected idle, got %q", got)
	}
}

func TestConPTYAndJobObjectProcessTreeCleanup(t *testing.T) {
	psExe, err := exec.LookPath("powershell.exe")
	if err != nil {
		t.Skip("powershell.exe not available")
	}

	tmpDir := t.TempDir()
	logPath := filepath.Join(tmpDir, "sess_test.log")
	childPidFile := filepath.Join(tmpDir, "child.pid")

	mgr := NewManager(nil)
	defer mgr.CloseAll()

	// Spawn a PowerShell session that launches a child sleep process, writes child PID to disk,
	// prints a ready marker, and sleeps until killed by Job Object.
	script := `$p = Start-Process -FilePath powershell.exe -ArgumentList '-NoLogo','-NoProfile','-Command','Start-Sleep -Seconds 60' -PassThru -WindowStyle Hidden; ` +
		`Set-Content -Path '` + childPidFile + `' -Value $p.Id; ` +
		`Write-Output 'COVE_CONPTY_READY'; ` +
		`Start-Sleep -Seconds 60`

	sess, err := mgr.Start(StartOptions{
		SessionID:  "sess_job_test",
		Executable: psExe,
		Args:       []string{"-NoLogo", "-NoProfile", "-Command", script},
		Cwd:        tmpDir,
		Env:        os.Environ(),
		LogPath:    logPath,
		Cols:       120,
		Rows:       30,
	})
	if err != nil {
		t.Fatalf("Start ConPTY failed: %v", err)
	}

	replay, ch, cancel, ok := mgr.Subscribe(sess.ID)
	if !ok {
		t.Fatalf("Subscribe returned ok=false")
	}
	defer cancel()

	var collected strings.Builder
	collected.Write(replay)
	deadline := time.After(12 * time.Second)
	ready := strings.Contains(collected.String(), "COVE_CONPTY_READY")

	for !ready {
		select {
		case ev, open := <-ch:
			if !open {
				t.Fatalf("stream closed before ready; output=%q", collected.String())
			}
			if ev.Type == "output" {
				collected.Write(ev.Data)
				if strings.Contains(collected.String(), "COVE_CONPTY_READY") {
					ready = true
				}
			}
		case <-deadline:
			t.Fatalf("timed out waiting for ConPTY output; got=%q", collected.String())
		}
	}

	// Read grandchild PID created by PowerShell
	rawPID, err := os.ReadFile(childPidFile)
	if err != nil {
		t.Fatalf("failed reading child pid file: %v", err)
	}
	childPID, err := strconv.Atoi(strings.TrimSpace(string(rawPID)))
	if err != nil || childPID <= 0 {
		t.Fatalf("invalid child PID %q: %v", string(rawPID), err)
	}

	// Stop the session -> Job Object KILL_ON_JOB_CLOSE must kill both parent and child process!
	if err := mgr.Stop(sess.ID); err != nil {
		t.Fatalf("Stop failed: %v", err)
	}

	// Verify grandchild process is terminated promptly.
	waitDead := time.Now().Add(4 * time.Second)
	for isProcessAlive(childPID) && time.Now().Before(waitDead) {
		time.Sleep(100 * time.Millisecond)
	}
	if isProcessAlive(childPID) {
		t.Fatalf("grandchild PID %d is still alive after JobObject Close!", childPID)
	}

	// Verify session log file contains output.
	logData, err := ReadLogFallback(logPath)
	if err != nil || !strings.Contains(string(logData), "COVE_CONPTY_READY") {
		t.Fatalf("expected COVE_CONPTY_READY in log file, got err=%v data=%q", err, string(logData))
	}
}

func isProcessAlive(pid int) bool {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return false
	}
	defer windows.CloseHandle(h)
	var code uint32
	if err := windows.GetExitCodeProcess(h, &code); err != nil {
		return false
	}
	return code == 259 // STILL_ACTIVE
}
