package main

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/parkr/instapaper-archive/v2/internal/store"
)

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatalf("mkdir %s: %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func TestMigrateV1FullAndIdempotent(t *testing.T) {
	from := t.TempDir()
	to := t.TempDir()

	v1JSON := `{
  "Bookmark": {
    "bookmark_id": 12345,
    "Hash": "abc123",
    "Title": "API Title",
    "Description": "Saved desc",
    "URL": "https://example.com/article",
    "private_source": "src-note",
    "Time": 1700000000,
    "Progress": 0.5,
    "progress_timestamp": 1700000100,
    "Starred": "1"
  },
  "BookmarkExportMeta": {
    "URL": "https://example.com/article",
    "Title": "CSV Title",
    "Selection": "Highlighted excerpt",
    "Folder": "Reading List",
    "Timestamp": "1700000042",
    "Hash": "csvhash"
  },
  "ContainingFolder": "Tech"
}`
	v1Highlights := `[
  {
    "highlight_id": 99,
    "bookmark_id": 12345,
    "Text": "Important quote",
    "Note": "Great point",
    "Time": 1700000200,
    "Position": 2
  },
  {
    "highlight_id": 98,
    "bookmark_id": 12345,
    "Text": "Earlier quote",
    "Note": "",
    "Time": 1700000150.9,
    "Position": 1
  }
]`
	htmlContent := "<html><body><p>Archived article</p></body></html>"

	writeFile(t, filepath.Join(from, "_data", "12345.json"), v1JSON)
	writeFile(t, filepath.Join(from, "_data", "12345.highlights.json"), v1Highlights)
	writeFile(t, filepath.Join(from, "_mirror", "12345.html"), htmlContent)
	// Dotfiles and subdirectories should be ignored.
	writeFile(t, filepath.Join(from, "_data", ".hidden.json"), "not json")
	writeFile(t, filepath.Join(from, "_mirror", ".hidden.html"), "ignored")
	if err := os.MkdirAll(filepath.Join(from, "_data", "subdir"), 0755); err != nil {
		t.Fatal(err)
	}

	var logBuf bytes.Buffer
	rep, err := migrateV1(options{FromDir: from, ToDir: to, LogOut: &logBuf})
	if err != nil {
		t.Fatalf("migrateV1 failed: %v", err)
	}
	if rep.MetadataWritten != 1 || rep.MetadataUnchanged != 0 || rep.HTMLWritten != 1 || rep.HTMLUnchanged != 0 {
		t.Fatalf("unexpected first-run report: %+v", rep)
	}
	if rep.Merged != 0 || rep.Conflicts != 0 || rep.Warnings != 0 {
		t.Fatalf("unexpected counts in first-run report: %+v", rep)
	}

	// Verify source files remain untouched.
	gotSrc, err := os.ReadFile(filepath.Join(from, "_data", "12345.json"))
	if err != nil {
		t.Fatalf("read source: %v", err)
	}
	if string(gotSrc) != v1JSON {
		t.Fatalf("source file was modified")
	}

	// Verify canonical v2 store output.
	st := store.New(to)
	b, err := st.ReadMetadata("12345")
	if err != nil {
		t.Fatalf("ReadMetadata: %v", err)
	}
	want := store.Bookmark{
		SchemaVersion:     store.CurrentSchemaVersion,
		ID:                "12345",
		BookmarkID:        12345,
		Hash:              "abc123",
		URL:               "https://example.com/article",
		Title:             "API Title",
		Description:       "Saved desc",
		Selection:         "Highlighted excerpt",
		Folders:           []store.Folder{{Title: "Reading List"}, {Title: "Tech"}},
		Starred:           true,
		Progress:          0.5,
		ProgressTimestamp: 1700000100,
		SavedAt:           1700000042,
		SavedAtRFC3339:    "2023-11-14T22:14:02Z",
		PrivateSource:     "src-note",
		Highlights: []store.Highlight{
			{ID: 98, Text: "Earlier quote", Note: "", Time: 1700000150, Position: 1},
			{ID: 99, Text: "Important quote", Note: "Great point", Time: 1700000200, Position: 2},
		},
	}
	if !reflect.DeepEqual(b, want) {
		t.Fatalf("bookmark mismatch:\ngot:  %+v\nwant: %+v", b, want)
	}
	gotHTML, ok, err := st.ReadHTML("12345")
	if err != nil || !ok || string(gotHTML) != htmlContent {
		t.Fatalf("unexpected HTML: ok=%v err=%v content=%q", ok, err, string(gotHTML))
	}

	// Second run must be idempotent.
	rep2, err := migrateV1(options{FromDir: from, ToDir: to, LogOut: &logBuf})
	if err != nil {
		t.Fatalf("second migrateV1 failed: %v", err)
	}
	if rep2.MetadataWritten != 0 || rep2.HTMLWritten != 0 || rep2.Conflicts != 0 {
		t.Fatalf("expected idempotent second run, got %+v", rep2)
	}
	if rep2.MetadataUnchanged != 1 || rep2.HTMLUnchanged != 1 {
		t.Fatalf("expected unchanged counts on second run, got %+v", rep2)
	}
}

