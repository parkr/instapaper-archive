package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/ochronus/instapaper-go-client/instapaper"
	"github.com/parkr/instapaper-archive/v2/internal/store"
)

type options struct {
	FromDir   string
	ToDir     string
	DryRun    bool
	Overwrite bool
	LogOut    io.Writer
}

type report struct {
	MetadataWritten   int
	MetadataUnchanged int
	HTMLWritten       int
	HTMLUnchanged     int
	Merged            int
	Conflicts         int
	Warnings          int
}

type v1BookmarkData struct {
	Bookmark           *instapaper.Bookmark
	BookmarkExportMeta *v1ExportMeta
	ContainingFolder   string
}

type v1ExportMeta struct {
	URL       string
	Title     string
	Selection string
	Folder    string
	Timestamp string
	Hash      string
}

type migratedRecord struct {
	bookmark        store.Bookmark
	html            []byte
	hasExactCSVTime bool
	stem            string
	mergedIntoDest  bool
}

func migrateV1(opts options) (report, error) {
	var rep report
	logOut := opts.LogOut
	if logOut == nil {
		logOut = io.Discard
	}

	if opts.FromDir == "" {
		return rep, errors.New("source directory must not be empty")
	}
	if opts.ToDir == "" {
		return rep, errors.New("destination directory must not be empty")
	}

	dataDir := filepath.Join(opts.FromDir, "_data")
	dataEntries, err := os.ReadDir(dataDir)
	if err != nil {
		return rep, fmt.Errorf("read v1 data directory %s: %w", dataDir, err)
	}

	mirrorDir := filepath.Join(opts.FromDir, "_mirror")
	mirrorEntries, err := os.ReadDir(mirrorDir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return rep, fmt.Errorf("read v1 mirror directory %s: %w", mirrorDir, err)
	}
	mirrorExists := err == nil

	dataStems := make(map[string]struct{})
	var highlightStems []string
	var bookmarkFiles []string

	for _, entry := range dataEntries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if strings.HasPrefix(name, ".") {
			continue
		}
		if strings.HasSuffix(name, ".highlights.json") {
			stem := strings.TrimSuffix(name, ".highlights.json")
			highlightStems = append(highlightStems, stem)
			continue
		}
		if strings.HasSuffix(name, ".json") {
			stem := strings.TrimSuffix(name, ".json")
			dataStems[stem] = struct{}{}
			bookmarkFiles = append(bookmarkFiles, name)
		}
	}

	sort.Strings(bookmarkFiles)

	records := make([]migratedRecord, 0, len(bookmarkFiles))
	for _, name := range bookmarkFiles {
		stem := strings.TrimSuffix(name, ".json")
		jsonPath := filepath.Join(dataDir, name)
		raw, err := readV1Bookmark(jsonPath)
		if err != nil {
			return rep, err
		}

		highlightsPath := filepath.Join(dataDir, stem+".highlights.json")
		highlights, err := readOptionalHighlights(highlightsPath)
		if err != nil {
			return rep, err
		}

		var html []byte
		if mirrorExists {
			mirrorPath := filepath.Join(mirrorDir, stem+".html")
			html, err = readOptionalHTML(mirrorPath)
			if err != nil {
				return rep, err
			}
		}

		b, hasExactCSVTime, err := convertV1Record(stem, raw, highlights)
		if err != nil {
			return rep, fmt.Errorf("convert %s: %w", jsonPath, err)
		}

		records = append(records, migratedRecord{
			bookmark:        b,
			html:            html,
			hasExactCSVTime: hasExactCSVTime,
			stem:            stem,
		})
	}

	var orphans []string
	for _, stem := range highlightStems {
		if _, ok := dataStems[stem]; !ok {
			orphans = append(orphans, filepath.Join("_data", stem+".highlights.json"))
		}
	}
	if mirrorExists {
		for _, entry := range mirrorEntries {
			if entry.IsDir() {
				continue
			}
			name := entry.Name()
			if strings.HasPrefix(name, ".") || !strings.HasSuffix(name, ".html") {
				continue
			}
			stem := strings.TrimSuffix(name, ".html")
			if _, ok := dataStems[stem]; !ok {
				orphans = append(orphans, filepath.Join("_mirror", name))
			}
		}
	}
	sort.Strings(orphans)
	for _, orphan := range orphans {
		fmt.Fprintf(logOut, "warning: orphan file without matching _data/<stem>.json: %s\n", orphan)
		rep.Warnings++
	}

	records = deduplicateByURL(records, logOut, &rep)

	st := store.New(opts.ToDir)
	destURLIndex, err := st.URLIndex()
	if err != nil {
		return rep, err
	}
	records, err = deduplicateAgainstDestination(st, records, destURLIndex, logOut, &rep)
	if err != nil {
		return rep, err
	}

	sort.Slice(records, func(i, j int) bool {
		return records[i].bookmark.ID < records[j].bookmark.ID
	})

	for _, rec := range records {
		if opts.DryRun {
			if err := dryRunWriteRecord(st, rec, opts.Overwrite, logOut, &rep); err != nil {
				return rep, err
			}
			continue
		}
		if err := writeRecord(st, rec, opts.Overwrite, logOut, &rep); err != nil {
			return rep, err
		}
	}

	return rep, nil
}

