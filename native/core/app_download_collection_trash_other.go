//go:build !windows

package core

import (
	"errors"
	"os"
)

func nativeTrashCollectionFoldersPlatform(folders []string) error {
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
		if err := os.RemoveAll(folder); err != nil {
			return err
		}
	}
	return nil
}
