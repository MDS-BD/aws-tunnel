package cache

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWriteCacheFileReplacesExisting(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "cache.json")
	for _, content := range []string{`{"old":"longer content"}`, `{"new":true}`} {
		if err := writeCacheFile(path, []byte(content)); err != nil {
			t.Fatalf("write cache: %v", err)
		}
		got, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read cache: %v", err)
		}
		if string(got) != content {
			t.Errorf("cache = %q, want %q", got, content)
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.Name() != "cache.json" {
			t.Errorf("temporary file left behind: %s", entry.Name())
		}
	}
}

func TestWriteCacheFileFailedReplacement(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "cache.json")
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	original := filepath.Join(path, "original")
	if err := os.WriteFile(original, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := writeCacheFile(path, []byte("replacement")); err == nil {
		t.Fatal("replacement of a nonempty directory succeeded")
	}
	got, err := os.ReadFile(original)
	if err != nil || string(got) != "keep" {
		t.Fatalf("original changed: %q, %v", got, err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.Name() != "cache.json" {
			t.Errorf("temporary file left behind: %s", entry.Name())
		}
	}
}
