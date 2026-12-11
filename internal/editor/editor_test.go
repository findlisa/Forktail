package editor

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestDetectIncludesSupportedEditors(t *testing.T) {
	editors := Detect()
	if len(editors) != 3 {
		t.Fatalf("expected 3 editor entries, got %d", len(editors))
	}
	want := map[string]bool{IDEA: false, VSCode: false, Explorer: false}
	for _, ed := range editors {
		if _, ok := want[ed.ID]; !ok {
			t.Fatalf("unexpected editor id %q", ed.ID)
		}
		want[ed.ID] = true
		if ed.ID != Explorer && ed.Available {
			if ed.Path == "" {
				t.Errorf("%s is available but path is empty", ed.ID)
			} else if _, err := os.Stat(ed.Path); err != nil {
				t.Errorf("%s path does not exist: %s", ed.ID, ed.Path)
			}
		}
	}
	for id, found := range want {
		if !found {
			t.Errorf("missing editor %q", id)
		}
	}
}

func TestOpenRejectsMissingDirectory(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "does-not-exist")
	for _, id := range []string{IDEA, VSCode, Explorer} {
		if err := Open(id, missing); !errors.Is(err, ErrInvalidDir) {
			t.Errorf("Open(%q, missing) = %v, want ErrInvalidDir", id, err)
		}
	}
}

func TestOpenRejectsEmptyDirectory(t *testing.T) {
	for _, id := range []string{IDEA, VSCode, Explorer} {
		if err := Open(id, "   "); !errors.Is(err, ErrInvalidDir) {
			t.Errorf("Open(%q, empty) = %v, want ErrInvalidDir", id, err)
		}
	}
}

func TestPreferExecutableUpgradesCodeCmd(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	cmdPath := filepath.Join(bin, "code.cmd")
	exePath := filepath.Join(dir, "Code.exe")
	for _, p := range []string{cmdPath, exePath} {
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if got := preferExecutable(cmdPath); got != exePath {
		t.Fatalf("preferExecutable(%q) = %q, want %q", cmdPath, got, exePath)
	}
}

func TestVSCodeScorePrefersMicrosoftBuild(t *testing.T) {
	microsoft := vsCodeLauncherScore(`D:\dev\Microsoft VS Code\bin\code.cmd`)
	qoder := vsCodeLauncherScore(`D:\dev\Qoder IDE\bin\code.cmd`)
	cursor := vsCodeLauncherScore(`D:\dev\cursor\resources\app\codeBin\code.cmd`)
	if microsoft <= qoder || microsoft <= cursor {
		t.Fatalf("Microsoft VS Code score %d should beat Qoder %d and Cursor %d", microsoft, qoder, cursor)
	}
}
