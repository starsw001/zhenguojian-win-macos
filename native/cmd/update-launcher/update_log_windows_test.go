package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAppendUpdateLogKeepsResultInOriginalDirectory(t *testing.T) {
	root := t.TempDir()
	appendUpdateLog(root, "failed", "1.1.104+235", "原位更新未完成，已恢复旧版")
	body, err := os.ReadFile(filepath.Join(root, "logs", "update.log"))
	if err != nil || !strings.Contains(string(body), "event=failed") || !strings.Contains(string(body), "version=1.1.104+235") || !strings.Contains(string(body), "已恢复旧版") {
		t.Fatal(string(body), err)
	}
}
