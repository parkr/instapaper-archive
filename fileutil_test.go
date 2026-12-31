package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/ochronus/instapaper-go-client/instapaper"
)

func TestFileExists(t *testing.T) {
	dir := t.TempDir()

	t.Run("missing path", func(t *testing.T) {
		exists, err := fileExists(filepath.Join(dir, "does-not-exist"))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if exists {
			t.Fatalf("got exists = true, want false")
		}
	})

	t.Run("existing file", func(t *testing.T) {
		path := filepath.Join(dir, "existing.txt")
		if err := os.WriteFile(path, []byte("hello"), 0644); err != nil {
			t.Fatalf("setup WriteFile failed: %v", err)
		}
		exists, err := fileExists(path)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !exists {
			t.Fatalf("got exists = false, want true")
		}
	})

	t.Run("ENOTDIR error", func(t *testing.T) {
		regularFile := filepath.Join(dir, "regular")
		if err := os.WriteFile(regularFile, []byte("data"), 0644); err != nil {
			t.Fatalf("setup WriteFile failed: %v", err)
		}
		exists, err := fileExists(filepath.Join(regularFile, "child"))
		if err == nil {
			t.Fatalf("expected error for ENOTDIR, got nil (exists=%v)", exists)
		}
		if exists {
			t.Fatalf("got exists = true on error, want false")
		}
		if !errors.Is(err, syscall.ENOTDIR) {
			t.Fatalf("expected ENOTDIR, got: %v", err)
		}
	})
}

func TestWriteFileAtomic(t *testing.T) {
	assertNoTempFiles := func(t *testing.T, dir string) {
		t.Helper()
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatalf("ReadDir(%q) failed: %v", dir, err)
		}
		for _, entry := range entries {
			if strings.HasPrefix(entry.Name(), ".tmp-") {
				t.Fatalf("leftover temp file found: %s", entry.Name())
			}
		}
	}

	t.Run("creates and replaces file with exact bytes and mode", func(t *testing.T) {
		dir := t.TempDir()
		target := filepath.Join(dir, "output.txt")

		first := []byte("first payload")
		if err := writeFileAtomic(target, first, 0644); err != nil {
			t.Fatalf("initial writeFileAtomic failed: %v", err)
		}
		got, err := os.ReadFile(target)
		if err != nil {
			t.Fatalf("ReadFile failed: %v", err)
		}
		if !bytes.Equal(got, first) {
			t.Fatalf("got %q, want %q", got, first)
		}
		info, err := os.Stat(target)
		if err != nil {
			t.Fatalf("Stat failed: %v", err)
		}
		if perm := info.Mode().Perm(); perm != 0644 {
			t.Fatalf("got perm %o, want 0644", perm)
		}
		assertNoTempFiles(t, dir)

		second := []byte("replacement payload with different length")
		if err := writeFileAtomic(target, second, 0644); err != nil {
			t.Fatalf("replacement writeFileAtomic failed: %v", err)
		}
		got, err = os.ReadFile(target)
		if err != nil {
			t.Fatalf("ReadFile after replace failed: %v", err)
		}
		if !bytes.Equal(got, second) {
			t.Fatalf("got %q, want %q", got, second)
		}
		info, err = os.Stat(target)
		if err != nil {
			t.Fatalf("Stat after replace failed: %v", err)
		}
		if perm := info.Mode().Perm(); perm != 0644 {
			t.Fatalf("got perm %o after replace, want 0644", perm)
		}
		assertNoTempFiles(t, dir)
	})

	t.Run("non-existent parent directory returns error", func(t *testing.T) {
		dir := t.TempDir()
		target := filepath.Join(dir, "missing", "output.txt")
		if err := writeFileAtomic(target, []byte("data"), 0644); err == nil {
			t.Fatal("expected error for non-existent parent dir, got nil")
		}
		assertNoTempFiles(t, dir)
	})

	t.Run("target is a directory returns error and leaves contents untouched", func(t *testing.T) {
		dir := t.TempDir()
		targetDir := filepath.Join(dir, "target-dir")
		if err := os.Mkdir(targetDir, 0755); err != nil {
			t.Fatalf("Mkdir failed: %v", err)
		}
		sentinel := filepath.Join(targetDir, "keep.txt")
		if err := os.WriteFile(sentinel, []byte("untouched"), 0644); err != nil {
			t.Fatalf("setup WriteFile failed: %v", err)
		}

		if err := writeFileAtomic(targetDir, []byte("overwrite"), 0644); err == nil {
			t.Fatal("expected error when target is a directory, got nil")
		}
		got, err := os.ReadFile(sentinel)
		if err != nil {
			t.Fatalf("sentinel file missing or unreadable: %v", err)
		}
		if string(got) != "untouched" {
			t.Fatalf("sentinel content = %q, want %q", got, "untouched")
		}
		assertNoTempFiles(t, dir)
	})
}

func TestJekyllOutputWriter_Write_StatError(t *testing.T) {
	dir := t.TempDir()
	// Create _data as a regular file so os.Stat(_data/<id>.json) fails with ENOTDIR.
	dataPath := filepath.Join(dir, "_data")
	if err := os.WriteFile(dataPath, []byte("not a directory"), 0644); err != nil {
		t.Fatalf("setup WriteFile failed: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "_posts"), 0755); err != nil {
		t.Fatalf("setup MkdirAll _posts failed: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "_mirror"), 0755); err != nil {
		t.Fatalf("setup MkdirAll _mirror failed: %v", err)
	}

	w := jekyllOutputWriter{Directory: dir}
	bookmark := bookmarkData{
		Bookmark: &instapaper.Bookmark{
			ID:    1234,
			Title: "Stat Error Test",
			URL:   "https://example.com/stat-error",
			Time:  1288608076,
		},
		FullText: "article body",
	}

	err := w.Write(bookmark)
	if err == nil {
		t.Fatal("expected error when _data is a regular file, got nil")
	}
	if !errors.Is(err, syscall.ENOTDIR) {
		t.Fatalf("expected ENOTDIR, got: %v", err)
	}
}
