package render

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/parkr/instapaper-archive/v2/internal/store"
)

func TestHugoFlatLayout(t *testing.T) {
	outDir := t.TempDir()
	r := newHugo(Options{OutputDir: outDir})
	if err := r.Preflight(); err != nil {
		t.Fatalf("Preflight: %v", err)
	}

	savedAt := time.Date(2024, 7, 20, 14, 15, 16, 0, time.UTC).Unix()
	b := store.Bookmark{
		ID:          "99",
		BookmarkID:  99,
		URL:         "https://example.com/item?x=1&y=2",
		Title:       "Hugo Test & Notes",
		Description: "Short summary",
		Selection:   "Highlighted passage",
		SavedAt:     savedAt,
		Starred:     true,
		Folders: []store.Folder{
			{Title: "Essays", Slug: "essays"},
			{Title: "", Slug: "archive"},
			{Title: "Essays", Slug: "essays-dup"},
		},
	}
	html := []byte(`<p>{{< figure src="pic.png" >}} and {{% notice %}}ok{{% /notice %}} and {{<</p>`)

	if err := r.Render(b, html); err != nil {
		t.Fatalf("Render: %v", err)
	}
	if err := r.Finalize(); err != nil {
		t.Fatalf("Finalize: %v", err)
	}

	postData, err := os.ReadFile(filepath.Join(outDir, "content", "bookmarks", "2024-07-20-99.html"))
	if err != nil {
		t.Fatalf("ReadFile post: %v", err)
	}
	want := strings.Join([]string{
		"---",
		`title: "Hugo Test & Notes"`,
		`date: "2024-07-20T14:15:16Z"`,
		`slug: "99"`,
		`categories: ["Essays", "archive"]`,
		`tags: ["starred"]`,
		"params:",
		`  archive_id: "99"`,
		`  url: "https://example.com/item?x=1&y=2"`,
		"  bookmark_id: 99",
		`  description: "Short summary"`,
		`  selection: "Highlighted passage"`,
		"  starred: true",
		"---",
		"",
		`<p>&#123;{< figure src="pic.png" >}} and &#123;{% notice %}}ok&#123;{% /notice %}} and &#123;{<</p>`,
		"",
	}, "\n")
	if string(postData) != want {
		t.Fatalf("post content mismatch:\ngot:\n%s\nwant:\n%s", string(postData), want)
	}

	indexData, err := os.ReadFile(filepath.Join(outDir, "content", "bookmarks", "_index.md"))
	if err != nil {
		t.Fatalf("ReadFile _index.md: %v", err)
	}
	if string(indexData) != "---\ntitle: \"Bookmarks\"\n---\n" {
		t.Fatalf("_index.md = %q", string(indexData))
	}

	metaData, err := os.ReadFile(filepath.Join(outDir, "data", "bookmarks", "99.json"))
	if err != nil {
		t.Fatalf("ReadFile data JSON: %v", err)
	}
	wantMeta, err := store.MarshalBookmark(b)
	if err != nil {
		t.Fatalf("MarshalBookmark: %v", err)
	}
	if string(metaData) != string(wantMeta) {
		t.Fatalf("data JSON mismatch:\ngot:\n%s\nwant:\n%s", metaData, wantMeta)
	}
}

