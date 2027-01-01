package render

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/parkr/instapaper-archive/v2/internal/store"
)

func TestFormats(t *testing.T) {
	got := Formats()
	want := []string{"hugo", "jekyll"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Formats() = %v, want %v", got, want)
	}
}

func TestNew(t *testing.T) {
	for _, tc := range []string{"jekyll", "JEKYLL", "  JeKyLl  ", "hugo", "Hugo", "\thugo\n"} {
		r, err := New(tc, Options{OutputDir: t.TempDir()})
		if err != nil {
			t.Fatalf("New(%q) unexpected error: %v", tc, err)
		}
		if r == nil {
			t.Fatalf("New(%q) returned nil renderer", tc)
		}
	}

	if _, err := New("unknown", Options{OutputDir: t.TempDir()}); err == nil {
		t.Fatal("New(\"unknown\") expected error, got nil")
	} else if !strings.Contains(err.Error(), "hugo") || !strings.Contains(err.Error(), "jekyll") {
		t.Fatalf("New(\"unknown\") error %q should list supported formats", err.Error())
	}
}

func TestYAMLString(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "plain",
			in:   "Hello World",
			want: `"Hello World"`,
		},
		{
			name: "injection",
			in:   "line1\n---\nlayout: evil\n\"quoted\": true",
			want: `"line1\n---\nlayout: evil\n\"quoted\": true"`,
		},
		{
			name: "readable html chars",
			in:   "A & B < C > D",
			want: `"A & B < C > D"`,
		},
		{
			name: "del U+007F",
			in:   "a\x7fb",
			want: `"a\u007fb"`,
		},
		{
			name: "C1 control U+0092",
			in:   "don\u0092t",
			want: `"don\u0092t"`,
		},
		{
			name: "noncharacter U+FFFE",
			in:   "x\ufffey",
			want: `"x\ufffey"`,
		},
		{
			name: "line separator U+2028",
			in:   "p\u2028q",
			want: `"p\u2028q"`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := yamlString(tc.in); got != tc.want {
				t.Fatalf("yamlString(%q) = %s, want %s", tc.in, got, tc.want)
			}
		})
	}
}

func TestYAMLStringSlice(t *testing.T) {
	got := yamlStringSlice([]string{"Tech & Science", "a\u0092b"})
	want := `["Tech & Science", "a\u0092b"]`
	if got != want {
		t.Fatalf("yamlStringSlice() = %s, want %s", got, want)
	}
}

