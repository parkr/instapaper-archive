package store

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode"
)

// CurrentSchemaVersion is the latest supported bookmark metadata schema version.
const CurrentSchemaVersion = 1

// Folder represents an Instapaper folder associated with a bookmark.
type Folder struct {
	Title string `json:"title,omitempty"`
	Slug  string `json:"slug,omitempty"`
}

// Highlight represents a saved highlight/note on a bookmark.
type Highlight struct {
	ID       int    `json:"id"`
	Text     string `json:"text"`
	Note     string `json:"note,omitempty"`
	Time     int64  `json:"time,omitempty"`
	Position int    `json:"position"`
}

// Bookmark is the canonical v2 metadata record stored in bookmarks/<id>.json.
type Bookmark struct {
	SchemaVersion     int         `json:"schema_version"`
	ID                string      `json:"id"`
	BookmarkID        int         `json:"bookmark_id,omitempty"`
	Hash              string      `json:"hash,omitempty"`
	URL               string      `json:"url"`
	Title             string      `json:"title,omitempty"`
	Description       string      `json:"description,omitempty"`
	Selection         string      `json:"selection,omitempty"`
	Folders           []Folder    `json:"folders,omitempty"`
	Starred           bool        `json:"starred,omitempty"`
	Progress          float64     `json:"progress,omitempty"`
	ProgressTimestamp int64       `json:"progress_timestamp,omitempty"`
	SavedAt           int64       `json:"saved_at,omitempty"`
	SavedAtRFC3339    string      `json:"saved_at_rfc3339,omitempty"`
	PrivateSource     string      `json:"private_source,omitempty"`
	Highlights        []Highlight `json:"highlights,omitempty"`
}

// URLHashID returns a deterministic synthetic bookmark ID derived from rawURL.
func URLHashID(rawURL string) string {
	sum := sha256.Sum256([]byte(rawURL))
	return "sha-" + hex.EncodeToString(sum[:])[:10]
}

// ValidateID ensures id is safe to use as a single filename stem inside the bookmarks directory.
func ValidateID(id string) error {
	if id == "" {
		return errors.New("bookmark ID must not be empty")
	}
	if id == "." || id == ".." {
		return fmt.Errorf("bookmark ID %q must not be a relative path segment", id)
	}
	if strings.ContainsRune(id, '/') || strings.ContainsRune(id, '\\') || strings.ContainsRune(id, filepath.Separator) {
		return fmt.Errorf("bookmark ID %q must not contain path separators", id)
	}
	for _, r := range id {
		if unicode.IsControl(r) {
			return fmt.Errorf("bookmark ID %q must not contain control characters", id)
		}
	}
	return nil
}

// Normalized returns a canonicalized copy of b without mutating caller slices.
func (b Bookmark) Normalized() Bookmark {
	out := b
	out.SchemaVersion = CurrentSchemaVersion
	if out.SavedAt > 0 {
		out.SavedAtRFC3339 = time.Unix(out.SavedAt, 0).UTC().Format(time.RFC3339)
	} else {
		out.SavedAtRFC3339 = ""
	}
	out.Folders = normalizeFolders(b.Folders)
	out.Highlights = normalizeHighlights(b.Highlights)
	return out
}

func normalizeFolders(in []Folder) []Folder {
	if len(in) == 0 {
		return nil
	}

	var withSlug []Folder
	var titleOnly []Folder
	for _, f := range in {
		f.Title = strings.TrimSpace(f.Title)
		f.Slug = strings.TrimSpace(f.Slug)
		if f.Title == "" && f.Slug == "" {
			continue
		}
		if f.Slug != "" {
			withSlug = append(withSlug, f)
		} else {
			titleOnly = append(titleOnly, f)
		}
	}
	if len(withSlug) == 0 && len(titleOnly) == 0 {
		return nil
	}

	sort.Slice(withSlug, func(i, j int) bool {
		li, lj := strings.ToLower(withSlug[i].Slug), strings.ToLower(withSlug[j].Slug)
		if li != lj {
			return li < lj
		}
		if withSlug[i].Slug != withSlug[j].Slug {
			return withSlug[i].Slug < withSlug[j].Slug
		}
		ti, tj := strings.ToLower(withSlug[i].Title), strings.ToLower(withSlug[j].Title)
		if ti != tj {
			return ti < tj
		}
		return withSlug[i].Title < withSlug[j].Title
	})
	sort.Slice(titleOnly, func(i, j int) bool {
		ti, tj := strings.ToLower(titleOnly[i].Title), strings.ToLower(titleOnly[j].Title)
		if ti != tj {
			return ti < tj
		}
		return titleOnly[i].Title < titleOnly[j].Title
	})

	result := make([]Folder, 0, len(withSlug)+len(titleOnly))
	bySlug := make(map[string]int, len(withSlug))
	byTitle := make(map[string]int, len(withSlug)+len(titleOnly))

	for _, f := range withSlug {
		slugKey := strings.ToLower(f.Slug)
		if idx, ok := bySlug[slugKey]; ok {
			if result[idx].Title == "" && f.Title != "" {
				result[idx].Title = f.Title
				titleKey := strings.ToLower(f.Title)
				if _, exists := byTitle[titleKey]; !exists {
					byTitle[titleKey] = idx
				}
			}
			continue
		}
		idx := len(result)
		result = append(result, f)
		bySlug[slugKey] = idx
		if f.Title != "" {
			titleKey := strings.ToLower(f.Title)
			if _, exists := byTitle[titleKey]; !exists {
				byTitle[titleKey] = idx
			}
		}
	}

	for _, f := range titleOnly {
		titleKey := strings.ToLower(f.Title)
		if _, ok := byTitle[titleKey]; ok {
			continue
		}
		idx := len(result)
		result = append(result, f)
		byTitle[titleKey] = idx
	}

	sort.Slice(result, func(i, j int) bool {
		if result[i].Slug != result[j].Slug {
			return result[i].Slug < result[j].Slug
		}
		return result[i].Title < result[j].Title
	})

	return result
}

func normalizeHighlights(in []Highlight) []Highlight {
	if len(in) == 0 {
		return nil
	}
	out := make([]Highlight, len(in))
	copy(out, in)
	sort.Slice(out, func(i, j int) bool {
		if out[i].Position != out[j].Position {
			return out[i].Position < out[j].Position
		}
		if out[i].ID != out[j].ID {
			return out[i].ID < out[j].ID
		}
		if out[i].Time != out[j].Time {
			return out[i].Time < out[j].Time
		}
		return out[i].Text < out[j].Text
	})
	return out
}

// MarshalBookmark normalizes b and encodes it as deterministic, indented JSON
// without HTML escaping and terminated by a trailing newline.
func MarshalBookmark(b Bookmark) ([]byte, error) {
	norm := b.Normalized()
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(norm); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