func readV1Bookmark(path string) (v1BookmarkData, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return v1BookmarkData{}, fmt.Errorf("read %s: %w", path, err)
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return v1BookmarkData{}, fmt.Errorf("invalid v1 bookmark file %s: empty file", path)
	}
	var data v1BookmarkData
	if err := json.Unmarshal(raw, &data); err != nil {
		return v1BookmarkData{}, fmt.Errorf("invalid v1 bookmark JSON in %s: %w", path, err)
	}
	if data.Bookmark == nil && data.BookmarkExportMeta == nil {
		return v1BookmarkData{}, fmt.Errorf("invalid v1 bookmark file %s: decoded to null or missing both Bookmark and BookmarkExportMeta", path)
	}
	return data, nil
}

func readOptionalHighlights(path string) ([]instapaper.Highlight, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("read highlights file %s: %w", path, err)
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil, fmt.Errorf("invalid highlights JSON in %s: empty file", path)
	}
	var highlights []instapaper.Highlight
	if err := json.Unmarshal(raw, &highlights); err != nil {
		return nil, fmt.Errorf("invalid highlights JSON in %s: %w", path, err)
	}
	return highlights, nil
}

func readOptionalHTML(path string) ([]byte, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("read mirror HTML file %s: %w", path, err)
	}
	if len(raw) == 0 {
		return nil, nil
	}
	return raw, nil
}

func convertV1Record(stem string, v1 v1BookmarkData, v1Highlights []instapaper.Highlight) (store.Bookmark, bool, error) {
	var b store.Bookmark

	if v1.Bookmark != nil && v1.Bookmark.URL != "" {
		b.URL = v1.Bookmark.URL
	} else if v1.BookmarkExportMeta != nil && v1.BookmarkExportMeta.URL != "" {
		b.URL = v1.BookmarkExportMeta.URL
	}

	if v1.Bookmark != nil && v1.Bookmark.ID > 0 {
		b.ID = strconv.Itoa(v1.Bookmark.ID)
		b.BookmarkID = v1.Bookmark.ID
	} else if b.URL != "" {
		b.ID = store.URLHashID(b.URL)
	} else {
		b.ID = stem
	}

	if err := store.ValidateID(b.ID); err != nil {
		return store.Bookmark{}, false, err
	}

	if v1.Bookmark != nil && v1.Bookmark.Hash != "" {
		b.Hash = v1.Bookmark.Hash
	} else if v1.BookmarkExportMeta != nil {
		b.Hash = v1.BookmarkExportMeta.Hash
	}

	if v1.Bookmark != nil && v1.Bookmark.Title != "" {
		b.Title = v1.Bookmark.Title
	} else if v1.BookmarkExportMeta != nil {
		b.Title = v1.BookmarkExportMeta.Title
	}

	if v1.Bookmark != nil {
		b.Description = v1.Bookmark.Description
		b.PrivateSource = v1.Bookmark.PrivateSource
		b.Progress = float64(v1.Bookmark.Progress)
		b.ProgressTimestamp = v1.Bookmark.ProgressTimestamp
		b.Starred = v1.Bookmark.Starred == "1" || strings.EqualFold(v1.Bookmark.Starred, "true")
	}

	if v1.BookmarkExportMeta != nil {
		b.Selection = v1.BookmarkExportMeta.Selection
	}

	hasExactCSVTime := false
	if v1.BookmarkExportMeta != nil && v1.BookmarkExportMeta.Timestamp != "" {
		if unix, err := strconv.ParseInt(v1.BookmarkExportMeta.Timestamp, 10, 64); err == nil && unix > 0 {
			b.SavedAt = unix
			hasExactCSVTime = true
		}
	}
	if !hasExactCSVTime && v1.Bookmark != nil && v1.Bookmark.Time > 0 {
		b.SavedAt = int64(v1.Bookmark.Time)
	}

	isSlug := v1.BookmarkExportMeta == nil
	if v1.ContainingFolder != "" {
		applyV1Folder(&b, v1.ContainingFolder, isSlug)
	}
	if v1.BookmarkExportMeta != nil && v1.BookmarkExportMeta.Folder != "" {
		applyV1Folder(&b, v1.BookmarkExportMeta.Folder, false)
	}

	if len(v1Highlights) > 0 {
		b.Highlights = make([]store.Highlight, 0, len(v1Highlights))
		for _, h := range v1Highlights {
			ts, err := parseHighlightTime(h.Time)
			if err != nil {
				return store.Bookmark{}, false, fmt.Errorf("highlight %d time %q: %w", h.ID, h.Time.String(), err)
			}
			b.Highlights = append(b.Highlights, store.Highlight{
				ID:       h.ID,
				Text:     h.Text,
				Note:     h.Note,
				Time:     ts,
				Position: h.Position,
			})
		}
	}

	return b.Normalized(), hasExactCSVTime, nil
}

