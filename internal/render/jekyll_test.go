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
