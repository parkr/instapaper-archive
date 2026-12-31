package store

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

func TestURLHashID(t *testing.T) {
	rawURL := "https://example.com/article?a=1&b=2"
	got := URLHashID(rawURL)
	if !strings.HasPrefix(got, "sha-") {
		t.Fatalf("URLHashID(%q) = %q, want sha- prefix", rawURL, got)
	}
	if len(got) != len("sha-")+10 {
		t.Fatalf("len(URLHashID(%q)) = %d, want %d", rawURL, len(got), len("sha-")+10)
	}
	sum := sha256.Sum256([]byte(rawURL))
	want := "sha-" + hex.EncodeToString(sum[:])[:10]
	if got != want {
		t.Fatalf("URLHashID(%q) = %q, want %q", rawURL, got, want)
	}
	if URLHashID(rawURL) != got {
		t.Fatalf("URLHashID is not stable across calls")
	}
	if URLHashID("https://example.com/other") == got {
		t.Fatalf("URLHashID unexpectedly collided for distinct URLs")
	}
}

func TestValidateID(t *testing.T) {
	valid := []string{
		"12345",
		"sha-a1b2c3d4e5",
		"bookmark-1_v2.test",
	}
	for _, id := range valid {
		if err := ValidateID(id); err != nil {
			t.Errorf("ValidateID(%q) returned unexpected error: %v", id, err)
		}
	}

	invalid := []string{
		"",
		".",
		"..",
		".x",
		".hidden",
		"../evil",
		"a/b",
		`a\b`,
		"abc\ndef",
		"abc\x00def",
		"abc\tdef",
		"abc\x7fdef",
	}
	for _, id := range invalid {
		if err := ValidateID(id); err == nil {
			t.Errorf("ValidateID(%q) = nil, want error", id)
		}
	}
}

