package render

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	"github.com/parkr/instapaper-archive/v2/internal/store"
)

type jekyllRenderer struct {
	opts        Options
	written     map[string]struct{}
	renderedIDs map[string]struct{}
}

func newJekyll(opts Options) Renderer {
	return &jekyllRenderer{
		opts:        opts,
		written:     make(map[string]struct{}),
		renderedIDs: make(map[string]struct{}),
	}
}

func (r *jekyllRenderer) Preflight() error {
	for _, sub := range []string{"_posts", "_data", "_mirror"} {
		if err := os.MkdirAll(filepath.Join(r.opts.OutputDir, sub), 0755); err != nil {
			return err
		}
	}
	return nil
}

func (r *jekyllRenderer) Render(b store.Bookmark, html []byte) error {
	if err := store.ValidateID(b.ID); err != nil {
		return err
	}
	r.renderedIDs[b.ID] = struct{}{}

	metaJSON, err := store.MarshalBookmark(b)
	if err != nil {
		return err
	}
	metaRel := filepath.ToSlash(filepath.Join("_data", b.ID+".json"))
	if err := writeIfChanged(filepath.Join(r.opts.OutputDir, filepath.FromSlash(metaRel)), metaJSON, 0644); err != nil {
		return err
	}
	r.written[metaRel] = struct{}{}

	highlightsRel := filepath.ToSlash(filepath.Join("_data", b.ID+".highlights.json"))
	highlightsPath := filepath.Join(r.opts.OutputDir, filepath.FromSlash(highlightsRel))
	if len(b.Highlights) > 0 {
		var hbuf bytes.Buffer
		enc := json.NewEncoder(&hbuf)
		enc.SetEscapeHTML(false)
		enc.SetIndent("", "  ")
		if err := enc.Encode(b.Highlights); err != nil {
			return err
		}
		if err := writeIfChanged(highlightsPath, hbuf.Bytes(), 0644); err != nil {
			return err
		}
		r.written[highlightsRel] = struct{}{}
	} else {
		if err := os.Remove(highlightsPath); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}

	ymd, year, rfc3339 := bookmarkDate(b)
	labels := folderLabels(b)
	category := ""
	if len(labels) > 0 {
		category = labels[0]
	}

	postDirRel := "_posts"
	if r.opts.ByYear {
		postDirRel = filepath.Join(postDirRel, year)
		if err := os.MkdirAll(filepath.Join(r.opts.OutputDir, postDirRel), 0755); err != nil {
			return err
		}
	}

	var buf bytes.Buffer
	buf.WriteString("---\n")
	buf.WriteString("archive_id: " + yamlString(b.ID) + "\n")
	buf.WriteString("title: " + yamlString(bookmarkTitle(b)) + "\n")
	if b.SavedAt > 0 {
		buf.WriteString("date: " + yamlString(rfc3339) + "\n")
	}
	buf.WriteString("category: " + yamlString(category) + "\n")
	if len(labels) > 0 {
		buf.WriteString("categories: " + yamlStringSlice(labels) + "\n")
	}
	if b.Starred {
		buf.WriteString("starred: true\n")
	}
	buf.WriteString("---\n\n")
	if len(html) > 0 {
		buf.WriteString("{% raw %}\n")
		buf.WriteString(escapeLiquidRaw(string(html)))
		buf.WriteString("\n{% endraw %}\n")
	}
	postRel := filepath.ToSlash(filepath.Join(postDirRel, ymd+"-"+b.ID+".html"))
	if err := writeIfChanged(filepath.Join(r.opts.OutputDir, filepath.FromSlash(postRel)), buf.Bytes(), 0644); err != nil {
		return err
	}
	r.written[postRel] = struct{}{}

	if len(html) > 0 {
		mirrorDirRel := "_mirror"
		if r.opts.ByYear {
			mirrorDirRel = filepath.Join(mirrorDirRel, year)
			if err := os.MkdirAll(filepath.Join(r.opts.OutputDir, mirrorDirRel), 0755); err != nil {
				return err
			}
		}
		mirrorRel := filepath.ToSlash(filepath.Join(mirrorDirRel, b.ID+".html"))
		if err := writeIfChanged(filepath.Join(r.opts.OutputDir, filepath.FromSlash(mirrorRel)), html, 0644); err != nil {
			return err
		}
		r.written[mirrorRel] = struct{}{}
	}

	return nil
}

func (r *jekyllRenderer) Finalize() error {
	if err := removeStaleFromManifest(r.opts.OutputDir, r.written); err != nil {
		return err
	}
	if err := sweepStaleFiles(r.opts.OutputDir, "_posts", r.renderedIDs, r.written, matchDatePrefixedHTML); err != nil {
		return err
	}
	if err := sweepStaleFiles(r.opts.OutputDir, "_mirror", r.renderedIDs, r.written, matchIDHTML); err != nil {
		return err
	}
	if err := removeEmptyYearDirs(r.opts.OutputDir, "_posts"); err != nil {
		return err
	}
	if err := removeEmptyYearDirs(r.opts.OutputDir, "_mirror"); err != nil {
		return err
	}
	return saveManifest(r.opts.OutputDir, r.written)
}
