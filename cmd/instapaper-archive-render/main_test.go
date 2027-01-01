package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/parkr/instapaper-archive/v2/internal/store"
)

func seedStore(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	st := store.New(dir)

	b := store.Bookmark{
		ID:      "123",
		URL:     "https://example.com/123",
		Title:   "Sample Bookmark",
		SavedAt: time.Date(2024, 9, 1, 10, 0, 0, 0, time.UTC).Unix(),
		Starred: true,
		Folders: []store.Folder{{Title: "Saved", Slug: "saved"}},
	}
	if _, err := st.WriteMetadata(b); err != nil {
		t.Fatalf("WriteMetadata: %v", err)
	}
	if _, err := st.WriteHTMLOnce(b.ID, []byte("<p>Hello archive</p>")); err != nil {
		t.Fatalf("WriteHTMLOnce: %v", err)
	}
	return dir
}

func TestRunFormats(t *testing.T) {
	storeDir := seedStore(t)

	cases := []struct {
		name      string
		args      func(toDir string) []string
		wantOut   func(toDir string) string
		wantFiles []string
	}{
		{
			name: "jekyll flat",
			args: func(toDir string) []string {
				return []string{"-from", storeDir, "-to", toDir, "-format=jekyll"}
			},
			wantOut: func(toDir string) string {
				return fmt.Sprintf("Rendered 1 bookmarks as jekyll to %s\n", toDir)
			},
			wantFiles: []string{
				"_data/123.json",
				"_posts/2024-09-01-123.html",
				"_mirror/123.html",
			},
		},
		{
			name: "jekyll by-year",
			args: func(toDir string) []string {
				return []string{"-from", storeDir, "-to", toDir, "-format=JEKYLL", "-by-year"}
			},
			wantOut: func(toDir string) string {
				return fmt.Sprintf("Rendered 1 bookmarks as jekyll to %s\n", toDir)
			},
			wantFiles: []string{
				"_data/123.json",
				"_posts/2024/2024-09-01-123.html",
				"_mirror/2024/123.html",
			},
		},
		{
			name: "hugo flat",
			args: func(toDir string) []string {
				return []string{"-from", storeDir, "-to", toDir, "-format=hugo"}
			},
			wantOut: func(toDir string) string {
				return fmt.Sprintf("Rendered 1 bookmarks as hugo to %s\n", toDir)
			},
			wantFiles: []string{
				"data/bookmarks/123.json",
				"content/bookmarks/_index.md",
				"content/bookmarks/2024-09-01-123.html",
			},
		},
		{
			name: "hugo by-year",
			args: func(toDir string) []string {
				return []string{"-from", storeDir, "-to", toDir, "-format=hugo", "-by-year"}
			},
			wantOut: func(toDir string) string {
				return fmt.Sprintf("Rendered 1 bookmarks as hugo to %s\n", toDir)
			},
			wantFiles: []string{
				"data/bookmarks/123.json",
				"content/bookmarks/_index.md",
				"content/bookmarks/2024/_index.md",
				"content/bookmarks/2024/2024-09-01-123.html",
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			toDir := t.TempDir()
			var stdout, stderr bytes.Buffer
			if err := run(tc.args(toDir), &stdout, &stderr); err != nil {
				t.Fatalf("run() unexpected error: %v (stderr=%q)", err, stderr.String())
			}
			if stdout.String() != tc.wantOut(toDir) {
				t.Fatalf("stdout = %q, want %q", stdout.String(), tc.wantOut(toDir))
			}
			if stderr.Len() != 0 {
				t.Fatalf("unexpected stderr: %q", stderr.String())
			}
			for _, rel := range tc.wantFiles {
				if _, err := os.Stat(filepath.Join(toDir, rel)); err != nil {
					t.Fatalf("expected file %s: %v", rel, err)
				}
			}
		})
	}
}

func TestRunUnsupportedFormat(t *testing.T) {
	storeDir := t.TempDir()
	toDir := t.TempDir()
	var stdout, stderr bytes.Buffer

	err := run([]string{"-from", storeDir, "-to", toDir, "-format=markdown"}, &stdout, &stderr)
	if err == nil {
		t.Fatal("expected error for unsupported format, got nil")
	}
	if !strings.Contains(err.Error(), "unsupported format") {
		t.Fatalf("error = %q, expected mention of unsupported format", err.Error())
	}
	if stdout.Len() != 0 {
		t.Fatalf("expected empty stdout, got %q", stdout.String())
	}
}

func TestRunMissingAndEmptyStore(t *testing.T) {
	t.Run("missing -from dir returns error and does not create -to", func(t *testing.T) {
		fromDir := filepath.Join(t.TempDir(), "missing")
		toDir := filepath.Join(t.TempDir(), "out")
		var stdout, stderr bytes.Buffer

		err := run([]string{"-from", fromDir, "-to", toDir, "-format=jekyll"}, &stdout, &stderr)
		if err == nil {
			t.Fatal("expected error for missing -from directory, got nil")
		}
		if _, statErr := os.Stat(toDir); !os.IsNotExist(statErr) {
			t.Fatalf("expected -to not to be created, got err=%v", statErr)
		}
	})

	t.Run("unmigrated v1 dir without bookmarks returns error and does not create -to", func(t *testing.T) {
		fromDir := t.TempDir()
		if err := os.WriteFile(filepath.Join(fromDir, "index.html"), []byte("v1"), 0644); err != nil {
			t.Fatalf("WriteFile: %v", err)
		}
		toDir := filepath.Join(t.TempDir(), "out")
		var stdout, stderr bytes.Buffer

		err := run([]string{"-from", fromDir, "-to", toDir, "-format=hugo"}, &stdout, &stderr)
		if err == nil {
			t.Fatal("expected error for -from without bookmarks/, got nil")
		}
		if _, statErr := os.Stat(toDir); !os.IsNotExist(statErr) {
			t.Fatalf("expected -to not to be created, got err=%v", statErr)
		}
	})

	t.Run("existing empty bookmarks dir succeeds with 0", func(t *testing.T) {
		fromDir := t.TempDir()
		if err := os.MkdirAll(filepath.Join(fromDir, "bookmarks"), 0755); err != nil {
			t.Fatalf("MkdirAll: %v", err)
		}
		toDir := filepath.Join(t.TempDir(), "out")
		var stdout, stderr bytes.Buffer

		if err := run([]string{"-from", fromDir, "-to", toDir, "-format=jekyll"}, &stdout, &stderr); err != nil {
			t.Fatalf("run() unexpected error: %v", err)
		}
		want := fmt.Sprintf("Rendered 0 bookmarks as jekyll to %s\n", toDir)
		if stdout.String() != want {
			t.Fatalf("stdout = %q, want %q", stdout.String(), want)
		}
	})
}

func TestRunHelp(t *testing.T) {
	var stdout, stderr bytes.Buffer
	err := run([]string{"-h"}, &stdout, &stderr)
	if !errors.Is(err, flag.ErrHelp) {
		t.Fatalf("run(-h) err = %v, want flag.ErrHelp", err)
	}
}
