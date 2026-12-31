package render

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/parkr/instapaper-archive/v2/internal/store"
)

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
