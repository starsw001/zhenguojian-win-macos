package secureupdate

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func TestReplaceFileWaitsForTemporaryWindowsLock(t *testing.T) {
	dir := t.TempDir()
	source := filepath.Join(dir, "source.exe")
	target := filepath.Join(dir, "target.exe")
	if err := os.WriteFile(source, []byte("new-version"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte("old-version"), 0600); err != nil {
		t.Fatal(err)
	}
	name, err := windows.UTF16PtrFromString(target)
	if err != nil {
		t.Fatal(err)
	}
	handle, err := windows.CreateFile(name, windows.GENERIC_READ, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatal(err)
	}
	released := make(chan struct{})
	go func() {
		time.Sleep(400 * time.Millisecond)
		windows.CloseHandle(handle)
		close(released)
	}()
	started := time.Now()
	err = replaceFile(source, target)
	<-released
	if err != nil {
		t.Fatalf("temporary file lock prevented version replacement: %v", err)
	}
	if time.Since(started) < 350*time.Millisecond {
		t.Fatal("replacement did not wait for the old file handle to close")
	}
	content, err := os.ReadFile(target)
	if err != nil || string(content) != "new-version" {
		t.Fatalf("target version = %q: %v", content, err)
	}
}
