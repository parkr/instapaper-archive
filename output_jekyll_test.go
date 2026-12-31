package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/ochronus/instapaper-go-client/instapaper"
)

func TestJekyllOutputWriter_Preflight(t *testing.T) {
	w := jekyllOutputWriter{Directory: t.TempDir()}
	if err := w.Preflight(); err != nil {
		t.Fatalf("preflight failed: %v", err)
	}
	for _, subdir := range []string{"_posts", "_data", "_mirror"} {
		exists, err := fileExists(filepath.Join(w.Directory, subdir))
		if err != nil {
			t.Fatalf("fileExists(%q) returned unexpected error: %v", subdir, err)
		}
		if !exists {
			t.Fatalf("expected subdirectory %q to exist", subdir)
		}
	}
}

func TestJekyllOutputWriter_Write(t *testing.T) {
	w := jekyllOutputWriter{Directory: t.TempDir()}
	if err := w.Preflight(); err != nil {
		t.Fatalf("preflight failed: %v", err)
	}
	bookmark := bookmarkData{
		Bookmark: &instapaper.Bookmark{
			Hash:              "hash1234",
			Description:       "A description",
			ID:                1234,
			Title:             "Title for the bookmark",
			URL:               "https://example.com/bookmark1234",
			ProgressTimestamp: 5678,
			Time:              1288608076,
			Progress:          0.5,
			Starred:           "starred1234",
		},
		BookmarkExportMeta: &bookmarkExportMeta{
			URL:       "https://example.com/bookmark1234",
			Title:     "Title for the bookmark",
			Selection: "selection1234",
			Folder:    instapaper.FolderIDUnread,
			Timestamp: "1288608076",
			Hash:      "hash1234",
		},
		FullText: "full text\n\nof an article",
		Highlights: []instapaper.Highlight{
			{
				ID:         92841,
				BookmarkID: 1234,
				Text:       "Text of the highlight",
				Note:       "Note for highlight",
				Time:       json.Number(strconv.FormatInt(time.Now().UnixMilli(), 10)),
				Position:   10,
			},
		},
		ContainingFolder: "Books To Read",
	}
	if err := w.Write(bookmark); err != nil {
		t.Fatalf("write failed: %v", err)
	}

	// Now, verify.
	fileContentsMatch(t, filepath.Join(w.Directory, "_data", "1234.json"), `"Title": "Title for the bookmark",`)
	fileContentsMatch(t, filepath.Join(w.Directory, "_data", "1234.highlights.json"), `"Text": "Text of the highlight",`)
	fileContentsMatch(t, filepath.Join(w.Directory, "_mirror", "1234.html"), "full text\n\nof an article")
	fileContentsMatch(t, filepath.Join(w.Directory, "_posts", "2010-11-01-1234.html"), `archive_id: "1234"`)
	fileContentsMatch(t, filepath.Join(w.Directory, "_posts", "2010-11-01-1234.html"), `category: "Books To Read"`)
	fileContentsMatch(t, filepath.Join(w.Directory, "_posts", "2010-11-01-1234.html"), "{% raw %}\nfull text\n\nof an article")
}

func TestJekyllOutputWriter_Write_Idempotent(t *testing.T) {
	w := jekyllOutputWriter{Directory: t.TempDir()}
	if err := w.Preflight(); err != nil {
		t.Fatalf("preflight failed: %v", err)
	}

	original := bookmarkData{
		Bookmark: &instapaper.Bookmark{
			Hash:  "hash1234",
			ID:    1234,
			Title: "Original Title",
			URL:   "https://example.com/original",
			Time:  1288608076,
		},
		FullText: "original article body",
		Highlights: []instapaper.Highlight{
			{
				ID:         1,
				BookmarkID: 1234,
				Text:       "Original highlight",
			},
		},
		ContainingFolder: "Original Folder",
	}
	if err := w.Write(original); err != nil {
		t.Fatalf("first write failed: %v", err)
	}

	paths := []string{
		filepath.Join(w.Directory, "_data", "1234.json"),
		filepath.Join(w.Directory, "_data", "1234.highlights.json"),
		filepath.Join(w.Directory, "_mirror", "1234.html"),
		filepath.Join(w.Directory, "_posts", original.GetYYYYMMDD()+"-1234.html"),
	}
	before := make(map[string][]byte, len(paths))
	for _, p := range paths {
		data, err := os.ReadFile(p)
		if err != nil {
			t.Fatalf("failed to read %q after first write: %v", p, err)
		}
		before[p] = data
	}

	updated := bookmarkData{
		Bookmark: &instapaper.Bookmark{
			Hash:  "hash1234",
			ID:    1234,
			Title: "Updated Title",
			URL:   "https://example.com/updated",
			Time:  1288608076,
		},
		FullText: "updated article body",
		Highlights: []instapaper.Highlight{
			{
				ID:         2,
				BookmarkID: 1234,
				Text:       "Updated highlight",
			},
		},
		ContainingFolder: "Updated Folder",
	}
	if err := w.Write(updated); err != nil {
		t.Fatalf("second write failed: %v", err)
	}

	for _, p := range paths {
		after, err := os.ReadFile(p)
		if err != nil {
			t.Fatalf("failed to read %q after second write: %v", p, err)
		}
		if !bytes.Equal(before[p], after) {
			t.Fatalf("file %q was overwritten on second write:\nbefore:\n%s\nafter:\n%s", p, before[p], after)
		}
	}
}

func TestJekyllOutputWriter_Write_EmptyTextAndHighlights(t *testing.T) {
	w := jekyllOutputWriter{Directory: t.TempDir()}
	if err := w.Preflight(); err != nil {
		t.Fatalf("preflight failed: %v", err)
	}

	bookmark := bookmarkData{
		Bookmark: &instapaper.Bookmark{
			Hash:  "hash5678",
			ID:    5678,
			Title: "Empty Content Bookmark",
			URL:   "https://example.com/empty",
			Time:  1288608076,
		},
		ContainingFolder: "Unread",
	}
	if err := w.Write(bookmark); err != nil {
		t.Fatalf("write failed: %v", err)
	}

	fileContentsMatch(t, filepath.Join(w.Directory, "_data", "5678.json"), `"Title": "Empty Content Bookmark",`)
	fileContentsMatch(t, filepath.Join(w.Directory, "_posts", bookmark.GetYYYYMMDD()+"-5678.html"), `archive_id: "5678"`)

	for _, absent := range []string{
		filepath.Join(w.Directory, "_mirror", "5678.html"),
		filepath.Join(w.Directory, "_data", "5678.highlights.json"),
	} {
		if _, err := os.Stat(absent); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("expected %q not to exist, got err=%v", absent, err)
		}
	}
}
