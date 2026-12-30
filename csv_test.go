package main

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func writeTempCSV(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "export.csv")
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatalf("failed to write temp csv: %v", err)
	}
	return path
}

func TestReadBookmarksFromCSVExport(t *testing.T) {
	t.Run("single bookmark", func(t *testing.T) {
		path := writeTempCSV(t, "URL,Title,Selection,Folder,Timestamp\n"+
			"https://example.com/1,Example 1,Quote 1,Unread,1700000001\n")

		got, err := readBookmarksFromCSVExport(path)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		want := map[string]*bookmarkData{
			"https://example.com/1": {
				BookmarkExportMeta: &bookmarkExportMeta{
					URL:       "https://example.com/1",
					Title:     "Example 1",
					Selection: "Quote 1",
					Folder:    "Unread",
					Timestamp: "1700000001",
				},
				ContainingFolder: "Unread",
			},
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("got %+v, want %+v", got, want)
		}
	})

	t.Run("multiple bookmarks including last row", func(t *testing.T) {
		path := writeTempCSV(t, "URL,Title,Selection,Folder,Timestamp\n"+
			"https://example.com/1,Example 1,Quote 1,Unread,1700000001\n"+
			"https://example.com/2,Example 2,,Archive,1700000002\n"+
			"https://example.com/3,Example 3,Quote 3,Starred,1700000003\n")

		got, err := readBookmarksFromCSVExport(path)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		if len(got) != 3 {
			t.Fatalf("got %d bookmarks, want 3", len(got))
		}

		wantLast := &bookmarkData{
			BookmarkExportMeta: &bookmarkExportMeta{
				URL:       "https://example.com/3",
				Title:     "Example 3",
				Selection: "Quote 3",
				Folder:    "Starred",
				Timestamp: "1700000003",
			},
			ContainingFolder: "Starred",
		}
		for _, url := range []string{"https://example.com/1", "https://example.com/2", "https://example.com/3"} {
			if _, ok := got[url]; !ok {
				t.Errorf("missing expected bookmark %q", url)
			}
		}
		if !reflect.DeepEqual(got["https://example.com/3"], wantLast) {
			t.Fatalf("last row got %+v, want %+v", got["https://example.com/3"], wantLast)
		}
	})

	t.Run("header only", func(t *testing.T) {
		path := writeTempCSV(t, "URL,Title,Selection,Folder,Timestamp\n")

		got, err := readBookmarksFromCSVExport(path)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(got) != 0 {
			t.Fatalf("got %d bookmarks, want 0", len(got))
		}
	})

	t.Run("empty file", func(t *testing.T) {
		path := writeTempCSV(t, "")

		got, err := readBookmarksFromCSVExport(path)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(got) != 0 {
			t.Fatalf("got %d bookmarks, want 0", len(got))
		}
	})

	t.Run("malformed short row without header", func(t *testing.T) {
		path := writeTempCSV(t, "https://example.com/1,Only Title\n")

		got, err := readBookmarksFromCSVExport(path)
		if err == nil {
			t.Fatalf("expected error for short row, got nil (bookmarks: %+v)", got)
		}
	})

	t.Run("malformed short row with header", func(t *testing.T) {
		path := writeTempCSV(t, "URL,Title,Selection,Folder,Timestamp\n"+
			"https://example.com/1,Only Title\n")

		got, err := readBookmarksFromCSVExport(path)
		if err == nil {
			t.Fatalf("expected error for short row, got nil (bookmarks: %+v)", got)
		}
	})

	t.Run("missing file", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "does-not-exist.csv")

		got, err := readBookmarksFromCSVExport(path)
		if err == nil {
			t.Fatalf("expected error for missing file, got nil (bookmarks: %+v)", got)
		}
	})
}
