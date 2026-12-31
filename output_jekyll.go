package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
)

type jekyllOutputWriter struct {
	Directory string
}

func (w jekyllOutputWriter) Preflight() error {
	if err := os.MkdirAll(w.Directory, 0755); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(w.Directory, "_posts"), 0755); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(w.Directory, "_data"), 0755); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(w.Directory, "_mirror"), 0755); err != nil {
		return err
	}
	return nil
}

func (w jekyllOutputWriter) Write(bookmark bookmarkData) error {
	return w.WritePartial(bookmark, true, true)
}

func (w jekyllOutputWriter) WritePartial(bookmark bookmarkData, textOK, highlightsOK bool) error {
	if err := w.writeJSONFile(bookmark); err != nil {
		log.Printf("[%s] error writing JSON: %v", bookmark.GetID(), err)
		return err
	}
	if textOK {
		if err := w.writeJekyllPost(bookmark); err != nil {
			log.Printf("[%s] error writing jekyll post: %v", bookmark.GetID(), err)
			return err
		}
		if err := w.writeTextFile(bookmark); err != nil {
			log.Printf("[%s] error writing text: %v", bookmark.GetID(), err)
			return err
		}
	}
	if highlightsOK {
		if err := w.writeHighlightsFile(bookmark); err != nil {
			log.Printf("[%s] error writing highlights: %v", bookmark.GetID(), err)
			return err
		}
	}
	return nil
}

func (w jekyllOutputWriter) writeJSONFile(bookmark bookmarkData) error {
	outputFilePath := filepath.Join(w.Directory, "_data", fmt.Sprintf("%s.json", bookmark.GetID()))
	exists, err := fileExists(outputFilePath)
	if err != nil {
		return err
	}
	if exists {
		return nil
	}
	data, err := json.MarshalIndent(bookmark, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(outputFilePath, data, 0644)
}

func (w jekyllOutputWriter) writeJekyllPost(bookmark bookmarkData) error {
	outputFilePath := filepath.Join(w.Directory, "_posts", fmt.Sprintf("%s-%s.html", bookmark.GetYYYYMMDD(), bookmark.GetID()))
	exists, err := fileExists(outputFilePath)
	if err != nil {
		return err
	}
	if exists {
		return nil
	}
	exists, err = hasExistingPostForID(filepath.Join(w.Directory, "_posts"), bookmark.GetID())
	if err != nil {
		return err
	}
	if exists {
		return nil
	}
	var buf bytes.Buffer
	buf.WriteString("---\n")
	buf.WriteString("archive_id: " + yamlString(bookmark.GetID()) + "\n")
	buf.WriteString("title: " + yamlString(bookmark.GetTitle()) + "\n")
	buf.WriteString("category: " + yamlString(bookmark.ContainingFolder) + "\n")
	buf.WriteString("---\n\n")
	if len(bookmark.FullText) > 0 {
		buf.WriteString("{% raw %}\n")
		buf.WriteString(escapeLiquidRaw(bookmark.FullText))
		buf.WriteString("\n")
		buf.WriteString("{% endraw %}\n")
	}
	return writeFileAtomic(outputFilePath, buf.Bytes(), 0644)
}

func (w jekyllOutputWriter) writeTextFile(bookmark bookmarkData) error {
	if len(bookmark.FullText) == 0 {
		return nil
	}

	outputFilePath := filepath.Join(w.Directory, "_mirror", fmt.Sprintf("%s.html", bookmark.GetID()))
	exists, err := fileExists(outputFilePath)
	if err != nil {
		return err
	}
	if exists {
		return nil
	}
	return writeFileAtomic(outputFilePath, []byte(bookmark.FullText), 0644)
}

func (w jekyllOutputWriter) writeHighlightsFile(bookmark bookmarkData) error {
	if len(bookmark.Highlights) <= 0 {
		return nil // no highlights
	}

	outputFilePath := filepath.Join(w.Directory, "_data", fmt.Sprintf("%s.highlights.json", bookmark.GetID()))
	exists, err := fileExists(outputFilePath)
	if err != nil {
		return err
	}
	if exists {
		return nil
	}
	data, err := json.MarshalIndent(bookmark.Highlights, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(outputFilePath, data, 0644)
}

func hasExistingPostForID(postsDir, id string) (bool, error) {
	entries, err := os.ReadDir(postsDir)
	if err != nil {
		return false, err
	}
	for _, entry := range entries {
		if !entry.IsDir() && isPostFilenameForID(entry.Name(), id) {
			return true, nil
		}
	}
	return false, nil
}

func isPostFilenameForID(name, id string) bool {
	// Match YYYY-MM-DD-<id>.html exactly without globbing.
	if len(name) != 10+1+len(id)+5 {
		return false
	}
	if name[10] != '-' || name[11:11+len(id)] != id || name[11+len(id):] != ".html" {
		return false
	}
	for i := 0; i < 10; i++ {
		if i == 4 || i == 7 {
			if name[i] != '-' {
				return false
			}
		} else if name[i] < '0' || name[i] > '9' {
			return false
		}
	}
	return true
}