func TestMigrateV1ConflictsAndOverwrite(t *testing.T) {
	from := t.TempDir()
	to := t.TempDir()

	writeFile(t, filepath.Join(from, "_data", "42.json"), `{
  "Bookmark": {
    "bookmark_id": 42,
    "Title": "New Title",
    "URL": "https://example.com/42",
    "Time": 1700000000
  }
}`)
	writeFile(t, filepath.Join(from, "_mirror", "42.html"), "<p>new html</p>")

	st := store.New(to)
	existing := store.Bookmark{
		ID:         "42",
		BookmarkID: 42,
		Title:      "Existing Title",
		URL:        "https://example.com/42",
		SavedAt:    1700000000,
	}
	if _, err := st.WriteMetadata(existing); err != nil {
		t.Fatal(err)
	}
	if _, err := st.WriteHTMLOnce("42", []byte("<p>existing html</p>")); err != nil {
		t.Fatal(err)
	}

	// Overwrite: false preserves destination and reports conflicts.
	rep, err := migrateV1(options{FromDir: from, ToDir: to, Overwrite: false})
	if err != nil {
		t.Fatalf("migrateV1 failed: %v", err)
	}
	if rep.Conflicts != 2 || rep.MetadataWritten != 0 || rep.HTMLWritten != 0 {
		t.Fatalf("expected 2 conflicts and 0 writes, got %+v", rep)
	}
	got, err := st.ReadMetadata("42")
	if err != nil {
		t.Fatal(err)
	}
	if got.Title != "Existing Title" {
		t.Fatalf("expected destination metadata to be preserved, got %q", got.Title)
	}
	gotHTML, ok, err := st.ReadHTML("42")
	if err != nil || !ok || string(gotHTML) != "<p>existing html</p>" {
		t.Fatalf("expected destination HTML to be preserved, got ok=%v err=%v html=%q", ok, err, string(gotHTML))
	}

	// Overwrite: true updates destination.
	rep2, err := migrateV1(options{FromDir: from, ToDir: to, Overwrite: true})
	if err != nil {
		t.Fatalf("migrateV1 overwrite failed: %v", err)
	}
	if rep2.Conflicts != 0 || rep2.MetadataWritten != 1 || rep2.HTMLWritten != 1 {
		t.Fatalf("expected 0 conflicts and 2 writes, got %+v", rep2)
	}
	got, err = st.ReadMetadata("42")
	if err != nil {
		t.Fatal(err)
	}
	if got.Title != "New Title" {
		t.Fatalf("expected updated metadata, got %q", got.Title)
	}
	gotHTML, ok, err = st.ReadHTML("42")
	if err != nil || !ok || string(gotHTML) != "<p>new html</p>" {
		t.Fatalf("expected updated HTML, got ok=%v err=%v html=%q", ok, err, string(gotHTML))
	}
}

