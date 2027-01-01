package render

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/parkr/instapaper-archive/v2/internal/store"
)

const manifestFilename = ".instapaper-archive-manifest.json"

type renderManifest struct {
	Files []string `json:"files"`
}

// Options configures how a Renderer writes output files.
type Options struct {
	OutputDir string
	ByYear    bool
}

// Renderer writes archived bookmarks from a canonical store into a target format.
type Renderer interface {
	Preflight() error
	Render(b store.Bookmark, html []byte) error
	Finalize() error
}

type factory func(opts Options) Renderer

var registry = map[string]factory{
	"hugo":   newHugo,
	"jekyll": newJekyll,
}

// Formats returns the supported output format names in sorted order.
func Formats() []string {
	formats := make([]string, 0, len(registry))
	for name := range registry {
		formats = append(formats, name)
	}
	sort.Strings(formats)
	return formats
}

// New constructs a Renderer for the given format (case-insensitive).
func New(format string, opts Options) (Renderer, error) {
	key := strings.ToLower(strings.TrimSpace(format))
	makeRenderer, ok := registry[key]
	if !ok {
		return nil, fmt.Errorf("unsupported format %q (supported: %s)", format, strings.Join(Formats(), ", "))
	}
	return makeRenderer(opts), nil
}

// RenderStore renders all bookmarks in st using r and returns the count rendered.
func RenderStore(st *store.Store, r Renderer) (int, error) {
	bookmarksDir := st.BookmarksDir()
	info, err := os.Stat(bookmarksDir)
	if err != nil {
		return 0, fmt.Errorf("store bookmarks directory %s: %w", bookmarksDir, err)
	}
	if !info.IsDir() {
		return 0, fmt.Errorf("store bookmarks path %s is not a directory", bookmarksDir)
	}
	if err := r.Preflight(); err != nil {
		return 0, err
	}
	bookmarks, err := st.List()
	if err != nil {
		return 0, err
	}
	count := 0
	for _, b := range bookmarks {
		if err := store.ValidateID(b.ID); err != nil {
			return count, err
		}
		html, _, err := st.ReadHTML(b.ID)
		if err != nil {
			return count, err
		}
		if err := r.Render(b, html); err != nil {
			return count, err
		}
		count++
	}
	if err := r.Finalize(); err != nil {
		return count, err
	}
	return count, nil
}

func syncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	syncErr := d.Sync()
	closeErr := d.Close()
	if syncErr != nil {
		return syncErr
	}
	return closeErr
}

func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return err
	}
	cleanup = false
	return syncDir(dir)
}

func writeIfChanged(path string, data []byte, perm os.FileMode) error {
	existing, err := os.ReadFile(path)
	if err == nil && bytes.Equal(existing, data) {
		return nil
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return writeFileAtomic(path, data, perm)
}

func loadManifest(outputDir string) ([]string, error) {
	path := filepath.Join(outputDir, manifestFilename)
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	var m renderManifest
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, fmt.Errorf("parse render manifest %s: %w", path, err)
	}
	return m.Files, nil
}

func saveManifest(outputDir string, written map[string]struct{}) error {
	files := make([]string, 0, len(written))
	for rel := range written {
		files = append(files, filepath.ToSlash(filepath.Clean(filepath.FromSlash(rel))))
	}
	sort.Strings(files)

	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(renderManifest{Files: files}); err != nil {
		return err
	}
	return writeIfChanged(filepath.Join(outputDir, manifestFilename), buf.Bytes(), 0644)
}