func TestHugoByYearAndSectionIndexes(t *testing.T) {
	outDir := t.TempDir()
	r := newHugo(Options{OutputDir: outDir, ByYear: true})
	if err := r.Preflight(); err != nil {
		t.Fatalf("Preflight: %v", err)
	}

	b2025 := store.Bookmark{
		ID:      "b1",
		SavedAt: time.Date(2025, 1, 2, 3, 4, 5, 0, time.UTC).Unix(),
	}
	b2021 := store.Bookmark{
		ID:      "b2",
		SavedAt: time.Date(2021, 12, 31, 23, 59, 59, 0, time.UTC).Unix(),
	}
	bDefault := store.Bookmark{ID: "b3"}

	for _, b := range []store.Bookmark{b2025, b2021, bDefault} {
		if err := r.Render(b, nil); err != nil {
			t.Fatalf("Render %s: %v", b.ID, err)
		}
	}
	if err := r.Finalize(); err != nil {
		t.Fatalf("Finalize: %v", err)
	}

	for _, tc := range []struct {
		year string
		post string
	}{
		{"2000", "2000-01-01-b3.html"},
		{"2021", "2021-12-31-b2.html"},
		{"2025", "2025-01-02-b1.html"},
	} {
		postPath := filepath.Join(outDir, "content", "bookmarks", tc.year, tc.post)
		if _, err := os.Stat(postPath); err != nil {
			t.Fatalf("expected post %s: %v", postPath, err)
		}
		idxPath := filepath.Join(outDir, "content", "bookmarks", tc.year, "_index.md")
		idxData, err := os.ReadFile(idxPath)
		if err != nil {
			t.Fatalf("ReadFile %s: %v", idxPath, err)
		}
		wantIdx := "---\ntitle: \"" + tc.year + "\"\n---\n"
		if string(idxData) != wantIdx {
			t.Fatalf("%s = %q, want %q", idxPath, string(idxData), wantIdx)
		}
	}

	// Verify optional fields omitted for minimal bookmark b3.
	b3Data, err := os.ReadFile(filepath.Join(outDir, "content", "bookmarks", "2000", "2000-01-01-b3.html"))
	if err != nil {
		t.Fatalf("ReadFile b3: %v", err)
	}
	wantB3 := strings.Join([]string{
		"---",
		`title: "NO_TITLE"`,
		`date: "2000-01-01T00:00:00Z"`,
		`slug: "b3"`,
		"params:",
		`  archive_id: "b3"`,
		"---",
		"",
		"",
	}, "\n")
	if string(b3Data) != wantB3 {
		t.Fatalf("b3 content mismatch:\ngot:\n%q\nwant:\n%q", string(b3Data), wantB3)
	}
}

func TestHugoIdempotencyAndInvalidID(t *testing.T) {
	outDir := t.TempDir()
	r := newHugo(Options{OutputDir: outDir, ByYear: true})
	if err := r.Preflight(); err != nil {
		t.Fatalf("Preflight: %v", err)
	}

	b := store.Bookmark{
		ID:      "55",
		Title:   "Stable Hugo",
		SavedAt: time.Date(2023, 8, 9, 10, 11, 12, 0, time.UTC).Unix(),
	}
	html := []byte("<p>body</p>")
	if err := r.Render(b, html); err != nil {
		t.Fatalf("first Render: %v", err)
	}
	if err := r.Finalize(); err != nil {
		t.Fatalf("first Finalize: %v", err)
	}

	oldTime := time.Date(2020, 3, 3, 0, 0, 0, 0, time.UTC)
	files := []string{
		filepath.Join(outDir, "data", "bookmarks", "55.json"),
		filepath.Join(outDir, "content", "bookmarks", "2023", "2023-08-09-55.html"),
		filepath.Join(outDir, "content", "bookmarks", "_index.md"),
		filepath.Join(outDir, "content", "bookmarks", "2023", "_index.md"),
	}
	for _, f := range files {
		if err := os.Chtimes(f, oldTime, oldTime); err != nil {
			t.Fatalf("Chtimes %s: %v", f, err)
		}
	}

	if err := r.Render(b, html); err != nil {
		t.Fatalf("second Render: %v", err)
	}
	if err := r.Finalize(); err != nil {
		t.Fatalf("second Finalize: %v", err)
	}
	for _, f := range files {
		info, err := os.Stat(f)
		if err != nil {
			t.Fatalf("Stat %s: %v", f, err)
		}
		if !info.ModTime().Equal(oldTime) {
			t.Fatalf("%s modTime changed on idempotent render: got %v, want %v", f, info.ModTime(), oldTime)
		}
	}

	for _, badID := range []string{"", "../escape", ".hidden", "a/b", "a\nb"} {
		if err := r.Render(store.Bookmark{ID: badID}, html); err == nil {
			t.Fatalf("expected error for invalid ID %q, got nil", badID)
		}
	}
}