func TestNormalizedAndMarshalBookmark(t *testing.T) {
	origFoldersA := []Folder{
		{Title: " Tech ", Slug: "tech"},
		{Title: "   ", Slug: "  "},
		{Title: "Read Later", Slug: ""},
		{Title: "tech", Slug: ""},
		{Title: "Science", Slug: "science"},
		{Title: "", Slug: "TECH"},
	}
	origHighlightsA := []Highlight{
		{ID: 2, Text: "second", Position: 20, Time: 200},
		{ID: 1, Text: "first-b", Position: 10, Time: 100},
		{ID: 1, Text: "first-a", Position: 10, Time: 100},
		{ID: 3, Text: "earliest-id", Position: 10, Time: 300},
		{ID: 0, Text: "zero-id", Position: 10, Time: 400},
	}

	origFoldersASnapshot := append([]Folder(nil), origFoldersA...)
	origHighlightsASnapshot := append([]Highlight(nil), origHighlightsA...)

	bA := Bookmark{
		SchemaVersion: 999,
		ID:            "42",
		BookmarkID:    42,
		URL:           "https://example.com/?a=1&b=2",
		Title:         "A < B & C > D",
		SavedAt:       1700000000,
		Folders:       origFoldersA,
		Highlights:    origHighlightsA,
	}

	bB := Bookmark{
		ID:         "42",
		BookmarkID: 42,
		URL:        "https://example.com/?a=1&b=2",
		Title:      "A < B & C > D",
		SavedAt:    1700000000,
		Folders: []Folder{
			{Title: "Science", Slug: "science"},
			{Title: "", Slug: "TECH"},
			{Title: "tech"},
			{Title: "Read Later"},
			{Title: "Tech", Slug: "tech"},
		},
		Highlights: []Highlight{
			{ID: 0, Text: "zero-id", Position: 10, Time: 400},
			{ID: 3, Text: "earliest-id", Position: 10, Time: 300},
			{ID: 1, Text: "first-a", Position: 10, Time: 100},
			{ID: 1, Text: "first-b", Position: 10, Time: 100},
			{ID: 2, Text: "second", Position: 20, Time: 200},
		},
	}

	normA := bA.Normalized()
	if normA.SchemaVersion != CurrentSchemaVersion {
		t.Fatalf("SchemaVersion = %d, want %d", normA.SchemaVersion, CurrentSchemaVersion)
	}
	wantRFC := time.Unix(1700000000, 0).UTC().Format(time.RFC3339)
	if normA.SavedAtRFC3339 != wantRFC {
		t.Fatalf("SavedAtRFC3339 = %q, want %q", normA.SavedAtRFC3339, wantRFC)
	}

	// Verify caller slices were not mutated.
	if !reflect.DeepEqual(bA.Folders, origFoldersASnapshot) {
		t.Fatalf("caller Folders slice mutated: got %+v, want %+v", bA.Folders, origFoldersASnapshot)
	}
	if !reflect.DeepEqual(bA.Highlights, origHighlightsASnapshot) {
		t.Fatalf("caller Highlights slice mutated: got %+v, want %+v", bA.Highlights, origHighlightsASnapshot)
	}

	dataA, err := MarshalBookmark(bA)
	if err != nil {
		t.Fatalf("MarshalBookmark(bA) error: %v", err)
	}
	dataB, err := MarshalBookmark(bB)
	if err != nil {
		t.Fatalf("MarshalBookmark(bB) error: %v", err)
	}
	if !bytes.Equal(dataA, dataB) {
		t.Fatalf("marshaled output differs:\n--- A ---\n%s\n--- B ---\n%s", dataA, dataB)
	}
	if !bytes.HasSuffix(dataA, []byte("\n")) {
		t.Fatalf("marshaled output does not end with newline")
	}
	out := string(dataA)
	if !strings.Contains(out, `"url": "https://example.com/?a=1&b=2"`) {
		t.Fatalf("expected unescaped '&' in JSON:\n%s", out)
	}
	if !strings.Contains(out, `"title": "A < B & C > D"`) {
		t.Fatalf("expected unescaped '<', '&', '>' in JSON:\n%s", out)
	}

	// Verify SavedAtRFC3339 cleared when SavedAt <= 0.
	cleared := Bookmark{ID: "1", URL: "https://example.com", SavedAt: 0, SavedAtRFC3339: "2020-01-01T00:00:00Z"}.Normalized()
	if cleared.SavedAtRFC3339 != "" {
		t.Fatalf("SavedAtRFC3339 = %q, want empty when SavedAt <= 0", cleared.SavedAtRFC3339)
	}
	clearedNeg := Bookmark{ID: "1", URL: "https://example.com", SavedAt: -10, SavedAtRFC3339: "2020-01-01T00:00:00Z"}.Normalized()
	if clearedNeg.SavedAtRFC3339 != "" {
		t.Fatalf("SavedAtRFC3339 = %q, want empty when SavedAt < 0", clearedNeg.SavedAtRFC3339)
	}

	// Verify deduped folder merge.
	wantFolders := []Folder{
		{Title: "Read Later"},
		{Title: "Tech", Slug: "TECH"},
		{Title: "Science", Slug: "science"},
	}
	if !reflect.DeepEqual(normA.Folders, wantFolders) {
		t.Fatalf("Normalized Folders = %+v, want %+v", normA.Folders, wantFolders)
	}
}

func TestWriteStatusString(t *testing.T) {
	if StatusWritten.String() != "written" {
		t.Fatalf("StatusWritten.String() = %q", StatusWritten.String())
	}
	if StatusUnchanged.String() != "unchanged" {
		t.Fatalf("StatusUnchanged.String() = %q", StatusUnchanged.String())
	}
	if StatusConflict.String() != "conflict" {
		t.Fatalf("StatusConflict.String() = %q", StatusConflict.String())
	}
	if got := WriteStatus(99).String(); got != "WriteStatus(99)" {
		t.Fatalf("WriteStatus(99).String() = %q", got)
	}
}