func applyV1Folder(b *store.Bookmark, raw string, isSlug bool) {
	f := strings.TrimSpace(raw)
	if f == "" {
		return
	}
	switch strings.ToLower(f) {
	case "starred":
		b.Starred = true
		return
	case "unread":
		b.Folders = append(b.Folders, store.Folder{Title: "Unread", Slug: "unread"})
		return
	case "archive":
		b.Folders = append(b.Folders, store.Folder{Title: "Archive", Slug: "archive"})
		return
	}
	if isSlug {
		b.Folders = append(b.Folders, store.Folder{Slug: f})
	} else {
		b.Folders = append(b.Folders, store.Folder{Title: f})
	}
}

func parseHighlightTime(n json.Number) (int64, error) {
	s := strings.TrimSpace(n.String())
	if s == "" {
		return 0, nil
	}
	if i, err := n.Int64(); err == nil {
		return i, nil
	}
	f, err := n.Float64()
	if err != nil {
		return 0, err
	}
	return int64(f), nil
}

func deduplicateByURL(records []migratedRecord, logOut io.Writer, rep *report) []migratedRecord {
	byURL := make(map[string][]int)
	for i, rec := range records {
		if rec.bookmark.URL == "" {
			continue
		}
		byURL[rec.bookmark.URL] = append(byURL[rec.bookmark.URL], i)
	}

	dropped := make(map[int]bool)

	urls := make([]string, 0, len(byURL))
	for u := range byURL {
		urls = append(urls, u)
	}
	sort.Strings(urls)

	for _, u := range urls {
		idxs := byURL[u]
		if len(idxs) < 2 {
			continue
		}
		var numericIdxs, syntheticIdxs []int
		for _, idx := range idxs {
			if records[idx].bookmark.BookmarkID > 0 {
				numericIdxs = append(numericIdxs, idx)
			} else {
				syntheticIdxs = append(syntheticIdxs, idx)
			}
		}
		if len(numericIdxs) == 0 || len(syntheticIdxs) == 0 {
			continue
		}

		sort.Slice(numericIdxs, func(i, j int) bool {
			return records[numericIdxs[i]].bookmark.ID < records[numericIdxs[j]].bookmark.ID
		})
		sort.Slice(syntheticIdxs, func(i, j int) bool {
			return records[syntheticIdxs[i]].bookmark.ID < records[syntheticIdxs[j]].bookmark.ID
		})

		targetIdx := numericIdxs[0]
		for _, synIdx := range syntheticIdxs {
			mergeInto(&records[targetIdx], records[synIdx])
			dropped[synIdx] = true
			rep.Merged++
			fmt.Fprintf(logOut, "merged synthetic bookmark %s into numeric bookmark %s for URL %s\n",
				records[synIdx].bookmark.ID, records[targetIdx].bookmark.ID, u)
		}
	}

	out := make([]migratedRecord, 0, len(records)-len(dropped))
	for i, rec := range records {
		if dropped[i] {
			continue
		}
		rec.bookmark = rec.bookmark.Normalized()
		out = append(out, rec)
	}
	return out
}

