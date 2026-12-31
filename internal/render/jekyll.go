package render

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/parkr/instapaper-archive/v2/internal/store"
)

type jekyllRenderer struct {
	opts Options
}

func newJekyll(opts Options) Renderer {
	return &jekyllRenderer{opts: opts}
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

	metaJSON, err := store.MarshalBookmark(b)
	if err != nil {
		return err
	}
	if err := writeIfChanged(filepath.Join(r.opts.OutputDir, "_data", b.ID+".json"), metaJSON, 0644); err != nil {
		return err
	}

	if len(b.Highlights) > 0 {
		var hbuf bytes.Buffer
		enc := json.NewEncoder(&hbuf)
		enc.SetEscapeHTML(false)
		enc.SetIndent("", "  ")
		if err := enc.Encode(b.Highlights); err != nil {
			return err
		}
		if err := writeIfChanged(filepath.Join(r.opts.OutputDir, "_data", b.ID+".highlights.json"), hbuf.Bytes(), 0644); err != nil {
			return err
		}
	}

	ymd, year, rfc3339 := bookmarkDate(b)
	labels := folderLabels(b)
	category := ""
	if len(labels) > 0 {
		category = labels[0]
	}

	postDir := filepath.Join(r.opts.OutputDir, "_posts")
	if r.opts.ByYear {
		postDir = filepath.Join(postDir, year)
		if err := os.MkdirAll(postDir, 0755); err != nil {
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
	if err := writeIfChanged(filepath.Join(postDir, ymd+"-"+b.ID+".html"), buf.Bytes(), 0644); err != nil {
		return err
	}

	if len(html) > 0 {
		mirrorDir := filepath.Join(r.opts.OutputDir, "_mirror")
		if r.opts.ByYear {
			mirrorDir = filepath.Join(mirrorDir, year)
			if err := os.MkdirAll(mirrorDir, 0755); err != nil {
				return err
			}
		}
		if err := writeIfChanged(filepath.Join(mirrorDir, b.ID+".html"), html, 0644); err != nil {
			return err
		}
	}

	return nil
}

func (r *jekyllRenderer) Finalize() error {
	return nil
}
