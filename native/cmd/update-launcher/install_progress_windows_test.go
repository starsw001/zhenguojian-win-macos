package main

import (
	"os"
	"os/exec"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

func TestInstallProgressVisibleFromHiddenLauncher(t *testing.T) {
	if os.Getenv("GUO_PROGRESS_CHILD") == "1" {
		edition = "hongguoshang"
		if err := withInstallProgress(func() error {
			time.Sleep(2 * time.Second)
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		return
	}
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	command := exec.Command(executable, "-test.run=^TestInstallProgressVisibleFromHiddenLauncher$")
	command.Env = append(os.Environ(), "GUO_PROGRESS_CHILD=1")
	command.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	if err = command.Start(); err != nil {
		t.Fatal(err)
	}
	defer command.Process.Kill()
	user := windows.NewLazySystemDLL("user32.dll")
	find := user.NewProc("FindWindowW")
	owner := user.NewProc("GetWindowThreadProcessId")
	visible := user.NewProc("IsWindowVisible")
	title, _ := windows.UTF16PtrFromString("红果赏正在安装更新")
	deadline := time.Now().Add(6 * time.Second)
	for time.Now().Before(deadline) {
		window, _, _ := find.Call(0, uintptr(unsafe.Pointer(title)))
		if window != 0 {
			var pid uint32
			owner.Call(window, uintptr(unsafe.Pointer(&pid)))
			shown, _, _ := visible.Call(window)
			if pid == uint32(command.Process.Pid) && shown != 0 {
				if err = command.Wait(); err != nil {
					t.Fatal(err)
				}
				return
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("install progress window stayed hidden")
}
