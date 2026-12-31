package render

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/parkr/instapaper-archive/v2/internal/store"
)

func TestJekyllFlatLayoutAndEscaping(t *testing.T) {
	outDir := t.TempDir()
	r := newJekyll(Options{OutputDir: outDir})
	if err := r.Preflight(); err != nil {
		t.Fatalf("Preflight: %v", err)
	}

	savedAt := time.Date(2024, 3, 15, 8, 45, 0, 0, time.UTC).Unix()
	b := store.Bookmark{
		ID:      "42",
		URL:     "https://example.com/post?a=1&b=2",
		Title:   "A & B\u0092s \"Guide\"",
		SavedAt: savedAt,
		Starred: true,
		Folders: []store.Folder{
			{Title: "Tech", Slug: "tech"},
			{Title: "", Slug: "news"},
			{Title: "Tech", Slug: "tech-dup"},
			{Title: "", Slug: ""},
		},
		Highlights: []store.Highlight{
			{ID: 1, Text: "A & B < C", Note: "keep note", Position: 10},
		},
	}
	html := []byte("<p>{% endraw %} {{ x }}</p>")

	if err := r.Render(b, html); err != nil {
		t.Fatalf("Render: %v", err)
	}
	if err := r.Finalize(); err != nil {
		t.Fatalf("Finalize: %v", err)
	}

	postPath := filepath.Join(outDir, "_posts", "2024-03-15-42.html")
	postData, err := os.ReadFile(postPath)
	if err != nil {
		t.Fatalf("ReadFile post: %v", err)
	}
	post := string(postData)
	want := strings.Join([]string{
		"---",
		`archive_id: "42"`,
		`title: "A & B\u0092s \"Guide\""`,
		`date: "2024-03-15T08:45:00Z"`,
		`category: "Tech"`,
		`categories: ["Tech", "news"]`,
		"starred: true",
		"---",
		"",
		"{% raw %}",
		"<p>{% endraw %}{{ '{%' }}{% raw %} endraw %} {{ x }}</p>",
		"{% endraw %}",
		"",
	}, "\n")
	if post != want {
		t.Fatalf("post content mismatch:\ngot:\n%s\nwant:\n%s", post, want)
	}

	mirrorData, err := os.ReadFile(filepath.Join(outDir, "_mirror", "42.html"))
	if err != nil {
		t.Fatalf("ReadFile mirror: %v", err)
	}
	if string(mirrorData) != string(html) {
		t.Fatalf("mirror content = %q, want %q", string(mirrorData), string(html))
	}

	metaData, err := os.ReadFile(filepath.Join(outDir, "_data", "42.json"))
	if err != nil {
		t.Fatalf("ReadFile metadata: %v", err)
	}
	wantMeta, err := store.MarshalBookmark(b)
	if err != nil {
		t.Fatalf("MarshalBookmark: %v", err)
	}
	if string(metaData) != string(wantMeta) {
		t.Fatalf("metadata JSON mismatch:\ngot:\n%s\nwant:\n%s", metaData, wantMeta)
	}

	hlData, err := os.ReadFile(filepath.Join(outDir, "_data", "42.highlights.json"))
	if err != nil {
		t.Fatalf("ReadFile highlights: %v", err)
	}
	hl := string(hlData)
	if !strings.Contains(hl, `"A & B < C"`) {
		t.Fatalf("highlights JSON should preserve unescaped HTML chars, got:\n%s", hl)
	}
	if !strings.HasSuffix(hl, "\n") {
		t.Fatalf("highlights JSON should end with newline, got %q", hl)
	}
}

func TestJekyllByYearAndEmptyFields(t *testing.T) {
	outDir := t.TempDir()
	r := newJekyll(Options{OutputDir: outDir, ByYear: true})
	if err := r.Preflight(); err != nil {
		t.Fatalf("Preflight: %v", err)
	}

	b := store.Bookmark{
		ID:  "no-html",
		URL: "https://example.com/empty",
	}
	if err := r.Render(b, nil); err != nil {
		t.Fatalf("Render empty: %v", err)
	}

	postData, err := os.ReadFile(filepath.Join(outDir, "_posts", "2000", "2000-01-01-no-html.html"))
	if err != nil {
		t.Fatalf("ReadFile post: %v", err)
	}
	want := strings.Join([]string{
		"---",
		`archive_id: "no-html"`,
		`title: "NO_TITLE"`,
		`category: ""`,
		"---",
		"",
		"",
	}, "\n")
	if string(postData) != want {
		t.Fatalf("post content mismatch:\ngot:\n%q\nwant:\n%q", string(postData), want)
	}

	for _, rel := range []string{
		filepath.Join("_mirror", "2000", "no-html.html"),
		filepath.Join("_data", "no-html.highlights.json"),
	} {
		if _, err := os.Stat(filepath.Join(outDir, rel)); !os.IsNotExist(err) {
			t.Fatalf("expected %s not to exist, got err=%v", rel, err)
		}
	}

	savedAt := time.Date(2022, 11, 1, 0, 0, 0, 0, time.UTC).Unix()
	b2 := store.Bookmark{ID: "with-html", SavedAt: savedAt}
	if err := r.Render(b2, []byte("<p>hi</p>")); err != nil {
		t.Fatalf("Render with-html: %v", err)
	}
	if _, err := os.Stat(filepath.Join(outDir, "_mirror", "2022", "with-html.html")); err != nil {
		t.Fatalf("expected mirror under year dir: %v", err)
	}
}