func TestWriteMetadataIdempotency(t *testing.T) {
	s := New(t.TempDir())
	if s.Dir() == "" {
		t.Fatalf("Dir() returned empty string")
	}

	b := Bookmark{
		ID:      "100",
		URL:     "https://example.com/100",
		Title:   "Initial",
		SavedAt: 1700000000,
	}

	st, err := s.WriteMetadata(b)
	if err != nil {
		t.Fatalf("first WriteMetadata error: %v", err)
	}
	if st != StatusWritten {
		t.Fatalf("first WriteMetadata status = %v, want %v", st, StatusWritten)
	}

	metaPath, err := s.MetadataPath(b.ID)
	if err != nil {
		t.Fatalf("MetadataPath error: %v", err)
	}
	past := time.Now().Add(-10 * time.Second).Truncate(time.Second)
	if err := os.Chtimes(metaPath, past, past); err != nil {
		t.Fatalf("os.Chtimes error: %v", err)
	}

	st, err = s.WriteMetadata(b)
	if err != nil {
		t.Fatalf("second WriteMetadata error: %v", err)
	}
	if st != StatusUnchanged {
		t.Fatalf("second WriteMetadata status = %v, want %v", st, StatusUnchanged)
	}
	info, err := os.Stat(metaPath)
	if err != nil {
		t.Fatalf("os.Stat error: %v", err)
	}
	if !info.ModTime().Equal(past) {
		t.Fatalf("mtime changed on unchanged write: got %v, want %v", info.ModTime(), past)
	}

	b.Title = "Updated"
	st, err = s.WriteMetadata(b)
	if err != nil {
		t.Fatalf("third WriteMetadata error: %v", err)
	}
	if st != StatusWritten {
		t.Fatalf("third WriteMetadata status = %v, want %v", st, StatusWritten)
	}
	got, err := s.ReadMetadata(b.ID)
	if err != nil {
		t.Fatalf("ReadMetadata error: %v", err)
	}
	if got.Title != "Updated" {
		t.Fatalf("ReadMetadata Title = %q, want %q", got.Title, "Updated")
	}

	assertNoTempFiles(t, s.BookmarksDir())
}

func TestWriteMetadataPreserveExisting(t *testing.T) {
	s := New(t.TempDir())
	b1 := Bookmark{ID: "200", URL: "https://example.com/200", Title: "One"}
	b2 := Bookmark{ID: "200", URL: "https://example.com/200", Title: "Two"}

	if st, err := s.WriteMetadataPreserveExisting(b1, false); err != nil || st != StatusWritten {
		t.Fatalf("missing write = (%v, %v), want (written, nil)", st, err)
	}
	if st, err := s.WriteMetadataPreserveExisting(b1, false); err != nil || st != StatusUnchanged {
		t.Fatalf("identical write = (%v, %v), want (unchanged, nil)", st, err)
	}
	if st, err := s.WriteMetadataPreserveExisting(b2, false); err != nil || st != StatusConflict {
		t.Fatalf("conflict write = (%v, %v), want (conflict, nil)", st, err)
	}
	got, err := s.ReadMetadata("200")
	if err != nil {
		t.Fatalf("ReadMetadata error: %v", err)
	}
	if got.Title != "One" {
		t.Fatalf("existing metadata was clobbered: got %q, want %q", got.Title, "One")
	}
	if st, err := s.WriteMetadataPreserveExisting(b2, true); err != nil || st != StatusWritten {
		t.Fatalf("overwrite write = (%v, %v), want (written, nil)", st, err)
	}
	got, err = s.ReadMetadata("200")
	if err != nil {
		t.Fatalf("ReadMetadata error: %v", err)
	}
	if got.Title != "Two" {
		t.Fatalf("overwrite did not update metadata: got %q, want %q", got.Title, "Two")
	}
	assertNoTempFiles(t, s.BookmarksDir())
}

