package main

import (
	"fmt"
	"os"
	"path/filepath"
	"time"

	"duanjuapp/native/secureupdate"
)

func appendUpdateLog(root, event, build, detail string) {
	directory := filepath.Join(root, "logs")
	if os.MkdirAll(directory, 0700) != nil || secureupdate.NoLinks(directory) != nil {
		return
	}
	path := filepath.Join(directory, "update.log")
	if info, err := os.Lstat(path); err == nil {
		if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
			return
		}
		if info.Size() > 1<<20 {
			_ = os.Rename(path, path+".1")
		}
	} else if !os.IsNotExist(err) {
		return
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return
	}
	if len(detail) > 2048 {
		detail = detail[:2048]
	}
	_, _ = fmt.Fprintf(file, "%s event=%s edition=%s version=%s detail=%q\n", time.Now().Format(time.RFC3339), event, edition, build, detail)
	_ = file.Sync()
	_ = file.Close()
}
