package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestReadPasswordFromFileTrimsWhitespace(t *testing.T) {
	path := filepath.Join(t.TempDir(), "password.txt")
	if err := os.WriteFile(path, []byte("  s3cr3t-passw0rd \n\t"), 0o600); err != nil {
		t.Fatalf("unable to write password file: %v", err)
	}

	got, err := readPassword(path)
	if err != nil {
		t.Fatalf("readPassword(%q) returned unexpected error: %v", path, err)
	}
	want := "s3cr3t-passw0rd"
	if got != want {
		t.Fatalf("readPassword(%q) = %q, want %q", path, got, want)
	}
}

func TestReadPasswordMissingFileReturnsError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "does-not-exist.txt")

	_, err := readPassword(path)
	if err == nil {
		t.Fatalf("readPassword(%q) expected an error, got nil", path)
	}
}