func TestHugoStaleCleanup(t *testing.T) {
	storeDir := t.TempDir()
	st := store.New(storeDir)
	outDir := t.TempDir()

	// Seed hand-written files that must never be deleted.
	bookmarksDir := filepath.Join(outDir, "content", "bookmarks")
	if err := os.MkdirAll(bookmarksDir, 0755); err != nil {
		t.Fatalf("MkdirAll bookmarks: %v", err)
	}
	aboutPage := filepath.Join(bookmarksDir, "about.md")
	otherPost := filepath.Join(bookmarksDir, "2020-01-01-other.html")
	for _, f := range []string{aboutPage, otherPost} {
		if err := os.WriteFile(f, []byte("manual"), 0644); err != nil {
			t.Fatalf("WriteFile %s: %v", f, err)
		}
	}

	// Place pre-manifest stale file for bookmark 9.
	preManifestPost := filepath.Join(bookmarksDir, "2023-11-14-9.html")
	if err := os.WriteFile(preManifestPost, []byte("old"), 0644); err != nil {
		t.Fatalf("WriteFile pre-manifest post: %v", err)
	}

	b := store.Bookmark{
		ID:      "9",
		Title:   "Hugo Shift",
		SavedAt: time.Date(2023, 11, 16, 0, 30, 0, 0, time.UTC).Unix(),
	}
	if _, err := st.WriteMetadata(b); err != nil {
		t.Fatalf("WriteMetadata: %v", err)
	}
	if _, err := st.WriteHTMLOnce(b.ID, []byte("<p>body</p>")); err != nil {
		t.Fatalf("WriteHTMLOnce: %v", err)
	}

	renderOnce := func(byYear bool) {
		t.Helper()
		r, err := New("hugo", Options{OutputDir: outDir, ByYear: byYear})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		if _, err := RenderStore(st, r); err != nil {
			t.Fatalf("RenderStore: %v", err)
		}
	}

	// 1. First render sweeps pre-manifest stale file.
	renderOnce(false)
	assertNotExists(t, preManifestPost)
	assertExists(t, filepath.Join(bookmarksDir, "2023-11-16-9.html"))
	assertExists(t, filepath.Join(bookmarksDir, "_index.md"))
	assertExists(t, filepath.Join(outDir, "data", "bookmarks", "9.json"))

	// 2. Shift SavedAt across midnight UTC -> old post removed.
	b.SavedAt = time.Date(2023, 11, 17, 0, 30, 0, 0, time.UTC).Unix()
	if _, err := st.WriteMetadata(b); err != nil {
		t.Fatalf("WriteMetadata shifted: %v", err)
	}
	renderOnce(false)
	assertNotExists(t, filepath.Join(bookmarksDir, "2023-11-16-9.html"))
	assertExists(t, filepath.Join(bookmarksDir, "2023-11-17-9.html"))

	// 3. Switch to by-year -> flat post removed, year post and _index.md created.
	renderOnce(true)
	assertNotExists(t, filepath.Join(bookmarksDir, "2023-11-17-9.html"))
	assertExists(t, filepath.Join(bookmarksDir, "2023", "2023-11-17-9.html"))
	assertExists(t, filepath.Join(bookmarksDir, "2023", "_index.md"))

	// 4. Switch back to flat -> year post, year _index.md, and empty year dir removed.
	renderOnce(false)
	assertNotExists(t, filepath.Join(bookmarksDir, "2023", "2023-11-17-9.html"))
	assertNotExists(t, filepath.Join(bookmarksDir, "2023", "_index.md"))
	assertNotExists(t, filepath.Join(bookmarksDir, "2023"))
	assertExists(t, filepath.Join(bookmarksDir, "2023-11-17-9.html"))

	// 5. Delete bookmark from store and re-render -> generated post and data JSON removed.
	if err := os.Remove(filepath.Join(st.BookmarksDir(), "9.json")); err != nil {
		t.Fatalf("Remove 9.json: %v", err)
	}
	if err := os.Remove(filepath.Join(st.BookmarksDir(), "9.html")); err != nil {
		t.Fatalf("Remove 9.html: %v", err)
	}
	renderOnce(false)
	assertNotExists(t, filepath.Join(bookmarksDir, "2023-11-17-9.html"))
	assertNotExists(t, filepath.Join(outDir, "data", "bookmarks", "9.json"))
	assertExists(t, filepath.Join(bookmarksDir, "_index.md"))

	// Hand-written files remain untouched throughout.
	assertExists(t, aboutPage)
	assertExists(t, otherPost)
}
