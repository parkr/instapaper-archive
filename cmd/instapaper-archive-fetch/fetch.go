package main

import (
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/ochronus/instapaper-go-client/instapaper"
	"github.com/parkr/instapaper-archive/v2/internal/store"
)

type fetchOptions struct {
	Directory     string
	ExportCSVFile string
	Workers       int
	LogOut        io.Writer
}

type fetchReport struct {
	Bookmarks         int
	MetadataWritten   int
	MetadataUnchanged int
	HTMLWritten       int
	HTMLSkipped       int
}

type pendingBookmark struct {
	bookmark           store.Bookmark
	fromAPI            bool
	hasExactCSVTime    bool
	storedSyntheticIDs []string
}

// callWithPanicRecovery catches panics from the pinned instapaper-go-client,
// which dereferences res.Body when res == nil on network errors.
func callWithPanicRecovery[T any](fn func() (T, error)) (result T, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("panic calling Instapaper API: %v", r)
		}
	}()
	return fn()
}

func isPermanentNoTextError(err error) bool {
	var apiErr *instapaper.APIError
	if !errors.As(err, &apiErr) {
		return false
	}
	return apiErr.ErrorCode == instapaper.ErrTextGen || apiErr.ErrorCode == instapaper.ErrDomainNotSupported
}

func isInvalidBookmarkIDError(err error) bool {
	var apiErr *instapaper.APIError
	if !errors.As(err, &apiErr) {
		return false
	}
	return apiErr.ErrorCode == instapaper.ErrInvalidBookmarkID
}

func appendUnique(dst []string, val string) []string {
	for _, existing := range dst {
		if existing == val {
			return dst
		}
	}
	return append(dst, val)
}

func mergeHighlights(base, extra []store.Highlight) []store.Highlight {
	if len(extra) == 0 {
		return base
	}
	if len(base) == 0 {
		return append([]store.Highlight(nil), extra...)
	}
	out := append([]store.Highlight(nil), base...)
	seen := make(map[int]bool, len(out))
	for _, h := range out {
		if h.ID != 0 {
			seen[h.ID] = true
		}
	}
	for _, h := range extra {
		if h.ID != 0 && seen[h.ID] {
			continue
		}
		if h.ID != 0 {
			seen[h.ID] = true
		}
		out = append(out, h)
	}
	return out
}

func abs64(v int64) int64 {
	if v < 0 {
		return -v
	}
	return v
}

func parseHighlightTime(n json.Number) int64 {
	if n == "" {
		return 0
	}
	if v, err := n.Int64(); err == nil {
		return v
	}
	if f, err := n.Float64(); err == nil {
		return int64(f)
	}
	return 0
}

func convertHighlights(in []instapaper.Highlight) []store.Highlight {
	if len(in) == 0 {
		return nil
	}
	out := make([]store.Highlight, len(in))
	for i, h := range in {
		out[i] = store.Highlight{
			ID:       h.ID,
			Text:     h.Text,
			Note:     h.Note,
			Time:     parseHighlightTime(h.Time),
			Position: h.Position,
		}
	}
	return out
}

func loadCSVExport(path string, urlIndex map[string]string, byID map[string]*pendingBookmark) error {
	csvFile, err := os.Open(path)
	if err != nil {
		return err
	}
	defer csvFile.Close()

	records, err := csv.NewReader(csvFile).ReadAll()
	if err != nil {
		return err
	}
	if len(records) == 0 {
		return nil
	}

	for i, row := range records {
		if len(row) == 0 {
			continue
		}
		if i == 0 && row[0] == "URL" {
			continue
		}
		if len(row) < 5 {
			return fmt.Errorf("csv row %d has %d columns, expected at least 5", i+1, len(row))
		}
		rawURL := row[0]
		id, ok := urlIndex[rawURL]
		if !ok {
			id = store.URLHashID(rawURL)
		}

		entry, exists := byID[id]
		if !exists {
			entry = &pendingBookmark{
				bookmark: store.Bookmark{
					ID:  id,
					URL: rawURL,
				},
			}
			byID[id] = entry
		}
		entry.bookmark.URL = rawURL
		entry.bookmark.Title = row[1]
		entry.bookmark.Selection = row[2]
		if row[4] != "" {
			if unix, err := strconv.ParseInt(row[4], 10, 64); err == nil && unix > 0 {
				entry.bookmark.SavedAt = unix
				entry.hasExactCSVTime = true
			}
		}
		if strings.TrimSpace(row[3]) != "" {
			entry.bookmark.Folders = append(entry.bookmark.Folders, store.Folder{Title: row[3]})
		}
	}
	return nil
}