func deduplicateAgainstDestination(st *store.Store, records []migratedRecord, destURLIndex map[string]string, logOut io.Writer, rep *report) ([]migratedRecord, error) {
	if len(destURLIndex) == 0 {
		return records, nil
	}

	destCache := make(map[string]store.Bookmark)
	out := make([]migratedRecord, 0, len(records))
	outByID := make(map[string]int, len(records))

	for _, rec := range records {
		targetRec := rec
		if rec.bookmark.BookmarkID == 0 && rec.bookmark.URL != "" {
			if destID, ok := destURLIndex[rec.bookmark.URL]; ok && destID != rec.bookmark.ID {
				destBM, cached := destCache[destID]
				if !cached {
					var err error
					destBM, err = st.ReadMetadata(destID)
					if err != nil {
						return nil, err
					}
					destCache[destID] = destBM
				}
				if destBM.BookmarkID > 0 {
					mergedBM := mergeBookmarkIntoExisting(destBM, rec.bookmark, rec.hasExactCSVTime)
					rep.Merged++
					fmt.Fprintf(logOut, "merged synthetic bookmark %s into destination numeric bookmark %s for URL %s\n",
						rec.bookmark.ID, destID, rec.bookmark.URL)

					if idx, exists := outByID[destID]; exists {
						out[idx].bookmark = mergeBookmarkIntoExisting(out[idx].bookmark, rec.bookmark, rec.hasExactCSVTime)
						if out[idx].bookmark.BookmarkID == 0 {
							out[idx].bookmark.BookmarkID = destBM.BookmarkID
						}
						if !out[idx].hasExactCSVTime && rec.hasExactCSVTime {
							out[idx].hasExactCSVTime = true
						}
						if len(out[idx].html) == 0 && len(rec.html) > 0 {
							out[idx].html = rec.html
						}
						out[idx].mergedIntoDest = true
						continue
					}

					targetRec = migratedRecord{
						bookmark:        mergedBM,
						html:            rec.html,
						hasExactCSVTime: rec.hasExactCSVTime,
						stem:            destID,
						mergedIntoDest:  true,
					}
				}
			}
		}

		if idx, exists := outByID[targetRec.bookmark.ID]; exists {
			if out[idx].mergedIntoDest {
				out[idx].bookmark = mergeBookmarkIntoExisting(out[idx].bookmark, targetRec.bookmark, targetRec.hasExactCSVTime)
			} else {
				out[idx].bookmark = mergeBookmarkIntoExisting(targetRec.bookmark, out[idx].bookmark, out[idx].hasExactCSVTime)
			}
			if !out[idx].hasExactCSVTime && targetRec.hasExactCSVTime {
				out[idx].hasExactCSVTime = true
			}
			if len(out[idx].html) == 0 && len(targetRec.html) > 0 {
				out[idx].html = targetRec.html
			}
			if targetRec.mergedIntoDest {
				out[idx].mergedIntoDest = true
			}
			continue
		}

		outByID[targetRec.bookmark.ID] = len(out)
		out = append(out, targetRec)
	}

	return out, nil
}

func abs64(n int64) int64 {
	if n < 0 {
		return -n
	}
	return n
}

func mergeBookmarkIntoExisting(existing, incoming store.Bookmark, incomingHasExactCSVTime bool) store.Bookmark {
	out := existing
	if out.BookmarkID == 0 && incoming.BookmarkID > 0 {
		out.BookmarkID = incoming.BookmarkID
	}
	if out.URL == "" && incoming.URL != "" {
		out.URL = incoming.URL
	}
	if out.Title == "" && incoming.Title != "" {
		out.Title = incoming.Title
	}
	if out.Description == "" && incoming.Description != "" {
		out.Description = incoming.Description
	}
	if out.Selection == "" && incoming.Selection != "" {
		out.Selection = incoming.Selection
	}
	if out.Hash == "" && incoming.Hash != "" {
		out.Hash = incoming.Hash
	}
	if out.PrivateSource == "" && incoming.PrivateSource != "" {
		out.PrivateSource = incoming.PrivateSource
	}
	if out.Progress == 0 && incoming.Progress != 0 {
		out.Progress = incoming.Progress
	}
	if out.ProgressTimestamp == 0 && incoming.ProgressTimestamp != 0 {
		out.ProgressTimestamp = incoming.ProgressTimestamp
	}
	out.Starred = out.Starred || incoming.Starred
	if incoming.SavedAt > 0 {
		if out.SavedAt == 0 || (incomingHasExactCSVTime && abs64(incoming.SavedAt-out.SavedAt) <= 300) {
			out.SavedAt = incoming.SavedAt
		}
	}
	if len(incoming.Folders) > 0 {
		folders := make([]store.Folder, 0, len(out.Folders)+len(incoming.Folders))
		folders = append(folders, out.Folders...)
		folders = append(folders, incoming.Folders...)
		out.Folders = folders
	}
	if len(incoming.Highlights) > 0 {
		out.Highlights = mergeHighlights(out.Highlights, incoming.Highlights)
	}
	return out.Normalized()
}