func TestWriteHTMLOnceAndPreserveExisting(t *testing.T) {
	s := New(t.TempDir())

	// Empty HTML is skipped.
	if st, err := s.WriteHTMLOnce("300", nil); err != nil || st != StatusUnchanged {
		t.Fatalf("WriteHTMLOnce(nil) = (%v, %v), want (unchanged, nil)", st, err)
	}
	if st, err := s.WriteHTMLPreserveExisting("300", []byte{}, false); err != nil || st != StatusUnchanged {
		t.Fatalf("WriteHTMLPreserveExisting(empty) = (%v, %v), want (unchanged, nil)", st, err)
	}
	has, err := s.HasHTML("300")
	if err != nil || has {
		t.Fatalf("HasHTML(300) = (%v, %v), want (false, nil)", has, err)
	}
	data, ok, err := s.ReadHTML("300")
	if err != nil || ok || data != nil {
		t.Fatalf("ReadHTML(300) = (%v, %v, %v), want (nil, false, nil)", data, ok, err)
	}

	// WriteHTMLOnce writes when missing and preserves existing even with different content.
	html1 := []byte("<html>one</html>")
	html2 := []byte("<html>two</html>")
	if st, err := s.WriteHTMLOnce("300", html1); err != nil || st != StatusWritten {
		t.Fatalf("WriteHTMLOnce first = (%v, %v), want (written, nil)", st, err)
	}
	if st, err := s.WriteHTMLOnce("300", html2); err != nil || st != StatusUnchanged {
		t.Fatalf("WriteHTMLOnce second = (%v, %v), want (unchanged, nil)", st, err)
	}
	has, err = s.HasHTML("300")
	if err != nil || !has {
		t.Fatalf("HasHTML(300) = (%v, %v), want (true, nil)", has, err)
	}
	data, ok, err = s.ReadHTML("300")
	if err != nil || !ok || !bytes.Equal(data, html1) {
		t.Fatalf("ReadHTML(300) = (%q, %v, %v), want (%q, true, nil)", data, ok, err, html1)
	}

	// WriteHTMLPreserveExisting behavior.
	if st, err := s.WriteHTMLPreserveExisting("301", html1, false); err != nil || st != StatusWritten {
		t.Fatalf("missing html write = (%v, %v), want (written, nil)", st, err)
	}
	if st, err := s.WriteHTMLPreserveExisting("301", html1, false); err != nil || st != StatusUnchanged {
		t.Fatalf("identical html write = (%v, %v), want (unchanged, nil)", st, err)
	}
	if st, err := s.WriteHTMLPreserveExisting("301", html2, false); err != nil || st != StatusConflict {
		t.Fatalf("conflict html write = (%v, %v), want (conflict, nil)", st, err)
	}
	data, ok, err = s.ReadHTML("301")
	if err != nil || !ok || !bytes.Equal(data, html1) {
		t.Fatalf("existing html was clobbered: got (%q, %v, %v), want (%q, true, nil)", data, ok, err, html1)
	}
	if st, err := s.WriteHTMLPreserveExisting("301", html2, true); err != nil || st != StatusWritten {
		t.Fatalf("overwrite html write = (%v, %v), want (written, nil)", st, err)
	}
	data, ok, err = s.ReadHTML("301")
	if err != nil || !ok || !bytes.Equal(data, html2) {
		t.Fatalf("overwrite html did not update: got (%q, %v, %v), want (%q, true, nil)", data, ok, err, html2)
	}

	assertNoTempFiles(t, s.BookmarksDir())
}

func TestWriteHTMLOncePropagatesENOTDIR(t *testing.T) {
	dir := t.TempDir()
	// Make bookmarks path a regular file instead of a directory.
	if err := os.WriteFile(filepath.Join(dir, "bookmarks"), []byte("not a dir"), 0644); err != nil {
		t.Fatalf("os.WriteFile error: %v", err)
	}
	s := New(dir)
	_, err := s.WriteHTMLOnce("400", []byte("<html>x</html>"))
	if err == nil {
		t.Fatalf("expected error when bookmarks is a regular file")
	}
	if !errors.Is(err, syscall.ENOTDIR) {
		t.Fatalf("got error %v, want ENOTDIR", err)
	}
}