func mergeCSVEntry(dst, src *pendingBookmark) {
	if dst.bookmark.Selection == "" && src.bookmark.Selection != "" {
		dst.bookmark.Selection = src.bookmark.Selection
	}
	if !dst.hasExactCSVTime && src.hasExactCSVTime && src.bookmark.SavedAt > 0 {
		dst.bookmark.SavedAt = src.bookmark.SavedAt
		dst.hasExactCSVTime = true
	}
	if len(src.bookmark.Folders) > 0 {
		dst.bookmark.Folders = append(dst.bookmark.Folders, src.bookmark.Folders...)
	}
	if dst.bookmark.Title == "" && src.bookmark.Title != "" {
		dst.bookmark.Title = src.bookmark.Title
	}
}

func fetchArchive(client instapaper.Client, opts fetchOptions) (fetchReport, error) {
	logOut := opts.LogOut
	if logOut == nil {
		logOut = os.Stderr
	}
	logger := log.New(logOut, "", log.LstdFlags)

	st := store.New(opts.Directory)
	urlIndex, err := st.URLIndex()
	if err != nil {
		return fetchReport{}, fmt.Errorf("building URL index for %q: %w", opts.Directory, err)
	}

	byID := map[string]*pendingBookmark{}
	if opts.ExportCSVFile != "" {
		if err := loadCSVExport(opts.ExportCSVFile, urlIndex, byID); err != nil {
			return fetchReport{}, fmt.Errorf("reading CSV export %q: %w", opts.ExportCSVFile, err)
		}
	}

	folderService := instapaper.FolderService{Client: client}
	bookmarkService := instapaper.BookmarkService{Client: client}
	highlightService := instapaper.HighlightService{Client: client}

	folders, err := callWithPanicRecovery(func() ([]instapaper.Folder, error) {
		return folderService.List()
	})
	if err != nil {
		return fetchReport{}, fmt.Errorf("listing folders: %w", err)
	}
	folders = append(folders,
		instapaper.Folder{ID: instapaper.FolderIDUnread, Title: "Unread", Slug: "unread"},
		instapaper.Folder{ID: instapaper.FolderIDStarred, Title: "Starred", Slug: "starred"},
		instapaper.Folder{ID: instapaper.FolderIDArchive, Title: "Archive", Slug: "archive"},
	)

	for _, folder := range folders {
		resp, err := callWithPanicRecovery(func() (*instapaper.BookmarkListResponse, error) {
			return bookmarkService.List(instapaper.BookmarkListRequestParams{
				Limit:  500,
				Folder: folder.ID.String(),
			})
		})
		if err != nil {
			return fetchReport{}, fmt.Errorf("listing bookmarks in folder %q: %w", folder.ID.String(), err)
		}
		for _, bm := range resp.Bookmarks {
			var id string
			switch {
			case bm.ID > 0:
				id = strconv.Itoa(bm.ID)
			case urlIndex[bm.URL] != "":
				id = urlIndex[bm.URL]
			default:
				id = store.URLHashID(bm.URL)
			}

			entry, exists := byID[id]
			if !exists {
				entry = &pendingBookmark{
					bookmark: store.Bookmark{
						ID:  id,
						URL: bm.URL,
					},
				}
				byID[id] = entry
			}

			// If an earlier CSV-only entry was stored under a synthetic ID (from urlIndex or URLHashID),
			// merge it into the canonical numeric entry and remove the duplicate.
			var candidatePrevIDs []string
			if prevID := urlIndex[bm.URL]; prevID != "" && prevID != id {
				candidatePrevIDs = appendUnique(candidatePrevIDs, prevID)
			}
			if hashID := store.URLHashID(bm.URL); hashID != id {
				candidatePrevIDs = appendUnique(candidatePrevIDs, hashID)
			}
			if bm.ID > 0 {
				for _, prevID := range candidatePrevIDs {
					entry.storedSyntheticIDs = appendUnique(entry.storedSyntheticIDs, prevID)
				}
			}
			for _, prevID := range candidatePrevIDs {
				if prev, ok := byID[prevID]; ok && !prev.fromAPI {
					mergeCSVEntry(entry, prev)
					delete(byID, prevID)
				}
			}

			entry.fromAPI = true
			entry.bookmark.BookmarkID = bm.ID
			entry.bookmark.Hash = bm.Hash
			entry.bookmark.URL = bm.URL
			entry.bookmark.Description = bm.Description
			entry.bookmark.Progress = float64(bm.Progress)
			entry.bookmark.ProgressTimestamp = bm.ProgressTimestamp
			entry.bookmark.PrivateSource = bm.PrivateSource
			if bm.Title != "" {
				entry.bookmark.Title = bm.Title
			}
			if !entry.hasExactCSVTime && bm.Time > 0 {
				entry.bookmark.SavedAt = int64(bm.Time)
			}
			if bm.Starred == "1" || strings.EqualFold(bm.Starred, "true") || folder.ID == instapaper.FolderIDStarred {
				entry.bookmark.Starred = true
			}
			if folder.ID != instapaper.FolderIDStarred {
				entry.bookmark.Folders = append(entry.bookmark.Folders, store.Folder{
					Title: folder.Title,
					Slug:  folder.Slug,
				})
			}
		}
	}

	jobs := make([]*pendingBookmark, 0, len(byID))
	for _, entry := range byID {
		jobs = append(jobs, entry)
	}
	sort.Slice(jobs, func(i, j int) bool {
		return jobs[i].bookmark.ID < jobs[j].bookmark.ID
	})

	report := fetchReport{Bookmarks: len(jobs)}
	if len(jobs) == 0 {
		return report, nil
	}

	numWorkers := opts.Workers
	if numWorkers < 1 {
		numWorkers = 1
	}

	logger.Printf("fetching %d bookmarks with %d workers", len(jobs), numWorkers)

	jobCh := make(chan *pendingBookmark)
	var mu sync.Mutex
	var errs []error
	var wg sync.WaitGroup

	wg.Add(numWorkers)
	for i := 0; i < numWorkers; i++ {
		go func() {
			defer wg.Done()
			for entry := range jobCh {
				delta, err := processBookmark(st, bookmarkService, highlightService, logger, entry)
				mu.Lock()
				report.MetadataWritten += delta.MetadataWritten
				report.MetadataUnchanged += delta.MetadataUnchanged
				report.HTMLWritten += delta.HTMLWritten
				report.HTMLSkipped += delta.HTMLSkipped
				if err != nil {
					errs = append(errs, err)
				}
				mu.Unlock()
			}
		}()
	}

	for _, entry := range jobs {
		jobCh <- entry
	}
	close(jobCh)
	wg.Wait()

	return report, errors.Join(errs...)
}