func TestMigrateV1RefusesNewerSchemaVersion(t *testing.T) {
	from := t.TempDir()
	to := t.TempDir()

	writeFile(t, filepath.Join(from, "_data", "7.json"), `{
  "Bookmark": {
    "bookmark_id": 7,
    "Title": "Old Title",
    "URL": "https://example.com/7"
  }
}`)
	futurePath := filepath.Join(to, "bookmarks", "7.json")
	futureContent := `{
  "schema_version": 2,
  "id": "7",
  "url": "https://example.com/7",
  "title": "Future Title"
}
`
	writeFile(t, futurePath, futureContent)

	for _, dryRun := range []bool{false, true} {
		_, err := migrateV1(options{
			FromDir:   from,
			ToDir:     to,
			Overwrite: true,
			DryRun:    dryRun,
		})
		if err == nil {
			t.Fatalf("dryRun=%v: expected error for newer schema_version, got nil", dryRun)
		}
		if !strings.Contains(err.Error(), "schema_version") {
			t.Fatalf("dryRun=%v: expected schema_version error, got %v", dryRun, err)
		}
		got, readErr := os.ReadFile(futurePath)
		if readErr != nil {
			t.Fatal(readErr)
		}
		if string(got) != futureContent {
			t.Fatalf("dryRun=%v: future schema file was modified", dryRun)
		}
	}
}

func TestMigrateV1DryRunCreatesNoFiles(t *testing.T) {
	from := t.TempDir()
	base := t.TempDir()
	to := filepath.Join(base, "nonexistent-store")

	writeFile(t, filepath.Join(from, "_data", "101.json"), `{
  "Bookmark": {
    "bookmark_id": 101,
    "Title": "Dry Run",
    "URL": "https://example.com/101"
  }
}`)
	writeFile(t, filepath.Join(from, "_mirror", "101.html"), "<p>dry</p>")
	// 0-byte mirror file should be treated as empty (not written).
	writeFile(t, filepath.Join(from, "_data", "102.json"), `{
  "Bookmark": {
    "bookmark_id": 102,
    "Title": "Empty Mirror",
    "URL": "https://example.com/102"
  }
}`)
	writeFile(t, filepath.Join(from, "_mirror", "102.html"), "")

	rep, err := migrateV1(options{FromDir: from, ToDir: to, DryRun: true})
	if err != nil {
		t.Fatalf("dry-run migrateV1 failed: %v", err)
	}
	if rep.MetadataWritten != 2 || rep.HTMLWritten != 1 || rep.Conflicts != 0 {
		t.Fatalf("unexpected dry-run report: %+v", rep)
	}
	if _, err := os.Stat(to); !os.IsNotExist(err) {
		t.Fatalf("expected dry-run not to create destination dir, stat err=%v", err)
	}
}

