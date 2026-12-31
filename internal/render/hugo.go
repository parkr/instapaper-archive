package render

import (
	"bytes"
	"os"
	"path/filepath"
	"sort"
	"strconv"

	"github.com/parkr/instapaper-archive/v2/internal/store"
)

type hugoRenderer struct {
	opts        Options
	years       map[string]struct{}
	written     map[string]struct{}
	renderedIDs map[string]struct{}
}

func newHugo(opts Options) Renderer {
	return &hugoRenderer{
		opts:        opts,
		years:       make(map[string]struct{}),
		written:     make(map[string]struct{}),
		renderedIDs: make(map[string]struct{}),
	}
}

func (r *hugoRenderer) Preflight() error {
	for _, sub := range []string{
		filepath.Join("content", "bookmarks"),
		filepath.Join("data", "bookmarks"),
	} {
		if err := os.MkdirAll(filepath.Join(r.opts.OutputDir, sub), 0755); err != nil {
			return err
		}
	}
	return nil
}

func (r *hugoRenderer) Render(b store.Bookmark, html []byte) error {
	if err := store.ValidateID(b.ID); err != nil {
		return err
	}
	r.renderedIDs[b.ID] = struct{}{}

	metaJSON, err := store.MarshalBookmark(b)
	if err != nil {
		return err
	}
	metaRel := filepath.ToSlash(filepath.Join("data", "bookmarks", b.ID+".json"))
	if err := writeIfChanged(filepath.Join(r.opts.OutputDir, filepath.FromSlash(metaRel)), metaJSON, 0644); err != nil {
		return err
	}
	r.written[metaRel] = struct{}{}

	ymd, year, rfc3339 := bookmarkDate(b)
	labels := folderLabels(b)

	postDirRel := filepath.Join("content", "bookmarks")
	if r.opts.ByYear {
		r.years[year] = struct{}{}
		postDirRel = filepath.Join(postDirRel, year)
		if err := os.MkdirAll(filepath.Join(r.opts.OutputDir, postDirRel), 0755); err != nil {
			return err
		}
	}

	var buf bytes.Buffer
	buf.WriteString("---\n")
	buf.WriteString("title: " + yamlString(bookmarkTitle(b)) + "\n")
	buf.WriteString("date: " + yamlString(rfc3339) + "\n")
	buf.WriteString("slug: " + yamlString(b.ID) + "\n")
	if len(labels) > 0 {
		buf.WriteString("categories: " + yamlStringSlice(labels) + "\n")
	}
	if b.Starred {
		buf.WriteString("tags: [\"starred\"]\n")
	}
	buf.WriteString("params:\n")
	buf.WriteString("  archive_id: " + yamlString(b.ID) + "\n")
	if b.URL != "" {
		buf.WriteString("  url: " + yamlString(b.URL) + "\n")
	}
	if b.BookmarkID > 0 {
		buf.WriteString("  bookmark_id: " + strconv.Itoa(b.BookmarkID) + "\n")
	}
	if b.Description != "" {
		buf.WriteString("  description: " + yamlString(b.Description) + "\n")
	}
	if b.Selection != "" {
		buf.WriteString("  selection: " + yamlString(b.Selection) + "\n")
	}
	if b.Starred {
		buf.WriteString("  starred: true\n")
	}
	buf.WriteString("---\n\n")
	if len(html) > 0 {
		buf.WriteString(escapeHugoShortcodes(string(html)))
		buf.WriteByte('\n')
	}

	postRel := filepath.ToSlash(filepath.Join(postDirRel, ymd+"-"+b.ID+".html"))
	if err := writeIfChanged(filepath.Join(r.opts.OutputDir, filepath.FromSlash(postRel)), buf.Bytes(), 0644); err != nil {
		return err
	}
	r.written[postRel] = struct{}{}
	return nil
}

func (r *hugoRenderer) Finalize() error {
	bookmarksRel := filepath.Join("content", "bookmarks")
	bookmarksDir := filepath.Join(r.opts.OutputDir, bookmarksRel)
	rootIndexRel := filepath.ToSlash(filepath.Join(bookmarksRel, "_index.md"))
	if err := writeIfChanged(filepath.Join(bookmarksDir, "_index.md"), []byte("---\ntitle: \"Bookmarks\"\n---\n"), 0644); err != nil {
		return err
	}
	r.written[rootIndexRel] = struct{}{}

	if r.opts.ByYear {
		years := make([]string, 0, len(r.years))
		for y := range r.years {
			years = append(years, y)
		}
		sort.Strings(years)
		for _, y := range years {
			yearDir := filepath.Join(bookmarksDir, y)
			if err := os.MkdirAll(yearDir, 0755); err != nil {
				return err
			}
			content := "---\ntitle: " + yamlString(y) + "\n---\n"
			idxRel := filepath.ToSlash(filepath.Join(bookmarksRel, y, "_index.md"))
			if err := writeIfChanged(filepath.Join(yearDir, "_index.md"), []byte(content), 0644); err != nil {
				return err
			}
			r.written[idxRel] = struct{}{}
		}
	}

	bookmarksBase := filepath.ToSlash(bookmarksRel)
	if err := removeStaleFromManifest(r.opts.OutputDir, r.written); err != nil {
		return err
	}
	if err := sweepStaleFiles(r.opts.OutputDir, bookmarksBase, r.renderedIDs, r.written, matchDatePrefixedHTML); err != nil {
		return err
	}
	if err := removeEmptyYearDirs(r.opts.OutputDir, bookmarksBase); err != nil {
		return err
	}
	return saveManifest(r.opts.OutputDir, r.written)
}
