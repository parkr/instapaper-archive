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
    "Title": "Old v1 Title",
    "URL": "https://example.com/42",
    "Time": 1700000000
  },
  "BookmarkExportMeta": {
    "URL": "https://example.com/42",
    "Selection": "v1 selection",
    "Timestamp": "1700000042"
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
	if got.Title != "Existing Title" || got.Selection != "" {
		t.Fatalf("expected destination metadata to be preserved, got %+v", got)
	}
	gotHTML, ok, err := st.ReadHTML("42")
	if err != nil || !ok || string(gotHTML) != "<p>existing html</p>" {
		t.Fatalf("expected destination HTML to be preserved, got ok=%v err=%v html=%q", ok, err, string(gotHTML))
	}

	// Overwrite: true merges metadata (keeping existing non-empty fields) and replaces HTML.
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
	if got.Title != "Existing Title" {
		t.Fatalf("expected existing Title to be preserved on overwrite merge, got %q", got.Title)
	}
	if got.Selection != "v1 selection" {
		t.Fatalf("expected empty Selection to be filled from v1, got %q", got.Selection)
	}
	if got.SavedAt != 1700000042 {
		t.Fatalf("expected exact CSV SavedAt 1700000042 within 300s, got %d", got.SavedAt)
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
	wantFolders := []store.Folder{{Title: "Favorites"}, {Title: "Archive", Slug: "archive"}}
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

func TestMigrateV1FolderNormalization(t *testing.T) {
	from := t.TempDir()
	to := t.TempDir()

	// API-only starred record -> Starred: true, empty Folders.
	writeFile(t, filepath.Join(from, "_data", "1.json"), `{
  "Bookmark": {
    "bookmark_id": 1,
    "URL": "https://example.com/1",
    "Starred": "1"
  },
  "ContainingFolder": "starred"
}`)
	// API-only "unread" -> {Title: "Unread", Slug: "unread"}.
	writeFile(t, filepath.Join(from, "_data", "2.json"), `{
  "Bookmark": {
    "bookmark_id": 2,
    "URL": "https://example.com/2"
  },
  "ContainingFolder": "unread"
}`)
	// API-only custom slug "reading-list" -> {Slug: "reading-list"} (empty Title).
	writeFile(t, filepath.Join(from, "_data", "3.json"), `{
  "Bookmark": {
    "bookmark_id": 3,
    "URL": "https://example.com/3"
  },
  "ContainingFolder": "reading-list"
}`)
	// API-only "archive" -> {Title: "Archive", Slug: "archive"}.
	writeFile(t, filepath.Join(from, "_data", "4.json"), `{
  "Bookmark": {
    "bookmark_id": 4,
    "URL": "https://example.com/4"
  },
  "ContainingFolder": "archive"
}`)
	// CSV record with trimmed/mixed-case "Starred" pseudo-folder -> Starred: true, empty Folders.
	writeFile(t, filepath.Join(from, "_data", "5.json"), `{
  "BookmarkExportMeta": {
    "URL": "https://example.com/5",
    "Folder": "  Starred  "
  },
  "ContainingFolder": "STARRED"
}`)
	// CSV record with case-insensitive builtin folder names.
	writeFile(t, filepath.Join(from, "_data", "6.json"), `{
  "BookmarkExportMeta": {
    "URL": "https://example.com/6",
    "Folder": "UNREAD"
  },
  "ContainingFolder": "Archive"
}`)

	if _, err := migrateV1(options{FromDir: from, ToDir: to}); err != nil {
		t.Fatalf("migrateV1 failed: %v", err)
	}

	st := store.New(to)

	b1, err := st.ReadMetadata("1")
	if err != nil {
		t.Fatal(err)
	}
	if !b1.Starred || len(b1.Folders) != 0 {
		t.Fatalf("record 1: expected Starred=true and empty Folders, got Starred=%v Folders=%+v", b1.Starred, b1.Folders)
	}

	b2, err := st.ReadMetadata("2")
	if err != nil {
		t.Fatal(err)
	}
	want2 := []store.Folder{{Title: "Unread", Slug: "unread"}}
	if !reflect.DeepEqual(b2.Folders, want2) {
		t.Fatalf("record 2: expected Folders=%+v, got %+v", want2, b2.Folders)
	}

	b3, err := st.ReadMetadata("3")
	if err != nil {
		t.Fatal(err)
	}
	want3 := []store.Folder{{Slug: "reading-list"}}
	if !reflect.DeepEqual(b3.Folders, want3) {
		t.Fatalf("record 3: expected Folders=%+v, got %+v", want3, b3.Folders)
	}

	b4, err := st.ReadMetadata("4")
	if err != nil {
		t.Fatal(err)
	}
	want4 := []store.Folder{{Title: "Archive", Slug: "archive"}}
	if !reflect.DeepEqual(b4.Folders, want4) {
		t.Fatalf("record 4: expected Folders=%+v, got %+v", want4, b4.Folders)
	}

	b5, err := st.ReadMetadata(store.URLHashID("https://example.com/5"))
	if err != nil {
		t.Fatal(err)
	}
	if !b5.Starred || len(b5.Folders) != 0 {
		t.Fatalf("record 5: expected Starred=true and empty Folders, got Starred=%v Folders=%+v", b5.Starred, b5.Folders)
	}

	b6, err := st.ReadMetadata(store.URLHashID("https://example.com/6"))
	if err != nil {
		t.Fatal(err)
	}
	want6 := []store.Folder{{Title: "Archive", Slug: "archive"}, {Title: "Unread", Slug: "unread"}}
	if !reflect.DeepEqual(b6.Folders, want6) {
		t.Fatalf("record 6: expected Folders=%+v, got %+v", want6, b6.Folders)
	}
}

func TestMigrateV1DeduplicatesSyntheticAgainstDestination(t *testing.T) {
	sharedURL := "https://example.com/already-in-dest"
	synID := store.URLHashID(sharedURL)

	cases := []struct {
		name      string
		dryRun    bool
		overwrite bool
	}{
		{name: "normal", dryRun: false, overwrite: false},
		{name: "dry-run", dryRun: true, overwrite: false},
		{name: "overwrite", dryRun: false, overwrite: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			from := t.TempDir()
			to := t.TempDir()

			st := store.New(to)
			destBM := store.Bookmark{
				ID:         "9",
				BookmarkID: 9,
				URL:        sharedURL,
				Title:      "Fetched Title",
				SavedAt:    1700000000,
				Folders:    []store.Folder{{Title: "Tech", Slug: "tech"}},
			}
			if _, err := st.WriteMetadata(destBM); err != nil {
				t.Fatal(err)
			}

			writeFile(t, filepath.Join(from, "_data", synID+".json"), `{
  "BookmarkExportMeta": {
    "URL": "`+sharedURL+`",
    "Title": "CSV Title",
    "Selection": "v1 selection excerpt",
    "Folder": "Favorites",
    "Timestamp": "1700000042",
    "Hash": "`+synID+`"
  }
}`)
			writeFile(t, filepath.Join(from, "_mirror", synID+".html"), "<p>v1 html</p>")

			var logBuf bytes.Buffer
			rep, err := migrateV1(options{
				FromDir:   from,
				ToDir:     to,
				DryRun:    tc.dryRun,
				Overwrite: tc.overwrite,
				LogOut:    &logBuf,
			})
			if err != nil {
				t.Fatalf("migrateV1 failed: %v", err)
			}
			if rep.Merged != 1 || rep.Conflicts != 0 || rep.MetadataWritten != 1 || rep.HTMLWritten != 1 {
				t.Fatalf("unexpected report: %+v", rep)
			}
			if !strings.Contains(logBuf.String(), synID) || !strings.Contains(logBuf.String(), "9") {
				t.Fatalf("expected merge log to mention %s and 9, got %q", synID, logBuf.String())
			}

			if _, err := os.Stat(filepath.Join(st.BookmarksDir(), synID+".json")); !os.IsNotExist(err) {
				t.Fatalf("expected no synthetic json file, stat err=%v", err)
			}
			if _, err := os.Stat(filepath.Join(st.BookmarksDir(), synID+".html")); !os.IsNotExist(err) {
				t.Fatalf("expected no synthetic html file, stat err=%v", err)
			}

			got, err := st.ReadMetadata("9")
			if err != nil {
				t.Fatal(err)
			}
			if tc.dryRun {
				if got.Selection != "" {
					t.Fatalf("dry-run modified 9.json Selection to %q", got.Selection)
				}
				if ok, _ := st.HasHTML("9"); ok {
					t.Fatalf("dry-run unexpectedly created 9.html")
				}
				return
			}

			if got.Title != "Fetched Title" {
				t.Fatalf("expected existing Title preserved, got %q", got.Title)
			}
			if got.Selection != "v1 selection excerpt" {
				t.Fatalf("expected 9.json to receive v1 Selection, got %q", got.Selection)
			}
			if got.SavedAt != 1700000042 {
				t.Fatalf("expected exact CSV SavedAt 1700000042, got %d", got.SavedAt)
			}
			wantFolders := []store.Folder{{Title: "Favorites"}, {Title: "Tech", Slug: "tech"}}
			if !reflect.DeepEqual(got.Folders, wantFolders) {
				t.Fatalf("expected folders %+v, got %+v", wantFolders, got.Folders)
			}
			html, ok, err := st.ReadHTML("9")
			if err != nil || !ok || string(html) != "<p>v1 html</p>" {
				t.Fatalf("expected HTML routed to 9.html, got ok=%v err=%v html=%q", ok, err, string(html))
			}

			// Re-run should be idempotent.
			rep2, err := migrateV1(options{
				FromDir:   from,
				ToDir:     to,
				DryRun:    false,
				Overwrite: tc.overwrite,
			})
			if err != nil {
				t.Fatalf("second migrateV1 failed: %v", err)
			}
			if rep2.Merged != 1 || rep2.MetadataWritten != 0 || rep2.MetadataUnchanged != 1 || rep2.HTMLWritten != 0 || rep2.HTMLUnchanged != 1 || rep2.Conflicts != 0 {
				t.Fatalf("expected idempotent second run, got %+v", rep2)
			}
		})
	}
}

func TestMigrateV1OverwriteMergesPreservingFetchedData(t *testing.T) {
	from := t.TempDir()
	to := t.TempDir()

	writeFile(t, filepath.Join(from, "_data", "77.json"), `{
  "Bookmark": {
    "bookmark_id": 77,
    "Title": "Original v1 Title",
    "Description": "v1 description",
    "URL": "https://example.com/77",
    "Time": 1700000000,
    "Hash": "v1hash",
    "private_source": "v1-src"
  },
  "BookmarkExportMeta": {
    "URL": "https://example.com/77",
    "Selection": "v1 selection",
    "Folder": "Tech",
    "Timestamp": "1700000042"
  }
}`)
	writeFile(t, filepath.Join(from, "_data", "77.highlights.json"), `[
  {
    "highlight_id": 10,
    "bookmark_id": 77,
    "Text": "v1 highlight",
    "Note": "v1 note",
    "Time": 1700000100,
    "Position": 0
  },
  {
    "highlight_id": 0,
    "bookmark_id": 77,
    "Text": "unnumbered quote",
    "Note": "same note",
    "Time": 1700000110,
    "Position": 1
  }
]`)

	// Step 1: initial migration.
	if _, err := migrateV1(options{FromDir: from, ToDir: to}); err != nil {
		t.Fatalf("initial migrateV1 failed: %v", err)
	}

	// Step 2: simulate a subsequent v2 fetch updating fields, adding a highlight, and attaching a folder slug.
	st := store.New(to)
	fetched, err := st.ReadMetadata("77")
	if err != nil {
		t.Fatal(err)
	}
	fetched.Title = "Updated Fetched Title"
	fetched.Selection = "" // empty so v1 selection is preserved/backfilled
	fetched.Progress = 0.75
	fetched.ProgressTimestamp = 1700005000
	fetched.Starred = true
	fetched.Folders = append(fetched.Folders, store.Folder{Title: "Tech", Slug: "tech"})
	fetched.Highlights = []store.Highlight{
		{ID: 10, Text: "v1 highlight (edited)", Note: "edited note", Time: 1700000100, Position: 0},
		{ID: 0, Text: "unnumbered quote", Note: "same note", Time: 1700009999, Position: 1},
		{ID: 20, Text: "newly fetched highlight", Note: "fresh", Time: 1700006000, Position: 2},
	}
	if _, err := st.WriteMetadata(fetched); err != nil {
		t.Fatal(err)
	}

	// Step 3: re-run migrate with -overwrite; fetched data must be preserved and v1 fields intact.
	rep, err := migrateV1(options{FromDir: from, ToDir: to, Overwrite: true})
	if err != nil {
		t.Fatalf("overwrite migrateV1 failed: %v", err)
	}
	if rep.Conflicts != 0 || rep.MetadataWritten != 1 {
		t.Fatalf("expected 0 conflicts and 1 merged write, got %+v", rep)
	}

	got, err := st.ReadMetadata("77")
	if err != nil {
		t.Fatal(err)
	}
	if got.Title != "Updated Fetched Title" {
		t.Fatalf("expected fetched Title preserved, got %q", got.Title)
	}
	if got.Description != "v1 description" || got.Selection != "v1 selection" || got.Hash != "v1hash" || got.PrivateSource != "v1-src" {
		t.Fatalf("expected v1 fields preserved/filled, got %+v", got)
	}
	if !got.Starred || got.Progress != 0.75 || got.ProgressTimestamp != 1700005000 {
		t.Fatalf("expected fetched Starred/Progress preserved, got %+v", got)
	}
	wantFolders := []store.Folder{{Title: "Tech", Slug: "tech"}}
	if !reflect.DeepEqual(got.Folders, wantFolders) {
		t.Fatalf("expected fetched folder slug preserved, got %+v", got.Folders)
	}
	wantHighlights := []store.Highlight{
		{ID: 10, Text: "v1 highlight (edited)", Note: "edited note", Time: 1700000100, Position: 0},
		{ID: 0, Text: "unnumbered quote", Note: "same note", Time: 1700009999, Position: 1},
		{ID: 20, Text: "newly fetched highlight", Note: "fresh", Time: 1700006000, Position: 2},
	}
	if !reflect.DeepEqual(got.Highlights, wantHighlights) {
		t.Fatalf("expected fetched highlights preserved and deduped:\ngot:  %+v\nwant: %+v", got.Highlights, wantHighlights)
	}
}

func TestMigrateV1TwoSyntheticRecordsTargetingSameDestinationID(t *testing.T) {
	sharedURL := "https://example.com/multi-syn"
	from := t.TempDir()
	to := t.TempDir()

	st := store.New(to)
	if _, err := st.WriteMetadata(store.Bookmark{
		ID:         "12",
		BookmarkID: 12,
		URL:        sharedURL,
		Title:      "Dest Title",
		SavedAt:    1700000000,
	}); err != nil {
		t.Fatal(err)
	}

	writeFile(t, filepath.Join(from, "_data", "syn-a.json"), `{
  "BookmarkExportMeta": {
    "URL": "`+sharedURL+`",
    "Selection": "first selection",
    "Folder": "Folder A"
  }
}`)
	writeFile(t, filepath.Join(from, "_data", "syn-b.json"), `{
  "Bookmark": {
    "URL": "`+sharedURL+`",
    "Description": "second description"
  },
  "BookmarkExportMeta": {
    "URL": "`+sharedURL+`",
    "Folder": "Folder B"
  }
}`)
	writeFile(t, filepath.Join(from, "_mirror", "syn-b.html"), "<p>from syn-b</p>")

	rep, err := migrateV1(options{FromDir: from, ToDir: to})
	if err != nil {
		t.Fatalf("migrateV1 failed: %v", err)
	}
	if rep.Merged != 2 || rep.MetadataWritten != 1 || rep.HTMLWritten != 1 || rep.Conflicts != 0 {
		t.Fatalf("unexpected report: %+v", rep)
	}

	got, err := st.ReadMetadata("12")
	if err != nil {
		t.Fatal(err)
	}
	if got.Title != "Dest Title" || got.Selection != "first selection" || got.Description != "second description" {
		t.Fatalf("unexpected merged bookmark: %+v", got)
	}
	wantFolders := []store.Folder{{Title: "Folder A"}, {Title: "Folder B"}}
	if !reflect.DeepEqual(got.Folders, wantFolders) {
		t.Fatalf("expected folders %+v, got %+v", wantFolders, got.Folders)
	}
	html, ok, err := st.ReadHTML("12")
	if err != nil || !ok || string(html) != "<p>from syn-b</p>" {
		t.Fatalf("expected html from syn-b, got ok=%v err=%v html=%q", ok, err, string(html))
	}
	for _, bad := range []string{"syn-a.json", "syn-b.json", "syn-b.html"} {
		if _, err := os.Stat(filepath.Join(st.BookmarksDir(), bad)); !os.IsNotExist(err) {
			t.Fatalf("expected %s not to be written, stat err=%v", bad, err)
		}
	}
}