func TestReadMetadataRejectsFutureSchemaVersion(t *testing.T) {
	s := New(t.TempDir())
	if err := s.Init(); err != nil {
		t.Fatalf("Init error: %v", err)
	}
	future := Bookmark{SchemaVersion: 99, ID: "999", URL: "https://example.com/999"}
	raw, err := json.Marshal(future)
	if err != nil {
		t.Fatalf("json.Marshal error: %v", err)
	}
	path, err := s.MetadataPath("999")
	if err != nil {
		t.Fatalf("MetadataPath error: %v", err)
	}
	if err := os.WriteFile(path, raw, 0644); err != nil {
		t.Fatalf("os.WriteFile error: %v", err)
	}
	if _, err := s.ReadMetadata("999"); err == nil {
		t.Fatalf("ReadMetadata accepted future schema_version 99")
	}
	if _, err := s.List(); err == nil {
		t.Fatalf("List accepted future schema_version 99")
	}
}

func TestListFilteringAndSorting(t *testing.T) {
	s := New(t.TempDir())

	// Missing bookmarks directory returns empty slice with no error.
	got, err := s.List()
	if err != nil {
		t.Fatalf("List on missing dir error: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("List on missing dir = %+v, want empty", got)
	}

	items := []Bookmark{
		{ID: "b", URL: "https://example.com/b", SavedAt: 200},
		{ID: "a", URL: "https://example.com/a", SavedAt: 200},
		{ID: "c", URL: "https://example.com/c", SavedAt: 100},
	}
	for _, b := range items {
		if _, err := s.WriteMetadata(b); err != nil {
			t.Fatalf("WriteMetadata(%s) error: %v", b.ID, err)
		}
	}

	// Add noise files/dirs that List must ignore.
	if err := os.Mkdir(filepath.Join(s.BookmarksDir(), "subdir.json"), 0755); err != nil {
		t.Fatalf("os.Mkdir error: %v", err)
	}
	if err := os.WriteFile(filepath.Join(s.BookmarksDir(), ".tmp-123.json"), []byte("bad"), 0644); err != nil {
		t.Fatalf("os.WriteFile dotfile error: %v", err)
	}
	if err := os.WriteFile(filepath.Join(s.BookmarksDir(), "a.html"), []byte("<html></html>"), 0644); err != nil {
		t.Fatalf("os.WriteFile html error: %v", err)
	}
	if err := os.WriteFile(filepath.Join(s.BookmarksDir(), "README.txt"), []byte("note"), 0644); err != nil {
		t.Fatalf("os.WriteFile txt error: %v", err)
	}

	got, err = s.List()
	if err != nil {
		t.Fatalf("List error: %v", err)
	}
	wantIDs := []string{"c", "a", "b"}
	if len(got) != len(wantIDs) {
		t.Fatalf("len(List()) = %d, want %d", len(got), len(wantIDs))
	}
	for i, wantID := range wantIDs {
		if got[i].ID != wantID {
			t.Fatalf("List()[%d].ID = %q, want %q", i, got[i].ID, wantID)
		}
	}
}

func TestURLIndex(t *testing.T) {
	s := New(t.TempDir())
	shaURL1 := "https://example.com/shared-1"
	shaURL2 := "https://example.com/shared-2"
	shaURL3 := "https://example.com/only-sha"

	shaID1 := URLHashID(shaURL1)
	shaID2 := URLHashID(shaURL2)
	shaID3 := URLHashID(shaURL3)

	// Insert in both orders (numeric earlier and numeric later) to verify order independence.
	records := []Bookmark{
		{ID: shaID1, BookmarkID: 0, URL: shaURL1, SavedAt: 10},
		{ID: "50", BookmarkID: 50, URL: shaURL1, SavedAt: 20},
		{ID: "60", BookmarkID: 60, URL: shaURL2, SavedAt: 10},
		{ID: shaID2, BookmarkID: 0, URL: shaURL2, SavedAt: 20},
		{ID: shaID3, BookmarkID: 0, URL: shaURL3, SavedAt: 10},
		{ID: "70", BookmarkID: 70, URL: "", SavedAt: 10},
		{ID: "120", BookmarkID: 120, URL: "https://example.com/tie", SavedAt: 10},
		{ID: "110", BookmarkID: 110, URL: "https://example.com/tie", SavedAt: 20},
	}
	for _, b := range records {
		if _, err := s.WriteMetadata(b); err != nil {
			t.Fatalf("WriteMetadata(%s) error: %v", b.ID, err)
		}
	}

	idx, err := s.URLIndex()
	if err != nil {
		t.Fatalf("URLIndex error: %v", err)
	}
	want := map[string]string{
		shaURL1:                   "50",
		shaURL2:                   "60",
		shaURL3:                   shaID3,
		"https://example.com/tie": "110",
	}
	if !reflect.DeepEqual(idx, want) {
		t.Fatalf("URLIndex() = %v, want %v", idx, want)
	}
}

func TestConcurrentWritesDistinctIDs(t *testing.T) {
	s := New(t.TempDir())
	if err := s.Init(); err != nil {
		t.Fatalf("Init error: %v", err)
	}

	const count = 32
	var wg sync.WaitGroup
	errs := make(chan error, count*2)

	for i := 0; i < count; i++ {
		i := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			id := fmt.Sprintf("item-%03d", i)
			b := Bookmark{
				ID:      id,
				URL:     fmt.Sprintf("https://example.com/%d", i),
				Title:   fmt.Sprintf("Title %d", i),
				SavedAt: int64(1700000000 + i),
			}
			if _, err := s.WriteMetadata(b); err != nil {
				errs <- err
				return
			}
			if _, err := s.WriteHTMLOnce(id, []byte(fmt.Sprintf("<html>%d</html>", i))); err != nil {
				errs <- err
				return
			}
		}()
	}

	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent write error: %v", err)
	}

	list, err := s.List()
	if err != nil {
		t.Fatalf("List error: %v", err)
	}
	if len(list) != count {
		t.Fatalf("len(List()) = %d, want %d", len(list), count)
	}
	assertNoTempFiles(t, s.BookmarksDir())
}