func mergeInto(target *migratedRecord, syn migratedRecord) {
	if target.bookmark.Selection == "" && syn.bookmark.Selection != "" {
		target.bookmark.Selection = syn.bookmark.Selection
	}
	if target.bookmark.Title == "" && syn.bookmark.Title != "" {
		target.bookmark.Title = syn.bookmark.Title
	}
	if target.bookmark.Description == "" && syn.bookmark.Description != "" {
		target.bookmark.Description = syn.bookmark.Description
	}
	if target.bookmark.Hash == "" && syn.bookmark.Hash != "" {
		target.bookmark.Hash = syn.bookmark.Hash
	}
	if target.bookmark.PrivateSource == "" && syn.bookmark.PrivateSource != "" {
		target.bookmark.PrivateSource = syn.bookmark.PrivateSource
	}
	if target.bookmark.Progress == 0 && syn.bookmark.Progress != 0 {
		target.bookmark.Progress = syn.bookmark.Progress
	}
	if target.bookmark.ProgressTimestamp == 0 && syn.bookmark.ProgressTimestamp != 0 {
		target.bookmark.ProgressTimestamp = syn.bookmark.ProgressTimestamp
	}
	target.bookmark.Starred = target.bookmark.Starred || syn.bookmark.Starred
	if !target.hasExactCSVTime && syn.hasExactCSVTime && syn.bookmark.SavedAt > 0 {
		target.bookmark.SavedAt = syn.bookmark.SavedAt
		target.hasExactCSVTime = true
	} else if target.bookmark.SavedAt == 0 && syn.bookmark.SavedAt > 0 {
		target.bookmark.SavedAt = syn.bookmark.SavedAt
		target.hasExactCSVTime = syn.hasExactCSVTime
	}
	if len(syn.bookmark.Folders) > 0 {
		target.bookmark.Folders = append(target.bookmark.Folders, syn.bookmark.Folders...)
	}
	if len(syn.bookmark.Highlights) > 0 {
		target.bookmark.Highlights = mergeHighlights(target.bookmark.Highlights, syn.bookmark.Highlights)
	}
	if len(target.html) == 0 && len(syn.html) > 0 {
		target.html = syn.html
	}
}

func mergeHighlights(existing, incoming []store.Highlight) []store.Highlight {
	out := make([]store.Highlight, len(existing))
	copy(out, existing)
	for _, h := range incoming {
		dup := false
		for _, e := range out {
			if h.ID > 0 && e.ID == h.ID {
				dup = true
				break
			}
			if h.ID == 0 && e.ID == 0 && e.Position == h.Position && e.Text == h.Text && e.Note == h.Note {
				dup = true
				break
			}
		}
		if !dup {
			out = append(out, h)
		}
	}
	return out
}

func prepareMetadata(st *store.Store, rec migratedRecord, overwrite bool) (existingMeta []byte, exists bool, candidate store.Bookmark, candidateData []byte, err error) {
	metaPath, err := st.MetadataPath(rec.bookmark.ID)
	if err != nil {
		return nil, false, store.Bookmark{}, nil, err
	}
	existingMeta, err = os.ReadFile(metaPath)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			return nil, false, store.Bookmark{}, nil, err
		}
		candidate = rec.bookmark.Normalized()
		candidateData, err = store.MarshalBookmark(candidate)
		return nil, false, candidate, candidateData, err
	}
	if err := checkExistingSchemaVersion(metaPath, existingMeta); err != nil {
		return nil, true, store.Bookmark{}, nil, err
	}
	if overwrite && !rec.mergedIntoDest {
		var existingBM store.Bookmark
		if err := json.Unmarshal(existingMeta, &existingBM); err != nil {
			return nil, true, store.Bookmark{}, nil, fmt.Errorf("parse existing bookmark %s: %w", metaPath, err)
		}
		candidate = mergeBookmarkIntoExisting(existingBM, rec.bookmark, rec.hasExactCSVTime)
	} else {
		candidate = rec.bookmark.Normalized()
	}
	candidateData, err = store.MarshalBookmark(candidate)
	return existingMeta, true, candidate, candidateData, err
}

