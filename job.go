package main

import (
	"errors"
	"fmt"
	"log"
	"os"

	"github.com/ochronus/instapaper-go-client/instapaper"
)

type OutputWriter interface {
	Preflight() error
	Write(bookmarkData) error
}

type partialOutputWriter interface {
	WritePartial(bookmark bookmarkData, textOK, highlightsOK bool) error
}

type InstapaperBookmarkDownloadJob struct {
	APIClient        *instapaper.Client
	BookmarkService  *instapaper.BookmarkService
	HighlightService *instapaper.HighlightService
	Directory        string
	BookmarkData     *bookmarkData
	OutputWriter     OutputWriter
}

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

func (j *InstapaperBookmarkDownloadJob) Process() error {
	log.Printf("[%s] data: %s", j.BookmarkData.GetID(), j.BookmarkData)
	textOK, highlightsOK := true, true
	var errs []error
	if j.BookmarkData.Bookmark != nil && j.BookmarkData.Bookmark.ID > 0 {
		// Fill out what we can.
		var err error
		j.BookmarkData.FullText, err = callWithPanicRecovery(func() (string, error) {
			return j.BookmarkService.GetText(j.BookmarkData.Bookmark.ID)
		})
		if err != nil {
			log.Printf("[%s] error fetching full text: %v", j.BookmarkData.GetID(), err)
			if !isPermanentNoTextError(err) {
				textOK = false
				errs = append(errs, fmt.Errorf("fetching full text for bookmark %s: %w", j.BookmarkData.GetID(), err))
			}
		}
		j.BookmarkData.Highlights, err = callWithPanicRecovery(func() ([]instapaper.Highlight, error) {
			return j.HighlightService.List(j.BookmarkData.Bookmark.ID)
		})
		if err != nil {
			log.Printf("[%s] error fetching highlights: %v", j.BookmarkData.GetID(), err)
			highlightsOK = false
			errs = append(errs, fmt.Errorf("fetching highlights for bookmark %s: %w", j.BookmarkData.GetID(), err))
		}
	}
	var writeErr error
	if textOK && highlightsOK {
		writeErr = j.OutputWriter.Write(*j.BookmarkData)
	} else if pw, ok := j.OutputWriter.(partialOutputWriter); ok {
		writeErr = pw.WritePartial(*j.BookmarkData, textOK, highlightsOK)
	}
	if writeErr != nil {
		log.Printf("[%s] error writing: %v", j.BookmarkData.GetID(), writeErr)
		errs = append(errs, writeErr)
	}
	if len(errs) == 0 {
		log.Printf("[%s] archived bookmark", j.BookmarkData.GetID())
	}
	return errors.Join(errs...)
}

func fileExists(filename string) bool {
	_, err := os.Stat(filename)
	return !errors.Is(err, os.ErrNotExist)
}