func TestWriteMetadataRefusesNewerSchema(t *testing.T) {
	s := New(t.TempDir())
	if err := s.Init(); err != nil {
		t.Fatalf("Init error: %v", err)
	}
	future := []byte(`{"schema_version":2,"id":"1","url":"https://example.com","new_field":"keep"}` + "\n")
	metaPath := filepath.Join(s.BookmarksDir(), "1.json")
	if err := os.WriteFile(metaPath, future, 0644); err != nil {
		t.Fatalf("os.WriteFile error: %v", err)
	}

	b := Bookmark{ID: "1", URL: "https://example.com", Title: "Downgrade"}

	if _, err := s.WriteMetadata(b); err == nil {
		t.Fatalf("WriteMetadata succeeded on newer schema_version, want error")
	}
	if _, err := s.WriteMetadataPreserveExisting(b, false); err == nil {
		t.Fatalf("WriteMetadataPreserveExisting(false) succeeded on newer schema_version, want error")
	}
	if _, err := s.WriteMetadataPreserveExisting(b, true); err == nil {
		t.Fatalf("WriteMetadataPreserveExisting(true) succeeded on newer schema_version, want error")
	}

	got, err := os.ReadFile(metaPath)
	if err != nil {
		t.Fatalf("os.ReadFile error: %v", err)
	}
	if !bytes.Equal(got, future) {
		t.Fatalf("newer-schema file was modified:\ngot:  %s\nwant: %s", got, future)
	}
}

func TestWriteMetadataRejectsLeadingDotID(t *testing.T) {
	s := New(t.TempDir())
	if _, err := s.WriteMetadata(Bookmark{ID: ".x", URL: "https://example.com"}); err == nil {
		t.Fatalf("WriteMetadata(.x) succeeded, want error")
	}
}