func safeOutputPath(outputDir, rel string) (slash string, abs string, ok bool) {
	if rel == "" || strings.HasPrefix(rel, "/") || filepath.IsAbs(rel) {
		return "", "", false
	}
	cleaned := filepath.Clean(filepath.FromSlash(rel))
	if cleaned == "." || cleaned == ".." || filepath.IsAbs(cleaned) || strings.HasPrefix(cleaned, ".."+string(filepath.Separator)) {
		return "", "", false
	}
	slash = filepath.ToSlash(cleaned)
	if slash == manifestFilename {
		return "", "", false
	}
	abs = filepath.Join(outputDir, cleaned)
	relBack, err := filepath.Rel(outputDir, abs)
	if err != nil || relBack == "." || relBack == ".." || strings.HasPrefix(relBack, ".."+string(filepath.Separator)) {
		return "", "", false
	}
	return slash, abs, true
}

func removeStaleFromManifest(outputDir string, written map[string]struct{}) error {
	prev, err := loadManifest(outputDir)
	if err != nil {
		return err
	}
	for _, rel := range prev {
		slash, target, ok := safeOutputPath(outputDir, rel)
		if !ok {
			continue
		}
		if _, keep := written[slash]; keep {
			continue
		}
		if err := os.Remove(target); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

func isFourDigits(s string) bool {
	if len(s) != 4 {
		return false
	}
	for i := 0; i < 4; i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// matchDatePrefixedHTML reports whether name has the exact form YYYY-MM-DD-<id>.html
// and returns <id>.
func matchDatePrefixedHTML(name string) (string, bool) {
	if len(name) < 17 || !strings.HasSuffix(name, ".html") {
		return "", false
	}
	if name[4] != '-' || name[7] != '-' || name[10] != '-' {
		return "", false
	}
	for _, i := range []int{0, 1, 2, 3, 5, 6, 8, 9} {
		if name[i] < '0' || name[i] > '9' {
			return "", false
		}
	}
	id := name[11 : len(name)-len(".html")]
	if id == "" {
		return "", false
	}
	return id, true
}

// matchIDHTML reports whether name has the form <id>.html and returns <id>.
func matchIDHTML(name string) (string, bool) {
	if !strings.HasSuffix(name, ".html") {
		return "", false
	}
	id := strings.TrimSuffix(name, ".html")
	if id == "" {
		return "", false
	}
	return id, true
}

func sweepStaleFiles(outputDir, baseRel string, renderedIDs, written map[string]struct{}, match func(name string) (string, bool)) error {
	if len(renderedIDs) == 0 {
		return nil
	}
	baseDir := filepath.Join(outputDir, filepath.FromSlash(baseRel))
	entries, err := os.ReadDir(baseDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	sweepDir := func(dirRel, dirPath string, dirEntries []os.DirEntry) error {
		for _, entry := range dirEntries {
			if entry.IsDir() {
				continue
			}
			id, ok := match(entry.Name())
			if !ok {
				continue
			}
			if _, rendered := renderedIDs[id]; !rendered {
				continue
			}
			rel := dirRel + "/" + entry.Name()
			if _, keep := written[rel]; keep {
				continue
			}
			if err := os.Remove(filepath.Join(dirPath, entry.Name())); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
		return nil
	}
	if err := sweepDir(baseRel, baseDir, entries); err != nil {
		return err
	}
	for _, entry := range entries {
		if !entry.IsDir() || !isFourDigits(entry.Name()) {
			continue
		}
		yearRel := baseRel + "/" + entry.Name()
		yearDir := filepath.Join(baseDir, entry.Name())
		subEntries, err := os.ReadDir(yearDir)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return err
		}
		if err := sweepDir(yearRel, yearDir, subEntries); err != nil {
			return err
		}
	}
	return nil
}

func removeEmptyYearDirs(outputDir, baseRel string) error {
	baseDir := filepath.Join(outputDir, filepath.FromSlash(baseRel))
	entries, err := os.ReadDir(baseDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	for _, entry := range entries {
		if !entry.IsDir() || !isFourDigits(entry.Name()) {
			continue
		}
		yearDir := filepath.Join(baseDir, entry.Name())
		subEntries, err := os.ReadDir(yearDir)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return err
		}
		if len(subEntries) == 0 {
			if err := os.Remove(yearDir); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
	}
	return nil
}
