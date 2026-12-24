package main

import (
	"path/filepath"
	"testing"
)

func TestLocalUpdateRejectsOverlappingDirectories(t *testing.T) {
	root := t.TempDir()
	if separatedDirectories(root, root) || separatedDirectories(root, filepath.Join(root, "new")) || separatedDirectories(filepath.Join(root, "new"), root) {
		t.Fatal("overlapping source and install directories were accepted")
	}
	if !separatedDirectories(filepath.Join(root, "old"), filepath.Join(root, "new")) {
		t.Fatal("separate version directories were rejected")
	}
}
