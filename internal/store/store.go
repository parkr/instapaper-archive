package store

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// WriteStatus describes the outcome of a store write operation.
type WriteStatus int

const (
	// StatusWritten indicates the file was created or updated.
	StatusWritten WriteStatus = iota
	// StatusUnchanged indicates the file was skipped or already matched.
	StatusUnchanged
	// StatusConflict indicates an existing file differed and was preserved.
	StatusConflict
)

// String returns a human-readable label for the write status.
func (s WriteStatus) String() string {
	switch s {
	case StatusWritten:
		return "written"
	case StatusUnchanged:
		return "unchanged"
	case StatusConflict:
		return "conflict"
	default:
		return fmt.Sprintf("WriteStatus(%d)", int(s))
	}
}

// Store manages canonical v2 bookmark files laid out as:
//
//	<dir>/bookmarks/<id>.json
//	<dir>/bookmarks/<id>.html
//
// Store methods are safe for concurrent use across distinct bookmark IDs.
type Store struct {
	dir string
}

// New returns a Store rooted at dir.
func New(dir string) *Store {
	return &Store{dir: dir}
}

// Dir returns the root directory of the store.
func (s *Store) Dir() string {
	return s.dir
}

// BookmarksDir returns the path to the bookmarks subdirectory.
func (s *Store) BookmarksDir() string {
	return filepath.Join(s.dir, "bookmarks")
}

// Init creates the bookmarks subdirectory if it does not already exist.
func (s *Store) Init() error {
	return os.MkdirAll(s.BookmarksDir(), 0755)
}

// MetadataPath validates id and returns the path to its JSON metadata file.
func (s *Store) MetadataPath(id string) (string, error) {
	if err := ValidateID(id); err != nil {
		return "", err
	}
	return filepath.Join(s.BookmarksDir(), id+".json"), nil
}

// HTMLPath validates id and returns the path to its HTML archive file.
func (s *Store) HTMLPath(id string) (string, error) {
	if err := ValidateID(id); err != nil {
		return "", err
	}
	return filepath.Join(s.BookmarksDir(), id+".html"), nil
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

func checkExistingSchemaVersion(path string, existing []byte) error {
	var header struct {
		SchemaVersion int `json:"schema_version"`
	}
	if err := json.Unmarshal(existing, &header); err == nil && header.SchemaVersion > CurrentSchemaVersion {
		return fmt.Errorf("cannot overwrite %s: schema_version %d is newer than supported version %d", path, header.SchemaVersion, CurrentSchemaVersion)
	}
	return nil
}

func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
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
	if err := syncDir(filepath.Dir(path)); err != nil {
		return err
	}
	return nil
}

func (s *Store) writePreserveExisting(path string, data []byte, overwrite bool, validateExisting func(path string, existing []byte) error) (WriteStatus, error) {
	existing, err := os.ReadFile(path)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			return StatusUnchanged, err
		}
		if err := s.Init(); err != nil {
			return StatusUnchanged, err
		}
		if err := writeFileAtomic(path, data, 0644); err != nil {
			return StatusUnchanged, err
		}
		return StatusWritten, nil
	}
	if validateExisting != nil {
		if err := validateExisting(path, existing); err != nil {
			return StatusUnchanged, err
		}
	}
	if bytes.Equal(existing, data) {
		return StatusUnchanged, nil
	}
	if !overwrite {
		return StatusConflict, nil
	}
	if err := writeFileAtomic(path, data, 0644); err != nil {
		return StatusUnchanged, err
	}
	return StatusWritten, nil
}

// WriteMetadata atomically writes normalized metadata for b when missing or changed.
// It refuses to overwrite an existing file with a schema_version newer than CurrentSchemaVersion.
func (s *Store) WriteMetadata(b Bookmark) (WriteStatus, error) {
	path, err := s.MetadataPath(b.ID)
	if err != nil {
		return StatusUnchanged, err
	}
	data, err := MarshalBookmark(b)
	if err != nil {
		return StatusUnchanged, err
	}
	existing, err := os.ReadFile(path)
	if err == nil {
		if err := checkExistingSchemaVersion(path, existing); err != nil {
			return StatusUnchanged, err
		}
		if bytes.Equal(existing, data) {
			return StatusUnchanged, nil
		}
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return StatusUnchanged, err
	}
	if errors.Is(err, os.ErrNotExist) {
		if err := s.Init(); err != nil {
			return StatusUnchanged, err
		}
	}
	if err := writeFileAtomic(path, data, 0644); err != nil {
		return StatusUnchanged, err
	}
	return StatusWritten, nil
}

// WriteMetadataPreserveExisting writes normalized metadata for b when missing,
// returns StatusUnchanged when identical, and reports StatusConflict without
// modifying an existing file when content differs and overwrite is false.
// It refuses to overwrite an existing file with a schema_version newer than
// CurrentSchemaVersion, even when overwrite is true.
func (s *Store) WriteMetadataPreserveExisting(b Bookmark, overwrite bool) (WriteStatus, error) {
	path, err := s.MetadataPath(b.ID)
	if err != nil {
		return StatusUnchanged, err
	}
	data, err := MarshalBookmark(b)
	if err != nil {
		return StatusUnchanged, err
	}
	return s.writePreserveExisting(path, data, overwrite, checkExistingSchemaVersion)
}