func TestEscapeLiquidRaw(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "plain",
			in:   "<p>Hello</p>",
			want: "<p>Hello</p>",
		},
		{
			name: "endraw with args",
			in:   "{% endraw x %}",
			want: "{% endraw %}{{ '{%' }}{% raw %} endraw x %}",
		},
		{
			name: "raw and endraw pair",
			in:   "{% raw %}body{% endraw %}",
			want: "{% endraw %}{{ '{%' }}{% raw %} raw %}body{% endraw %}{{ '{%' }}{% raw %} endraw %}",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := escapeLiquidRaw(tc.in); got != tc.want {
				t.Fatalf("escapeLiquidRaw(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestEscapeHugoShortcodes(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "plain",
			in:   "<p>Hello {{ name }}</p>",
			want: "<p>Hello {{ name }}</p>",
		},
		{
			name: "figure shortcode",
			in:   `{{< figure src="a.png" >}}`,
			want: `&#123;{< figure src="a.png" >}}`,
		},
		{
			name: "notice shortcode",
			in:   "{{% notice info %}}text{{% /notice %}}",
			want: "&#123;{% notice info %}}text&#123;{% /notice %}}",
		},
		{
			name: "unmatched open delimiter",
			in:   "before {{< after",
			want: "before &#123;{< after",
		},
		{
			name: "commented shortcode",
			in:   "{{</* comment */>}}",
			want: "&#123;{</* comment */>}}",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := escapeHugoShortcodes(tc.in); got != tc.want {
				t.Fatalf("escapeHugoShortcodes(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestWriteIfChangedPreservesMtime(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "sample.txt")

	if err := writeIfChanged(path, []byte("hello"), 0644); err != nil {
		t.Fatalf("first writeIfChanged failed: %v", err)
	}
	oldTime := time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)
	if err := os.Chtimes(path, oldTime, oldTime); err != nil {
		t.Fatalf("Chtimes failed: %v", err)
	}

	if err := writeIfChanged(path, []byte("hello"), 0644); err != nil {
		t.Fatalf("second writeIfChanged failed: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("Stat failed: %v", err)
	}
	if !info.ModTime().Equal(oldTime) {
		t.Fatalf("modTime changed on identical content: got %v, want %v", info.ModTime(), oldTime)
	}

	if err := writeIfChanged(path, []byte("updated"), 0644); err != nil {
		t.Fatalf("third writeIfChanged failed: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile failed: %v", err)
	}
	if string(data) != "updated" {
		t.Fatalf("content = %q, want %q", string(data), "updated")
	}
	info2, err := os.Stat(path)
	if err != nil {
		t.Fatalf("Stat after update failed: %v", err)
	}
	if info2.ModTime().Equal(oldTime) {
		t.Fatal("modTime did not advance when content changed")
	}
}

func TestRenderStoreEndToEnd(t *testing.T) {
	storeDir := t.TempDir()
	st := store.New(storeDir)

	savedAt := time.Date(2023, 5, 10, 12, 30, 0, 0, time.UTC).Unix()
	b1 := store.Bookmark{
		ID:      "101",
		URL:     "https://example.com/1",
		Title:   "First Article",
		SavedAt: savedAt,
		Folders: []store.Folder{{Title: "Reading", Slug: "reading"}},
	}
	b2 := store.Bookmark{
		ID:      "102",
		URL:     "https://example.com/2",
		SavedAt: savedAt + 60,
	}

	if _, err := st.WriteMetadata(b1); err != nil {
		t.Fatalf("WriteMetadata b1: %v", err)
	}
	if _, err := st.WriteHTMLOnce(b1.ID, []byte("<p>Body one</p>")); err != nil {
		t.Fatalf("WriteHTMLOnce b1: %v", err)
	}
	if _, err := st.WriteMetadata(b2); err != nil {
		t.Fatalf("WriteMetadata b2: %v", err)
	}

	outDir := t.TempDir()
	r, err := New("jekyll", Options{OutputDir: outDir})
	if err != nil {
		t.Fatalf("New jekyll: %v", err)
	}
	count, err := RenderStore(st, r)
	if err != nil {
		t.Fatalf("RenderStore: %v", err)
	}
	if count != 2 {
		t.Fatalf("RenderStore count = %d, want 2", count)
	}

	for _, rel := range []string{
		"_data/101.json",
		"_data/102.json",
		"_posts/2023-05-10-101.html",
		"_posts/2023-05-10-102.html",
		"_mirror/101.html",
	} {
		if _, err := os.Stat(filepath.Join(outDir, rel)); err != nil {
			t.Fatalf("expected output file %s: %v", rel, err)
		}
	}
	if _, err := os.Stat(filepath.Join(outDir, "_mirror/102.html")); !os.IsNotExist(err) {
		t.Fatalf("expected no mirror file for empty HTML bookmark 102, got err=%v", err)
	}
}

func TestRenderStoreMissingAndEmptyBookmarksDir(t *testing.T) {
	t.Run("missing store dir does not create output dir", func(t *testing.T) {
		storeDir := filepath.Join(t.TempDir(), "does-not-exist")
		outDir := filepath.Join(t.TempDir(), "out")
		r, err := New("jekyll", Options{OutputDir: outDir})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		if _, err := RenderStore(store.New(storeDir), r); err == nil {
			t.Fatal("expected error for missing store directory, got nil")
		}
		if _, err := os.Stat(outDir); !os.IsNotExist(err) {
			t.Fatalf("expected output dir not to be created, got err=%v", err)
		}
	})

	t.Run("store dir without bookmarks subdir does not create output dir", func(t *testing.T) {
		storeDir := t.TempDir()
		outDir := filepath.Join(t.TempDir(), "out")
		r, err := New("hugo", Options{OutputDir: outDir})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		if _, err := RenderStore(store.New(storeDir), r); err == nil {
			t.Fatal("expected error for missing bookmarks subdirectory, got nil")
		}
		if _, err := os.Stat(outDir); !os.IsNotExist(err) {
			t.Fatalf("expected output dir not to be created, got err=%v", err)
		}
	})

	t.Run("bookmarks path is a file does not create output dir", func(t *testing.T) {
		storeDir := t.TempDir()
		if err := os.WriteFile(filepath.Join(storeDir, "bookmarks"), []byte("not a dir"), 0644); err != nil {
			t.Fatalf("WriteFile: %v", err)
		}
		outDir := filepath.Join(t.TempDir(), "out")
		r, err := New("jekyll", Options{OutputDir: outDir})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		if _, err := RenderStore(store.New(storeDir), r); err == nil {
			t.Fatal("expected error when bookmarks path is a file, got nil")
		}
		if _, err := os.Stat(outDir); !os.IsNotExist(err) {
			t.Fatalf("expected output dir not to be created, got err=%v", err)
		}
	})

	t.Run("existing empty bookmarks dir succeeds with 0", func(t *testing.T) {
		storeDir := t.TempDir()
		if err := os.MkdirAll(filepath.Join(storeDir, "bookmarks"), 0755); err != nil {
			t.Fatalf("MkdirAll: %v", err)
		}
		outDir := filepath.Join(t.TempDir(), "out")
		r, err := New("jekyll", Options{OutputDir: outDir})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		count, err := RenderStore(store.New(storeDir), r)
		if err != nil {
			t.Fatalf("RenderStore: %v", err)
		}
		if count != 0 {
			t.Fatalf("count = %d, want 0", count)
		}
	})
}

func TestManifestSafetyAndDateMatch(t *testing.T) {
	parent := t.TempDir()
	outDir := filepath.Join(parent, "site")
	if err := os.MkdirAll(outDir, 0755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	sentinel := filepath.Join(parent, "sentinel.txt")
	if err := os.WriteFile(sentinel, []byte("keep"), 0644); err != nil {
		t.Fatalf("WriteFile sentinel: %v", err)
	}

	manifest := `{"files": ["../sentinel.txt", "` + sentinel + `", ".", "..", "_posts/../../sentinel.txt", "` + manifestFilename + `"]}`
	if err := os.WriteFile(filepath.Join(outDir, manifestFilename), []byte(manifest), 0644); err != nil {
		t.Fatalf("WriteFile manifest: %v", err)
	}
	if err := removeStaleFromManifest(outDir, map[string]struct{}{}); err != nil {
		t.Fatalf("removeStaleFromManifest: %v", err)
	}
	if _, err := os.Stat(sentinel); err != nil {
		t.Fatalf("sentinel should not have been deleted: %v", err)
	}
	if _, err := os.Stat(filepath.Join(outDir, manifestFilename)); err != nil {
		t.Fatalf("manifest should not have been deleted by self-entry: %v", err)
	}

	if id, ok := matchDatePrefixedHTML("2023-11-14-9.html"); !ok || id != "9" {
		t.Fatalf("got (%q, %v), want (\"9\", true)", id, ok)
	}
	if id, ok := matchDatePrefixedHTML("2023-11-14-url-abc.html"); !ok || id != "url-abc" {
		t.Fatalf("got (%q, %v), want (\"url-abc\", true)", id, ok)
	}
	for _, bad := range []string{"2020-01-01-handwritten.md", "2023-11-4-9.html", "2023-11-14-.html", "about.html", "abcd-11-14-9.html"} {
		if id, ok := matchDatePrefixedHTML(bad); ok {
			t.Fatalf("matchDatePrefixedHTML(%q) = (%q, true), want false", bad, id)
		}
	}
}