func TestJekyllIdempotencyAndInvalidID(t *testing.T) {
	outDir := t.TempDir()
	r := newJekyll(Options{OutputDir: outDir})
	if err := r.Preflight(); err != nil {
		t.Fatalf("Preflight: %v", err)
	}

	b := store.Bookmark{
		ID:         "77",
		Title:      "Stable",
		SavedAt:    time.Date(2021, 6, 7, 9, 0, 0, 0, time.UTC).Unix(),
		Highlights: []store.Highlight{{ID: 1, Text: "quote"}},
	}
	html := []byte("<p>body</p>")
	if err := r.Render(b, html); err != nil {
		t.Fatalf("first Render: %v", err)
	}

	oldTime := time.Date(2020, 2, 2, 0, 0, 0, 0, time.UTC)
	files := []string{
		filepath.Join(outDir, "_data", "77.json"),
		filepath.Join(outDir, "_data", "77.highlights.json"),
		filepath.Join(outDir, "_posts", "2021-06-07-77.html"),
		filepath.Join(outDir, "_mirror", "77.html"),
	}
	for _, f := range files {
		if err := os.Chtimes(f, oldTime, oldTime); err != nil {
			t.Fatalf("Chtimes %s: %v", f, err)
		}
	}

	if err := r.Render(b, html); err != nil {
		t.Fatalf("second Render: %v", err)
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

	for _, badID := range []string{"", "../escape", ".hidden", "a/b", "a\x00b"} {
		if err := r.Render(store.Bookmark{ID: badID}, html); err == nil {
			t.Fatalf("expected error for invalid ID %q, got nil", badID)
		}
	}
}

func assertExists(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("expected %s to exist: %v", path, err)
	}
}

func assertNotExists(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("expected %s not to exist, got err=%v", path, err)
	}
}

func TestJekyllDeletedHighlightsRemoved(t *testing.T) {
	outDir := t.TempDir()
	b := store.Bookmark{
		ID:         "10",
		Title:      "With highlight",
		SavedAt:    time.Date(2024, 1, 5, 12, 0, 0, 0, time.UTC).Unix(),
		Highlights: []store.Highlight{{ID: 1, Text: "remember me"}},
	}

	r1 := newJekyll(Options{OutputDir: outDir})
	if err := r1.Preflight(); err != nil {
		t.Fatalf("Preflight 1: %v", err)
	}
	if err := r1.Render(b, []byte("<p>body</p>")); err != nil {
		t.Fatalf("Render 1: %v", err)
	}
	if err := r1.Finalize(); err != nil {
		t.Fatalf("Finalize 1: %v", err)
	}
	hlPath := filepath.Join(outDir, "_data", "10.highlights.json")
	assertExists(t, hlPath)

	b.Highlights = nil
	r2 := newJekyll(Options{OutputDir: outDir})
	if err := r2.Preflight(); err != nil {
		t.Fatalf("Preflight 2: %v", err)
	}
	if err := r2.Render(b, []byte("<p>body</p>")); err != nil {
		t.Fatalf("Render 2: %v", err)
	}
	if err := r2.Finalize(); err != nil {
		t.Fatalf("Finalize 2: %v", err)
	}
	assertNotExists(t, hlPath)

	metaData, err := os.ReadFile(filepath.Join(outDir, "_data", "10.json"))
	if err != nil {
		t.Fatalf("ReadFile meta: %v", err)
	}
	if strings.Contains(string(metaData), "remember me") {
		t.Fatalf("metadata JSON still contains deleted highlight:\n%s", metaData)
	}
}

