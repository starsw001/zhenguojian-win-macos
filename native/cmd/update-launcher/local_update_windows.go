package main

import (
	"duanjuapp/native/secureupdate"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func separatedDirectories(a, b string) bool {
	a, b = filepath.Clean(a), filepath.Clean(b)
	if strings.EqualFold(a, b) {
		return false
	}
	relative, err := filepath.Rel(a, b)
	if err == nil && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		return false
	}
	relative, err = filepath.Rel(b, a)
	return err != nil || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator))
}

func installLocalUpdate(root, descriptorPath, archivePath string) error {
	if !filepath.IsAbs(root) {
		return errors.New("请提供原软件目录的绝对路径")
	}
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	sourceRoot := filepath.Dir(executable)
	root = filepath.Clean(root)
	if !separatedDirectories(root, sourceRoot) || secureupdate.NoLinks(root) != nil {
		return errors.New("新包目录与原安装目录不能重叠或包含链接")
	}
	if err = secureupdate.VerifyTree(sourceRoot, publicKey, edition, distributionID, version, false); err != nil {
		return fmt.Errorf("新包自身未通过签名验证：%w", err)
	}
	if descriptorPath == "" {
		descriptorPath = filepath.Join(filepath.Dir(sourceRoot), edition+"-windows-x64.update.json")
	}
	if archivePath == "" {
		archivePath = filepath.Join(filepath.Dir(sourceRoot), secureupdate.ArchiveName(edition, version))
	}
	descriptorInfo, err := os.Lstat(descriptorPath)
	if err != nil || !descriptorInfo.Mode().IsRegular() || descriptorInfo.Size() > 16384 || secureupdate.NoLinks(descriptorPath) != nil {
		return errors.New("本地签名更新清单缺失或无效")
	}
	metadata, err := os.ReadFile(descriptorPath)
	if err != nil {
		return err
	}
	release, err := secureupdate.ReadRelease(metadata, publicKey, edition, distributionID)
	if err != nil || release.Version != version {
		return errors.New("本地更新清单与新包版本或分发身份不符")
	}
	oldVersion, found := processProduct(filepath.Join(root, edition+".exe"))
	if !found || !secureupdate.Newer(version, oldVersion) {
		return errors.New("原目录软件身份不符，或目标版本并不更新")
	}
	if err = secureupdate.VerifyTree(root, publicKey, edition, distributionID, oldVersion, false); err != nil {
		return fmt.Errorf("原安装目录未通过签名验证：%w", err)
	}
	processes, err := productProcesses(root, true)
	if err != nil {
		return err
	}
	for _, process := range processes {
		if processInsideRoot(root, process.path) {
			return errors.New("请先从软件托盘主动退出原目录中的程序，再执行本地更新")
		}
	}
	install, err := secureupdate.Locate(root, edition, distributionID, publicKey, oldVersion)
	if err != nil {
		return err
	}
	slot, err := install.Stage(archivePath, metadata, oldVersion)
	if err != nil {
		return fmt.Errorf("本地更新包未通过完整校验：%w", err)
	}
	previous := install.Selection().Active
	if previous == slot {
		previous = ""
	}
	if err = install.Commit(secureupdate.Selection{Active: slot, Previous: previous}); err != nil {
		return err
	}
	appendUpdateLog(root, "local_start", version, "已验证本地 ZIP、签名清单及原安装目录")
	installed, err := install.ApplyStaged(slot, verifyInstalledRoot)
	if err != nil {
		_ = install.Commit(secureupdate.Selection{})
		appendUpdateLog(root, "local_failed", version, err.Error())
		return err
	}
	appendUpdateLog(root, "local_installed", installed, "原目录已完成覆盖；下载、设置和日志保留")
	return nil
}