func TestMigrateV1DeduplicatesSyntheticIntoNumeric(t *testing.T) {
	from := t.TempDir()
	to := t.TempDir()
	sharedURL := "https://example.com/shared"
	synID := store.URLHashID(sharedURL)

	// Numeric record has float32-imprecise timestamp, no selection, no html.
	writeFile(t, filepath.Join(from, "_data", "555.json"), `{
  "Bookmark": {
    "bookmark_id": 555,
    "Title": "",
    "URL": "https://example.com/shared",
    "Time": 1700000000
  },
  "ContainingFolder": "Archive"
}`)
	// Synthetic record has CSV selection, title, exact timestamp, folder, highlight, and HTML.
	writeFile(t, filepath.Join(from, "_data", synID+".json"), `{
  "BookmarkExportMeta": {
    "URL": "https://example.com/shared",
    "Title": "CSV Recovered Title",
    "Selection": "CSV selection text",
    "Folder": "Favorites",
    "Timestamp": "1700000123",
    "Hash": "`+synID+`"
  }
}`)
	writeFile(t, filepath.Join(from, "_data", synID+".highlights.json"), `[
  {
    "highlight_id": 77,
    "bookmark_id": 0,
    "Text": "From synthetic",
    "Time": 1700000200,
    "Position": 0
  }
]`)
	writeFile(t, filepath.Join(from, "_mirror", synID+".html"), "<p>from synthetic</p>")

	var logBuf bytes.Buffer
	rep, err := migrateV1(options{FromDir: from, ToDir: to, LogOut: &logBuf})
	if err != nil {
		t.Fatalf("migrateV1 failed: %v", err)
	}
	if rep.Merged != 1 || rep.MetadataWritten != 1 || rep.HTMLWritten != 1 {
		t.Fatalf("unexpected dedupe report: %+v", rep)
	}
	if !strings.Contains(logBuf.String(), synID) || !strings.Contains(logBuf.String(), "555") {
		t.Fatalf("expected merge log message, got %q", logBuf.String())
	}

	st := store.New(to)
	if _, err := os.Stat(filepath.Join(st.BookmarksDir(), synID+".json")); !os.IsNotExist(err) {
		t.Fatalf("expected no synthetic json file, stat err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(st.BookmarksDir(), synID+".html")); !os.IsNotExist(err) {
		t.Fatalf("expected no synthetic html file, stat err=%v", err)
	}

	b, err := st.ReadMetadata("555")
	if err != nil {
		t.Fatal(err)
	}
	if b.Title != "CSV Recovered Title" {
		t.Fatalf("expected merged Title, got %q", b.Title)
	}
	if b.Selection != "CSV selection text" {
		t.Fatalf("expected merged Selection, got %q", b.Selection)
	}
	if b.SavedAt != 1700000123 {
		t.Fatalf("expected exact CSV SavedAt 1700000123, got %d", b.SavedAt)
	}
	wantFolders := []store.Folder{{Title: "Archive"}, {Title: "Favorites"}}
	if !reflect.DeepEqual(b.Folders, wantFolders) {
		t.Fatalf("expected folders %+v, got %+v", wantFolders, b.Folders)
	}
	if len(b.Highlights) != 1 || b.Highlights[0].ID != 77 {
		t.Fatalf("expected merged highlights, got %+v", b.Highlights)
	}
	html, ok, err := st.ReadHTML("555")
	if err != nil || !ok || string(html) != "<p>from synthetic</p>" {
		t.Fatalf("expected merged HTML, got ok=%v err=%v html=%q", ok, err, string(html))
	}
}

func TestMigrateV1OrphanWarnings(t *testing.T) {
	from := t.TempDir()
	to := t.TempDir()

	writeFile(t, filepath.Join(from, "_data", "1.json"), `{
  "Bookmark": {
    "bookmark_id": 1,
    "URL": "https://example.com/1"
  }
}`)
	writeFile(t, filepath.Join(from, "_data", "orphan-hl.highlights.json"), `[]`)
	writeFile(t, filepath.Join(from, "_mirror", "orphan-html.html"), "<p>orphan</p>")

	var logBuf bytes.Buffer
	rep, err := migrateV1(options{FromDir: from, ToDir: to, LogOut: &logBuf})
	if err != nil {
		t.Fatalf("migrateV1 failed: %v", err)
	}
	if rep.Warnings != 2 {
		t.Fatalf("expected 2 warnings, got %d (log=%q)", rep.Warnings, logBuf.String())
	}
	logStr := logBuf.String()
	hlIdx := strings.Index(logStr, "orphan-hl.highlights.json")
	htmlIdx := strings.Index(logStr, "orphan-html.html")
	if hlIdx < 0 || htmlIdx < 0 {
		t.Fatalf("expected both orphans in log, got %q", logStr)
	}
	if hlIdx > htmlIdx {
		t.Fatalf("expected deterministic sorted warning order, got %q", logStr)
	}
}

func TestMigrateV1CorruptAndNullJSON(t *testing.T) {
	tests := []struct {
		name    string
		content string
	}{
		{name: "corrupt", content: "{not valid json"},
		{name: "null", content: "null"},
		{name: "empty", content: "   \n"},
		{name: "empty-object", content: "{}"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			from := t.TempDir()
			to := t.TempDir()
			badPath := filepath.Join(from, "_data", "bad.json")
			writeFile(t, badPath, tc.content)

			_, err := migrateV1(options{FromDir: from, ToDir: to})
			if err == nil {
				t.Fatalf("expected error for %s JSON, got nil", tc.name)
			}
			if !strings.Contains(err.Error(), badPath) {
				t.Fatalf("expected error to name %s, got %v", badPath, err)
			}
		})
	}
}

func TestMigrateV1MissingDataDir(t *testing.T) {
	from := t.TempDir()
	to := t.TempDir()

	_, err := migrateV1(options{FromDir: from, ToDir: to})
	if err == nil {
		t.Fatal("expected error when _data/ does not exist")
	}
}