func TestZeroLengthHTMLTreatedAsMissing(t *testing.T) {
	s := New(t.TempDir())
	if err := s.Init(); err != nil {
		t.Fatalf("Init error: %v", err)
	}
	htmlPath := filepath.Join(s.BookmarksDir(), "3.html")
	if err := os.WriteFile(htmlPath, nil, 0644); err != nil {
		t.Fatalf("os.WriteFile empty error: %v", err)
	}

	has, err := s.HasHTML("3")
	if err != nil || has {
		t.Fatalf("HasHTML(3) on empty file = (%v, %v), want (false, nil)", has, err)
	}
	data, ok, err := s.ReadHTML("3")
	if err != nil || ok || data != nil {
		t.Fatalf("ReadHTML(3) on empty file = (%q, %v, %v), want (nil, false, nil)", data, ok, err)
	}

	content := []byte("<p>ok</p>")
	status, err := s.WriteHTMLOnce("3", content)
	if err != nil || status != StatusWritten {
		t.Fatalf("WriteHTMLOnce(3) on empty file = (%v, %v), want (%v, nil)", status, err, StatusWritten)
	}
	has, err = s.HasHTML("3")
	if err != nil || !has {
		t.Fatalf("HasHTML(3) after repair = (%v, %v), want (true, nil)", has, err)
	}
	data, ok, err = s.ReadHTML("3")
	if err != nil || !ok || !bytes.Equal(data, content) {
		t.Fatalf("ReadHTML(3) after repair = (%q, %v, %v), want (%q, true, nil)", data, ok, err, content)
	}
	status, err = s.WriteHTMLOnce("3", []byte("<p>replacement</p>"))
	if err != nil || status != StatusUnchanged {
		t.Fatalf("WriteHTMLOnce(3) second write = (%v, %v), want (%v, nil)", status, err, StatusUnchanged)
	}
}

func TestReadMetadataAndListValidateFilenameAndRecord(t *testing.T) {
	cases := []struct {
		name     string
		filename string
		id       string
		body     string
	}{
		{
			name:     "null_json",
			filename: "2.json",
			id:       "2",
			body:     "null",
		},
		{
			name:     "zero_schema_version",
			filename: "4.json",
			id:       "4",
			body:     `{"schema_version":0,"id":"4","url":"https://example.com"}`,
		},
		{
			name:     "traversal_id_mismatch",
			filename: "1 copy.json",
			id:       "1 copy",
			body:     `{"schema_version":1,"id":"../../x","url":"https://example.com"}`,
		},
		{
			name:     "conflicted_copy_id_mismatch",
			filename: "123 (conflicted copy).json",
			id:       "123 (conflicted copy)",
			body:     `{"schema_version":1,"id":"123","url":"https://example.com"}`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := New(t.TempDir())
			if err := s.Init(); err != nil {
				t.Fatalf("Init error: %v", err)
			}
			fullPath := filepath.Join(s.BookmarksDir(), tc.filename)
			if err := os.WriteFile(fullPath, []byte(tc.body), 0644); err != nil {
				t.Fatalf("os.WriteFile error: %v", err)
			}

			if _, err := s.ReadMetadata(tc.id); err == nil {
				t.Fatalf("ReadMetadata(%q) succeeded, want error", tc.id)
			} else if !strings.Contains(err.Error(), tc.filename) {
				t.Fatalf("ReadMetadata(%q) error %q does not name file %q", tc.id, err.Error(), tc.filename)
			}

			if _, err := s.List(); err == nil {
				t.Fatalf("List() succeeded with invalid file %q, want error", tc.filename)
			} else if !strings.Contains(err.Error(), tc.filename) {
				t.Fatalf("List() error %q does not name file %q", err.Error(), tc.filename)
			}
		})
	}
}

func assertNoTempFiles(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("os.ReadDir(%q) error: %v", dir, err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".tmp-") {
			t.Fatalf("leftover temp file found: %s", entry.Name())
		}
	}
}