func TestJekyllStaleCleanup(t *testing.T) {
	storeDir := t.TempDir()
	st := store.New(storeDir)
	outDir := t.TempDir()

	// Seed hand-written files that must never be deleted.
	if err := os.MkdirAll(filepath.Join(outDir, "_posts"), 0755); err != nil {
		t.Fatalf("MkdirAll _posts: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(outDir, "_mirror"), 0755); err != nil {
		t.Fatalf("MkdirAll _mirror: %v", err)
	}
	handwrittenPost := filepath.Join(outDir, "_posts", "2020-01-01-handwritten.md")
	handwrittenOther := filepath.Join(outDir, "_posts", "2020-01-01-other.html")
	handwrittenMirror := filepath.Join(outDir, "_mirror", "handwritten.html")
	for _, f := range []string{handwrittenPost, handwrittenOther, handwrittenMirror} {
		if err := os.WriteFile(f, []byte("manual"), 0644); err != nil {
			t.Fatalf("WriteFile %s: %v", f, err)
		}
	}

	// Place pre-manifest stale files for bookmark 9.
	preManifestPost := filepath.Join(outDir, "_posts", "2023-11-14-9.html")
	if err := os.WriteFile(preManifestPost, []byte("old"), 0644); err != nil {
		t.Fatalf("WriteFile pre-manifest post: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(outDir, "_mirror", "2023"), 0755); err != nil {
		t.Fatalf("MkdirAll _mirror/2023: %v", err)
	}
	preManifestMirror := filepath.Join(outDir, "_mirror", "2023", "9.html")
	if err := os.WriteFile(preManifestMirror, []byte("old mirror"), 0644); err != nil {
		t.Fatalf("WriteFile pre-manifest mirror: %v", err)
	}

	b := store.Bookmark{
		ID:         "9",
		Title:      "Shift",
		SavedAt:    time.Date(2023, 11, 16, 0, 30, 0, 0, time.UTC).Unix(),
		Highlights: []store.Highlight{{ID: 1, Text: "note"}},
	}
	if _, err := st.WriteMetadata(b); err != nil {
		t.Fatalf("WriteMetadata: %v", err)
	}
	if _, err := st.WriteHTMLOnce(b.ID, []byte("<p>body</p>")); err != nil {
		t.Fatalf("WriteHTMLOnce: %v", err)
	}

	renderOnce := func(byYear bool) {
		t.Helper()
		r, err := New("jekyll", Options{OutputDir: outDir, ByYear: byYear})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		if _, err := RenderStore(st, r); err != nil {
			t.Fatalf("RenderStore: %v", err)
		}
	}

	// 1. First render sweeps pre-manifest stale files.
	renderOnce(false)
	assertNotExists(t, preManifestPost)
	assertNotExists(t, preManifestMirror)
	assertNotExists(t, filepath.Join(outDir, "_mirror", "2023"))
	assertExists(t, filepath.Join(outDir, "_posts", "2023-11-16-9.html"))
	assertExists(t, filepath.Join(outDir, "_mirror", "9.html"))
	assertExists(t, filepath.Join(outDir, "_data", "9.json"))
	assertExists(t, filepath.Join(outDir, "_data", "9.highlights.json"))

	// 2. Shift SavedAt across midnight UTC -> old post removed.
	b.SavedAt = time.Date(2023, 11, 17, 0, 30, 0, 0, time.UTC).Unix()
	if _, err := st.WriteMetadata(b); err != nil {
		t.Fatalf("WriteMetadata shifted: %v", err)
	}
	renderOnce(false)
	assertNotExists(t, filepath.Join(outDir, "_posts", "2023-11-16-9.html"))
	assertExists(t, filepath.Join(outDir, "_posts", "2023-11-17-9.html"))

	// 3. Switch to by-year -> flat post and mirror removed.
	renderOnce(true)
	assertNotExists(t, filepath.Join(outDir, "_posts", "2023-11-17-9.html"))
	assertNotExists(t, filepath.Join(outDir, "_mirror", "9.html"))
	assertExists(t, filepath.Join(outDir, "_posts", "2023", "2023-11-17-9.html"))
	assertExists(t, filepath.Join(outDir, "_mirror", "2023", "9.html"))

	// 4. Switch back to flat -> year post, year mirror, and empty year dirs removed.
	renderOnce(false)
	assertNotExists(t, filepath.Join(outDir, "_posts", "2023", "2023-11-17-9.html"))
	assertNotExists(t, filepath.Join(outDir, "_mirror", "2023", "9.html"))
	assertNotExists(t, filepath.Join(outDir, "_posts", "2023"))
	assertNotExists(t, filepath.Join(outDir, "_mirror", "2023"))
	assertExists(t, filepath.Join(outDir, "_posts", "2023-11-17-9.html"))
	assertExists(t, filepath.Join(outDir, "_mirror", "9.html"))

	// 5. Delete bookmark from store and re-render -> all generated files removed.
	if err := os.Remove(filepath.Join(st.BookmarksDir(), "9.json")); err != nil {
		t.Fatalf("Remove 9.json: %v", err)
	}
	if err := os.Remove(filepath.Join(st.BookmarksDir(), "9.html")); err != nil {
		t.Fatalf("Remove 9.html: %v", err)
	}
	renderOnce(false)
	for _, rel := range []string{
		"_posts/2023-11-17-9.html",
		"_mirror/9.html",
		"_data/9.json",
		"_data/9.highlights.json",
	} {
		assertNotExists(t, filepath.Join(outDir, rel))
	}

	// Hand-written files remain untouched throughout.
	for _, f := range []string{handwrittenPost, handwrittenOther, handwrittenMirror} {
		assertExists(t, f)
	}
}