func processBookmark(
	st *store.Store,
	bookmarkService instapaper.BookmarkService,
	highlightService instapaper.HighlightService,
	logger *log.Logger,
	entry *pendingBookmark,
) (fetchReport, error) {
	var delta fetchReport
	var errs []error
	id := entry.bookmark.ID

	existing, err := st.ReadMetadata(id)
	hasExisting := true
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			hasExisting = false
		} else {
			return delta, fmt.Errorf("reading existing metadata for bookmark %s: %w", id, err)
		}
	}

	var fallbackHighlights []store.Highlight
	if hasExisting {
		fallbackHighlights = existing.Highlights
		if entry.bookmark.Selection == "" {
			entry.bookmark.Selection = existing.Selection
		}
		if strings.TrimSpace(entry.bookmark.Title) == "" && existing.Title != "" {
			entry.bookmark.Title = existing.Title
		}
		if len(entry.bookmark.Folders) == 0 {
			entry.bookmark.Folders = append([]store.Folder(nil), existing.Folders...)
		} else if !entry.fromAPI {
			slugByTitle := make(map[string]string, len(existing.Folders))
			for _, f := range existing.Folders {
				titleKey := strings.ToLower(strings.TrimSpace(f.Title))
				slug := strings.TrimSpace(f.Slug)
				if titleKey != "" && slug != "" {
					if _, ok := slugByTitle[titleKey]; !ok {
						slugByTitle[titleKey] = slug
					}
				}
			}
			for i, f := range entry.bookmark.Folders {
				if strings.TrimSpace(f.Slug) == "" {
					if slug, ok := slugByTitle[strings.ToLower(strings.TrimSpace(f.Title))]; ok {
						entry.bookmark.Folders[i].Slug = slug
					}
				}
			}
		}
		if !entry.fromAPI && existing.BookmarkID > 0 {
			entry.bookmark.BookmarkID = existing.BookmarkID
			entry.bookmark.Hash = existing.Hash
			entry.bookmark.Description = existing.Description
			entry.bookmark.Highlights = existing.Highlights
			entry.bookmark.Starred = existing.Starred
			entry.bookmark.Progress = existing.Progress
			entry.bookmark.ProgressTimestamp = existing.ProgressTimestamp
			entry.bookmark.PrivateSource = existing.PrivateSource
		}
		if !entry.hasExactCSVTime && existing.SavedAt > 0 && (entry.bookmark.SavedAt == 0 || abs64(entry.bookmark.SavedAt-existing.SavedAt) <= 300) {
			entry.bookmark.SavedAt = existing.SavedAt
		}
	}

	var cleanupSyntheticIDs []string
	migratedHTML := false
	for _, synID := range entry.storedSyntheticIDs {
		synMeta, synErr := st.ReadMetadata(synID)
		if synErr != nil {
			if errors.Is(synErr, os.ErrNotExist) {
				continue
			}
			return delta, fmt.Errorf("reading synthetic metadata %s for bookmark %s: %w", synID, id, synErr)
		}
		if synMeta.BookmarkID != 0 {
			continue
		}

		if entry.bookmark.Selection == "" && synMeta.Selection != "" {
			entry.bookmark.Selection = synMeta.Selection
		}
		if strings.TrimSpace(entry.bookmark.Title) == "" && synMeta.Title != "" {
			entry.bookmark.Title = synMeta.Title
		}
		if !entry.hasExactCSVTime && synMeta.SavedAt > 0 && (entry.bookmark.SavedAt == 0 || abs64(entry.bookmark.SavedAt-synMeta.SavedAt) <= 300) {
			entry.bookmark.SavedAt = synMeta.SavedAt
		}
		if len(entry.bookmark.Folders) == 0 {
			entry.bookmark.Folders = append([]store.Folder(nil), synMeta.Folders...)
		} else if len(synMeta.Folders) > 0 {
			entry.bookmark.Folders = append(append([]store.Folder(nil), entry.bookmark.Folders...), synMeta.Folders...)
		}
		entry.bookmark.Starred = entry.bookmark.Starred || synMeta.Starred
		fallbackHighlights = mergeHighlights(fallbackHighlights, synMeta.Highlights)

		synHTML, hasSynHTML, htmlErr := st.ReadHTML(synID)
		if htmlErr != nil {
			return delta, fmt.Errorf("reading synthetic HTML %s for bookmark %s: %w", synID, id, htmlErr)
		}
		if hasSynHTML {
			status, writeErr := st.WriteHTMLOnce(id, synHTML)
			if writeErr != nil {
				return delta, fmt.Errorf("copying synthetic HTML %s to bookmark %s: %w", synID, id, writeErr)
			}
			if status == store.StatusWritten {
				delta.HTMLWritten++
				migratedHTML = true
			}
		}

		cleanupSyntheticIDs = append(cleanupSyntheticIDs, synID)
		logger.Printf("[%s] merged synthetic record %s", id, synID)
	}

	if entry.bookmark.BookmarkID > 0 {
		if !migratedHTML {
			hasHTML, err := st.HasHTML(id)
			if err != nil {
				return delta, fmt.Errorf("checking HTML for bookmark %s: %w", id, err)
			}
			if hasHTML {
				delta.HTMLSkipped++
			} else {
				fullText, err := callWithPanicRecovery(func() (string, error) {
					return bookmarkService.GetText(entry.bookmark.BookmarkID)
				})
				if err != nil {
					logger.Printf("[%s] error fetching text: %v", id, err)
					if !isPermanentNoTextError(err) && !(!entry.fromAPI && isInvalidBookmarkIDError(err)) {
						errs = append(errs, fmt.Errorf("fetching text for bookmark %s: %w", id, err))
					}
				} else {
					status, writeErr := st.WriteHTMLOnce(id, []byte(fullText))
					if writeErr != nil {
						errs = append(errs, fmt.Errorf("writing HTML for bookmark %s: %w", id, writeErr))
					} else if status == store.StatusWritten {
						delta.HTMLWritten++
					}
				}
			}
		}

		highlights, err := callWithPanicRecovery(func() ([]instapaper.Highlight, error) {
			return highlightService.List(entry.bookmark.BookmarkID)
		})
		if err != nil {
			logger.Printf("[%s] error fetching highlights: %v", id, err)
			if len(fallbackHighlights) > 0 {
				entry.bookmark.Highlights = fallbackHighlights
			}
			if !(!entry.fromAPI && isInvalidBookmarkIDError(err)) {
				errs = append(errs, fmt.Errorf("fetching highlights for bookmark %s: %w", id, err))
			}
		} else {
			entry.bookmark.Highlights = convertHighlights(highlights)
		}
	}

	status, err := st.WriteMetadata(entry.bookmark)
	if err != nil {
		errs = append(errs, fmt.Errorf("writing metadata for bookmark %s: %w", id, err))
	} else {
		switch status {
		case store.StatusWritten:
			delta.MetadataWritten++
		case store.StatusUnchanged:
			delta.MetadataUnchanged++
		}
	}

	if err == nil && len(errs) == 0 && len(cleanupSyntheticIDs) > 0 {
		for _, synID := range cleanupSyntheticIDs {
			removedAll := true
			for _, pathFn := range []func(string) (string, error){st.MetadataPath, st.HTMLPath} {
				path, pathErr := pathFn(synID)
				if pathErr != nil {
					removedAll = false
					errs = append(errs, fmt.Errorf("resolving synthetic file path for %s: %w", synID, pathErr))
					continue
				}
				if rmErr := os.Remove(path); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
					removedAll = false
					errs = append(errs, fmt.Errorf("removing synthetic file %s: %w", path, rmErr))
				}
			}
			if removedAll {
				logger.Printf("[%s] removed synthetic record %s after merging", id, synID)
			}
		}
	}

	return delta, errors.Join(errs...)
}