func writeRecord(st *store.Store, rec migratedRecord, overwrite bool, logOut io.Writer, rep *report) error {
	existingMeta, exists, candidate, candidateData, err := prepareMetadata(st, rec, overwrite)
	if err != nil {
		return err
	}
	if !exists {
		status, err := st.WriteMetadataPreserveExisting(candidate, false)
		if err != nil {
			return err
		}
		switch status {
		case store.StatusWritten:
			rep.MetadataWritten++
		case store.StatusUnchanged:
			rep.MetadataUnchanged++
		}
	} else if bytes.Equal(existingMeta, candidateData) {
		rep.MetadataUnchanged++
	} else if !overwrite && !rec.mergedIntoDest {
		rep.Conflicts++
		fmt.Fprintf(logOut, "conflict: metadata differs for bookmark %s\n", rec.bookmark.ID)
	} else {
		status, err := st.WriteMetadataPreserveExisting(candidate, true)
		if err != nil {
			return err
		}
		switch status {
		case store.StatusWritten:
			rep.MetadataWritten++
		case store.StatusUnchanged:
			rep.MetadataUnchanged++
		case store.StatusConflict:
			rep.Conflicts++
			fmt.Fprintf(logOut, "conflict: metadata differs for bookmark %s\n", rec.bookmark.ID)
		}
	}

	if len(rec.html) > 0 {
		status, err := st.WriteHTMLPreserveExisting(rec.bookmark.ID, rec.html, overwrite)
		if err != nil {
			return err
		}
		switch status {
		case store.StatusWritten:
			rep.HTMLWritten++
		case store.StatusUnchanged:
			rep.HTMLUnchanged++
		case store.StatusConflict:
			rep.Conflicts++
			fmt.Fprintf(logOut, "conflict: HTML differs for bookmark %s\n", rec.bookmark.ID)
		}
	}
	return nil
}

func dryRunWriteRecord(st *store.Store, rec migratedRecord, overwrite bool, logOut io.Writer, rep *report) error {
	existingMeta, exists, _, candidateData, err := prepareMetadata(st, rec, overwrite)
	if err != nil {
		return err
	}
	if !exists {
		rep.MetadataWritten++
	} else if bytes.Equal(existingMeta, candidateData) {
		rep.MetadataUnchanged++
	} else if !overwrite && !rec.mergedIntoDest {
		rep.Conflicts++
		fmt.Fprintf(logOut, "conflict: metadata differs for bookmark %s\n", rec.bookmark.ID)
	} else {
		rep.MetadataWritten++
	}

	if len(rec.html) > 0 {
		htmlPath, err := st.HTMLPath(rec.bookmark.ID)
		if err != nil {
			return err
		}
		existingHTML, err := os.ReadFile(htmlPath)
		if err != nil {
			if !errors.Is(err, os.ErrNotExist) {
				return err
			}
			rep.HTMLWritten++
		} else if bytes.Equal(existingHTML, rec.html) {
			rep.HTMLUnchanged++
		} else if !overwrite {
			rep.Conflicts++
			fmt.Fprintf(logOut, "conflict: HTML differs for bookmark %s\n", rec.bookmark.ID)
		} else {
			rep.HTMLWritten++
		}
	}

	return nil
}

func checkExistingSchemaVersion(path string, existing []byte) error {
	var header struct {
		SchemaVersion int `json:"schema_version"`
	}
	if err := json.Unmarshal(existing, &header); err == nil && header.SchemaVersion > store.CurrentSchemaVersion {
		return fmt.Errorf("cannot overwrite %s: schema_version %d is newer than supported version %d", path, header.SchemaVersion, store.CurrentSchemaVersion)
	}
	return nil
}