// WriteHTMLOnce writes html for id only if the HTML file does not already exist
// or is empty (zero bytes). Empty html is skipped and returns StatusUnchanged.
func (s *Store) WriteHTMLOnce(id string, html []byte) (WriteStatus, error) {
	path, err := s.HTMLPath(id)
	if err != nil {
		return StatusUnchanged, err
	}
	if len(html) == 0 {
		return StatusUnchanged, nil
	}
	info, err := os.Stat(path)
	if err == nil {
		if info.IsDir() {
			return StatusUnchanged, fmt.Errorf("%s is a directory", path)
		}
		if info.Size() > 0 {
			return StatusUnchanged, nil
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return StatusUnchanged, err
	}
	if errors.Is(err, os.ErrNotExist) {
		if err := s.Init(); err != nil {
			return StatusUnchanged, err
		}
	}
	if err := writeFileAtomic(path, html, 0644); err != nil {
		return StatusUnchanged, err
	}
	return StatusWritten, nil
}

// WriteHTMLPreserveExisting writes html for id when missing, returns
// StatusUnchanged for empty or identical content, and reports StatusConflict
// without modifying an existing file when content differs and overwrite is false.
func (s *Store) WriteHTMLPreserveExisting(id string, html []byte, overwrite bool) (WriteStatus, error) {
	path, err := s.HTMLPath(id)
	if err != nil {
		return StatusUnchanged, err
	}
	if len(html) == 0 {
		return StatusUnchanged, nil
	}
	return s.writePreserveExisting(path, html, overwrite, nil)
}

// HasHTML reports whether a non-empty HTML file exists for id.
func (s *Store) HasHTML(id string) (bool, error) {
	path, err := s.HTMLPath(id)
	if err != nil {
		return false, err
	}
	info, err := os.Stat(path)
	if err == nil {
		if info.IsDir() {
			return false, fmt.Errorf("%s is a directory", path)
		}
		return info.Size() > 0, nil
	}
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return false, err
}

// ReadMetadata reads and decodes the metadata file for id, verifying that the
// record's schema_version is within [1, CurrentSchemaVersion] and its ID matches
// the filename.
func (s *Store) ReadMetadata(id string) (Bookmark, error) {
	path, err := s.MetadataPath(id)
	if err != nil {
		return Bookmark{}, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return Bookmark{}, err
	}
	var b Bookmark
	if err := json.Unmarshal(data, &b); err != nil {
		return Bookmark{}, fmt.Errorf("parse bookmark %s: %w", path, err)
	}
	if b.SchemaVersion < 1 {
		return Bookmark{}, fmt.Errorf("bookmark %s has invalid schema_version %d (must be >= 1)", path, b.SchemaVersion)
	}
	if b.SchemaVersion > CurrentSchemaVersion {
		return Bookmark{}, fmt.Errorf("bookmark %s has unsupported schema_version %d (max supported %d)", path, b.SchemaVersion, CurrentSchemaVersion)
	}
	if b.ID != id {
		return Bookmark{}, fmt.Errorf("bookmark %s has id %q, expected %q to match filename", path, b.ID, id)
	}
	return b, nil
}

// ReadHTML reads the archived HTML for id. If the file does not exist or is
// empty (zero bytes), it returns (nil, false, nil).
func (s *Store) ReadHTML(id string) ([]byte, bool, error) {
	path, err := s.HTMLPath(id)
	if err != nil {
		return nil, false, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, false, nil
		}
		return nil, false, err
	}
	if len(data) == 0 {
		return nil, false, nil
	}
	return data, true, nil
}

// List reads all bookmark metadata files in the bookmarks directory and returns
// them sorted by SavedAt ascending, then ID ascending. A missing bookmarks
// directory returns (nil, nil).
func (s *Store) List() ([]Bookmark, error) {
	entries, err := os.ReadDir(s.BookmarksDir())
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}

	var bookmarks []Bookmark
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if strings.HasPrefix(name, ".") || !strings.HasSuffix(name, ".json") {
			continue
		}
		id := strings.TrimSuffix(name, ".json")
		b, err := s.ReadMetadata(id)
		if err != nil {
			return nil, err
		}
		bookmarks = append(bookmarks, b)
	}

	sort.Slice(bookmarks, func(i, j int) bool {
		if bookmarks[i].SavedAt != bookmarks[j].SavedAt {
			return bookmarks[i].SavedAt < bookmarks[j].SavedAt
		}
		return bookmarks[i].ID < bookmarks[j].ID
	})

	return bookmarks, nil
}

// URLIndex returns a map of non-empty bookmark URLs to canonical IDs.
// When multiple bookmarks share a URL, numeric BookmarkID (> 0) entries are
// preferred over synthetic entries, with ties broken by lexicographically
// smaller ID.
func (s *Store) URLIndex() (map[string]string, error) {
	bookmarks, err := s.List()
	if err != nil {
		return nil, err
	}
	index := make(map[string]string, len(bookmarks))
	chosen := make(map[string]Bookmark, len(bookmarks))
	for _, b := range bookmarks {
		if b.URL == "" {
			continue
		}
		prev, ok := chosen[b.URL]
		if !ok || preferBookmark(b, prev) {
			chosen[b.URL] = b
			index[b.URL] = b.ID
		}
	}
	return index, nil
}

func preferBookmark(candidate, current Bookmark) bool {
	candNumeric := candidate.BookmarkID > 0
	currNumeric := current.BookmarkID > 0
	if candNumeric != currNumeric {
		return candNumeric
	}
	return candidate.ID < current.ID
}
