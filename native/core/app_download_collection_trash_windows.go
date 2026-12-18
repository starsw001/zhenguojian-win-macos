package core

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

type nativeShellFileOperation struct {
	window       windows.Handle
	operation    uint32
	from         *uint16
	to           *uint16
	flags        uint16
	aborted      int32
	nameMappings uintptr
	progress     *uint16
}

var nativeShellFileOperationW = windows.NewLazySystemDLL("shell32.dll").NewProc("SHFileOperationW")

func nativeTrashCollectionFoldersPlatform(folders []string) error {
	existing := make([]string, 0, len(folders))
	for _, folder := range folders {
		info, err := os.Lstat(folder)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return err
		}
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return errors.New("合集路径不是普通目录，已保留文件和任务")
		}
		existing = append(existing, folder)
	}
	if len(existing) == 0 {
		return nil
	}
	if err := nativeShellFileOperationW.Find(); err != nil {
		return fmt.Errorf("系统回收站不可用，已保留文件和任务：%w", err)
	}
	from := utf16.Encode([]rune(strings.Join(existing, "\x00") + "\x00\x00"))
	operation := nativeShellFileOperation{
		operation: 3,
		from:      &from[0],
		flags:     0x0004 | 0x0010 | 0x0040 | 0x0400 | 0x4000,
	}
	code, _, _ := nativeShellFileOperationW.Call(uintptr(unsafe.Pointer(&operation)))
	runtime.KeepAlive(from)
	if code != 0 {
		return fmt.Errorf("合集文件夹未能移入系统回收站，已保留任务：错误 0x%x", code)
	}
	if operation.aborted != 0 {
		return errors.New("系统回收站操作已取消，任务记录已保留")
	}
	for _, folder := range existing {
		if _, err := os.Lstat(folder); !os.IsNotExist(err) {
			if err != nil {
				return err
			}
			return errors.New("合集文件夹仍在原位置，任务记录已保留")
		}
	}
	return nil
}
