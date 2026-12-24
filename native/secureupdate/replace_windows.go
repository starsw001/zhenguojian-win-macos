package secureupdate

import (
	"errors"
	"time"

	"golang.org/x/sys/windows"
)

// replaceFile 替换文件。
func replaceFile(a, b string) error {
	x, e := windows.UTF16PtrFromString(a)
	if e != nil {
		return e
	}
	y, e := windows.UTF16PtrFromString(b)
	if e != nil {
		return e
	}
	deadline := time.Now().Add(15 * time.Second)
	for {
		e = windows.MoveFileEx(x, y, windows.MOVEFILE_REPLACE_EXISTING|windows.MOVEFILE_WRITE_THROUGH)
		if e == nil || time.Now().After(deadline) || !errors.Is(e, windows.ERROR_ACCESS_DENIED) && !errors.Is(e, windows.ERROR_SHARING_VIOLATION) && !errors.Is(e, windows.ERROR_LOCK_VIOLATION) {
			return e
		}
		time.Sleep(150 * time.Millisecond)
	}
}
