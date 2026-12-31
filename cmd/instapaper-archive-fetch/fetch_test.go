package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/gomodule/oauth1/oauth"
	"github.com/ochronus/instapaper-go-client/instapaper"
	"github.com/parkr/instapaper-archive/v2/internal/store"
)

func newTestClient(t *testing.T, handler http.Handler) (instapaper.Client, *httptest.Server) {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/oauth/access_token", func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprint(w, "oauth_token=tok&oauth_token_secret=sec")
	})
	if handler != nil {
		mux.Handle("/", handler)
	}
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)

	client := instapaper.Client{
		OAuthClient: oauth.Client{
			SignatureMethod: oauth.HMACSHA1,
			Credentials: oauth.Credentials{
				Token:  "client-id",
				Secret: "client-secret",
			},
			TokenRequestURI: server.URL + "/oauth/access_token",
		},
		Username: "test@example.com",
		Password: "secret",
		BaseURL:  server.URL,
	}
	if err := client.Authenticate(); err != nil {
		t.Fatalf("client.Authenticate() failed: %v", err)
	}
	return client, server
}

func writeCSVFile(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "export.csv")
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatalf("write CSV: %v", err)
	}
	return path
}

func writeJSON(t *testing.T, w http.ResponseWriter, v any) {
	t.Helper()
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(v); err != nil {
		t.Errorf("encode JSON: %v", err)
	}
}

func TestFetchArchive_FullInitialFetch(t *testing.T) {
	dir := t.TempDir()
	csvPath := writeCSVFile(t, strings.Join([]string{
		"URL,Title,Selection,Folder,Timestamp",
		"https://example.com/article,CSV Title,CSV selection,Reading List,1700000001",
		"https://example.com/csv-only,CSV Only Title,Only note,Archive,1690000000",
	}, "\n")+"\n")

	mux := http.NewServeMux()
	mux.HandleFunc("/folders/list", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(t, w, []instapaper.Folder{
			{ID: "42", Title: "Reading List", Slug: "reading-list"},
		})
	})
	mux.HandleFunc("/bookmarks/list", func(w http.ResponseWriter, r *http.Request) {
		var resp instapaper.BookmarkListResponse
		bm := instapaper.Bookmark{
			ID:                1001,
			Hash:              "hash1001",
			Title:             "API Article Title",
			URL:               "https://example.com/article",
			Description:       "API description",
			Time:              1700000064, // float32-rounded timestamp
			Progress:          0.5,
			ProgressTimestamp: 1700000200,
			PrivateSource:     "email",
		}
		switch r.FormValue("folder_id") {
		case "42", instapaper.FolderIDUnread, instapaper.FolderIDStarred:
			resp.Bookmarks = []instapaper.Bookmark{bm}
		case instapaper.FolderIDArchive:
			resp.Bookmarks = nil
		default:
			t.Errorf("unexpected folder_id %q", r.FormValue("folder_id"))
		}
		writeJSON(t, w, resp)
	})
	mux.HandleFunc("/bookmarks/get_text", func(w http.ResponseWriter, r *http.Request) {
		if r.FormValue("bookmark_id") != "1001" {
			t.Errorf("unexpected bookmark_id %q", r.FormValue("bookmark_id"))
		}
		_, _ = io.WriteString(w, "<html><body><p>Full article text</p></body></html>")
	})
	mux.HandleFunc("/bookmarks/1001/highlights", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(t, w, []map[string]any{
			{
				"highlight_id": 501,
				"bookmark_id":  1001,
				"text":         "Highlighted sentence",
				"note":         "My note",
				"time":         1700000300,
				"position":     12,
			},
			{
				"highlight_id": 502,
				"bookmark_id":  1001,
				"text":         "Second highlight",
				"time":         1700000400.5,
				"position":     24,
			},
		})
	})

	client, _ := newTestClient(t, mux)
	report, err := fetchArchive(client, fetchOptions{
		Directory:     dir,
		ExportCSVFile: csvPath,
		Workers:       2,
		LogOut:        io.Discard,
	})
	if err != nil {
		t.Fatalf("fetchArchive failed: %v", err)
	}

	if report.Bookmarks != 2 {
		t.Fatalf("Bookmarks = %d, want 2", report.Bookmarks)
	}
	if report.MetadataWritten != 2 {
		t.Fatalf("MetadataWritten = %d, want 2", report.MetadataWritten)
	}
	if report.HTMLWritten != 1 {
		t.Fatalf("HTMLWritten = %d, want 1", report.HTMLWritten)
	}
	if report.HTMLSkipped != 0 {
		t.Fatalf("HTMLSkipped = %d, want 0", report.HTMLSkipped)
	}

	st := store.New(dir)

	// Verify numeric bookmark merged CSV and API fields cleanly.
	got, err := st.ReadMetadata("1001")
	if err != nil {
		t.Fatalf("ReadMetadata(1001): %v", err)
	}
	if got.Title != "API Article Title" {
		t.Errorf("Title = %q, want %q", got.Title, "API Article Title")
	}
	if got.Selection != "CSV selection" {
		t.Errorf("Selection = %q, want %q", got.Selection, "CSV selection")
	}
	if got.SavedAt != 1700000001 {
		t.Errorf("SavedAt = %d, want exact CSV time 1700000001", got.SavedAt)
	}
	if !got.Starred {
		t.Errorf("Starred = false, want true")
	}
	if got.Description != "API description" {
		t.Errorf("Description = %q, want %q", got.Description, "API description")
	}
	if got.Progress != 0.5 || got.ProgressTimestamp != 1700000200 || got.PrivateSource != "email" {
		t.Errorf("unexpected API progress/source fields: %+v", got)
	}
	wantFolders := []store.Folder{
		{Title: "Reading List", Slug: "reading-list"},
		{Title: "Unread", Slug: "unread"},
	}
	if !reflect.DeepEqual(got.Folders, wantFolders) {
		t.Errorf("Folders = %+v, want %+v", got.Folders, wantFolders)
	}
	wantHighlights := []store.Highlight{
		{ID: 501, Text: "Highlighted sentence", Note: "My note", Time: 1700000300, Position: 12},
		{ID: 502, Text: "Second highlight", Time: 1700000400, Position: 24},
	}
	if !reflect.DeepEqual(got.Highlights, wantHighlights) {
		t.Errorf("Highlights = %+v, want %+v", got.Highlights, wantHighlights)
	}

	html, ok, err := st.ReadHTML("1001")
	if err != nil || !ok {
		t.Fatalf("ReadHTML(1001) = (%q, %v, %v), want present HTML", string(html), ok, err)
	}
	if string(html) != "<html><body><p>Full article text</p></body></html>" {
		t.Errorf("HTML = %q, unexpected content", string(html))
	}

	// Ensure synthetic duplicate was removed for the API-matched URL.
	mergedHashPath, _ := st.MetadataPath(store.URLHashID("https://example.com/article"))
	if _, err := os.Stat(mergedHashPath); !os.IsNotExist(err) {
		t.Fatalf("expected no synthetic duplicate at %s, stat err=%v", mergedHashPath, err)
	}

	// Verify CSV-only bookmark was written under its URL hash ID.
	csvOnlyID := store.URLHashID("https://example.com/csv-only")
	csvOnly, err := st.ReadMetadata(csvOnlyID)
	if err != nil {
		t.Fatalf("ReadMetadata(%s): %v", csvOnlyID, err)
	}
	if csvOnly.Title != "CSV Only Title" || csvOnly.Selection != "Only note" || csvOnly.SavedAt != 1690000000 {
		t.Errorf("unexpected csv-only metadata: %+v", csvOnly)
	}
	if !reflect.DeepEqual(csvOnly.Folders, []store.Folder{{Title: "Archive"}}) {
		t.Errorf("csv-only Folders = %+v, want Archive", csvOnly.Folders)
	}
}

func TestFetchArchive_IncrementalResyncSkipsGetText(t *testing.T) {
	dir := t.TempDir()
	st := store.New(dir)

	initial := store.Bookmark{
		ID:         "2002",
		BookmarkID: 2002,
		Hash:       "h2002",
		URL:        "https://example.com/existing",
		Title:      "Old Title",
		Selection:  "Saved CSV selection",
		SavedAt:    1700000001,
		Highlights: []store.Highlight{
			{ID: 1, Text: "Old highlight", Position: 1},
		},
	}
	if _, err := st.WriteMetadata(initial); err != nil {
		t.Fatalf("WriteMetadata: %v", err)
	}
	if _, err := st.WriteHTMLOnce("2002", []byte("<p>Cached HTML</p>")); err != nil {
		t.Fatalf("WriteHTMLOnce: %v", err)
	}

	var getTextHits atomic.Int64
	mux := http.NewServeMux()
	mux.HandleFunc("/folders/list", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(t, w, []instapaper.Folder{})
	})
	mux.HandleFunc("/bookmarks/list", func(w http.ResponseWriter, r *http.Request) {
		var resp instapaper.BookmarkListResponse
		if r.FormValue("folder_id") == instapaper.FolderIDUnread {
			resp.Bookmarks = []instapaper.Bookmark{
				{
					ID:    2002,
					Hash:  "h2002",
					URL:   "https://example.com/existing",
					Title: "Updated Title",
					Time:  1700000064, // within 300s of 1700000001; exact SavedAt should be kept
				},
			}
		}
		writeJSON(t, w, resp)
	})
	mux.HandleFunc("/bookmarks/get_text", func(w http.ResponseWriter, r *http.Request) {
		getTextHits.Add(1)
		http.Error(w, "should not be called", http.StatusInternalServerError)
	})
	mux.HandleFunc("/bookmarks/2002/highlights", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(t, w, []instapaper.Highlight{
			{ID: 1, BookmarkID: 2002, Text: "Old highlight", Position: 1},
			{ID: 2, BookmarkID: 2002, Text: "New highlight", Position: 2},
		})
	})

	client, _ := newTestClient(t, mux)
	report, err := fetchArchive(client, fetchOptions{
		Directory: dir,
		Workers:   2,
		LogOut:    io.Discard,
	})
	if err != nil {
		t.Fatalf("fetchArchive failed: %v", err)
	}
	if getTextHits.Load() != 0 {
		t.Fatalf("/bookmarks/get_text hit count = %d, want 0", getTextHits.Load())
	}
	if report.HTMLSkipped != 1 || report.HTMLWritten != 0 || report.MetadataWritten != 1 {
		t.Fatalf("unexpected report: %+v", report)
	}

	got, err := st.ReadMetadata("2002")
	if err != nil {
		t.Fatalf("ReadMetadata(2002): %v", err)
	}
	if got.Title != "Updated Title" {
		t.Errorf("Title = %q, want %q", got.Title, "Updated Title")
	}
	if got.Selection != "Saved CSV selection" {
		t.Errorf("Selection = %q, want preserved selection", got.Selection)
	}
	if got.SavedAt != 1700000001 {
		t.Errorf("SavedAt = %d, want preserved exact 1700000001", got.SavedAt)
	}
	if len(got.Highlights) != 2 || got.Highlights[1].Text != "New highlight" {
		t.Errorf("Highlights = %+v, want 2 highlights including new one", got.Highlights)
	}
}

func TestFetchArchive_URLIndexPreservationForAgedOutBookmark(t *testing.T) {
	dir := t.TempDir()
	st := store.New(dir)

	existingHighlights := []store.Highlight{
		{ID: 77, Text: "Kept highlight", Position: 5},
	}
	existing := store.Bookmark{
		ID:                "1234",
		BookmarkID:        1234,
		Hash:              "h1234",
		URL:               "https://example.com/aged-out",
		Title:             "Old Title",
		Description:       "Saved API description",
		Selection:         "Old selection",
		Starred:           true,
		Progress:          0.75,
		ProgressTimestamp: 1700000123,
		PrivateSource:     "api",
		SavedAt:           1680000001,
		Highlights:        existingHighlights,
	}
	if _, err := st.WriteMetadata(existing); err != nil {
		t.Fatalf("WriteMetadata: %v", err)
	}
	if _, err := st.WriteHTMLOnce("1234", []byte("<p>Existing HTML</p>")); err != nil {
		t.Fatalf("WriteHTMLOnce: %v", err)
	}

	csvPath := writeCSVFile(t, strings.Join([]string{
		"URL,Title,Selection,Folder,Timestamp",
		"https://example.com/aged-out,CSV Updated Title,Updated CSV selection,Archive,1680000001",
	}, "\n")+"\n")

	mux := http.NewServeMux()
	mux.HandleFunc("/folders/list", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(t, w, []instapaper.Folder{})
	})
	mux.HandleFunc("/bookmarks/list", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(t, w, instapaper.BookmarkListResponse{})
	})
	mux.HandleFunc("/bookmarks/1234/highlights", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(t, w, []instapaper.Highlight{
			{ID: 77, BookmarkID: 1234, Text: "Kept highlight", Position: 5},
		})
	})

	client, _ := newTestClient(t, mux)
	_, err := fetchArchive(client, fetchOptions{
		Directory:     dir,
		ExportCSVFile: csvPath,
		Workers:       1,
		LogOut:        io.Discard,
	})
	if err != nil {
		t.Fatalf("fetchArchive failed: %v", err)
	}

	shaPath, _ := st.MetadataPath(store.URLHashID("https://example.com/aged-out"))
	if _, err := os.Stat(shaPath); !os.IsNotExist(err) {
		t.Fatalf("expected no synthetic file %s, stat err=%v", shaPath, err)
	}

	got, err := st.ReadMetadata("1234")
	if err != nil {
		t.Fatalf("ReadMetadata(1234): %v", err)
	}
	if got.BookmarkID != 1234 {
		t.Errorf("BookmarkID = %d, want 1234", got.BookmarkID)
	}
	if got.Description != "Saved API description" {
		t.Errorf("Description = %q, want preserved description", got.Description)
	}
	if !reflect.DeepEqual(got.Highlights, existingHighlights) {
		t.Errorf("Highlights = %+v, want %+v", got.Highlights, existingHighlights)
	}
	if got.Title != "CSV Updated Title" || got.Selection != "Updated CSV selection" {
		t.Errorf("CSV updates missing: %+v", got)
	}
	if !got.Starred || got.Hash != "h1234" || got.Progress != 0.75 || got.ProgressTimestamp != 1700000123 || got.PrivateSource != "api" {
		t.Errorf("API fields not preserved: %+v", got)
	}
}

func TestFetchArchive_TransientHighlightsErrorPreservesExistingHighlights(t *testing.T) {
	dir := t.TempDir()
	st := store.New(dir)

	wantHighlights := []store.Highlight{
		{ID: 9, Text: "Important highlight", Position: 3},
	}
	if _, err := st.WriteMetadata(store.Bookmark{
		ID:         "1234",
		BookmarkID: 1234,
		URL:        "https://example.com/hl",
		Title:      "Before",
		Highlights: wantHighlights,
	}); err != nil {
		t.Fatalf("WriteMetadata: %v", err)
	}
	if _, err := st.WriteHTMLOnce("1234", []byte("<p>Body</p>")); err != nil {
		t.Fatalf("WriteHTMLOnce: %v", err)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/folders/list", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(t, w, []instapaper.Folder{})
	})
	mux.HandleFunc("/bookmarks/list", func(w http.ResponseWriter, r *http.Request) {
		var resp instapaper.BookmarkListResponse
		if r.FormValue("folder_id") == instapaper.FolderIDUnread {
			resp.Bookmarks = []instapaper.Bookmark{
				{ID: 1234, URL: "https://example.com/hl", Title: "After"},
			}
		}
		writeJSON(t, w, resp)
	})
	mux.HandleFunc("/bookmarks/1234/highlights", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = io.WriteString(w, `[{"type":"error","error_code":1500,"message":"temporary error"}]`)
	})

	client, _ := newTestClient(t, mux)
	_, err := fetchArchive(client, fetchOptions{
		Directory: dir,
		Workers:   1,
		LogOut:    io.Discard,
	})
	if err == nil {
		t.Fatal("expected error for transient highlights failure, got nil")
	}

	got, readErr := st.ReadMetadata("1234")
	if readErr != nil {
		t.Fatalf("ReadMetadata(1234): %v", readErr)
	}
	if !reflect.DeepEqual(got.Highlights, wantHighlights) {
		t.Fatalf("Highlights = %+v, want preserved %+v", got.Highlights, wantHighlights)
	}
	if got.Title != "After" {
		t.Errorf("Title = %q, want %q", got.Title, "After")
	}
}

func TestFetchArchive_TransientGetTextErrorWritesMetadataAndHighlights(t *testing.T) {
	dir := t.TempDir()
	st := store.New(dir)

	mux := http.NewServeMux()
	mux.HandleFunc("/folders/list", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(t, w, []instapaper.Folder{})
	})
	mux.HandleFunc("/bookmarks/list", func(w http.ResponseWriter, r *http.Request) {
		var resp instapaper.BookmarkListResponse
		if r.FormValue("folder_id") == instapaper.FolderIDUnread {
			resp.Bookmarks = []instapaper.Bookmark{
				{ID: 3003, URL: "https://example.com/transient-text", Title: "Transient Text"},
			}
		}
		writeJSON(t, w, resp)
	})
	mux.HandleFunc("/bookmarks/get_text", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = io.WriteString(w, `[{"type":"error","error_code":1500,"message":"backend down"}]`)
	})
	mux.HandleFunc("/bookmarks/3003/highlights", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(t, w, []instapaper.Highlight{
			{ID: 30, BookmarkID: 3003, Text: "Still saved", Position: 1},
		})
	})

	client, _ := newTestClient(t, mux)
	_, err := fetchArchive(client, fetchOptions{
		Directory: dir,
		Workers:   1,
		LogOut:    io.Discard,
	})
	if err == nil {
		t.Fatal("expected error for transient GetText failure, got nil")
	}

	got, readErr := st.ReadMetadata("3003")
	if readErr != nil {
		t.Fatalf("ReadMetadata(3003): %v", readErr)
	}
	if len(got.Highlights) != 1 || got.Highlights[0].Text != "Still saved" {
		t.Errorf("Highlights = %+v, want saved highlight", got.Highlights)
	}
	hasHTML, htmlErr := st.HasHTML("3003")
	if htmlErr != nil {
		t.Fatalf("HasHTML(3003): %v", htmlErr)
	}
	if hasHTML {
		t.Fatal("expected no HTML file on transient GetText error")
	}
}

func TestFetchArchive_PermanentNoTextErrorsSucceedWithoutHTML(t *testing.T) {
	tests := []struct {
		name string
		code int
		msg  string
	}{
		{name: "ErrTextGen", code: instapaper.ErrTextGen, msg: "cannot generate text"},
		{name: "ErrDomainNotSupported", code: instapaper.ErrDomainNotSupported, msg: "domain opted out"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			st := store.New(dir)

			mux := http.NewServeMux()
			mux.HandleFunc("/folders/list", func(w http.ResponseWriter, r *http.Request) {
				writeJSON(t, w, []instapaper.Folder{})
			})
			mux.HandleFunc("/bookmarks/list", func(w http.ResponseWriter, r *http.Request) {
				var resp instapaper.BookmarkListResponse
				if r.FormValue("folder_id") == instapaper.FolderIDUnread {
					resp.Bookmarks = []instapaper.Bookmark{
						{ID: 4004, URL: "https://example.com/no-text", Title: "No Text"},
					}
				}
				writeJSON(t, w, resp)
			})
			mux.HandleFunc("/bookmarks/get_text", func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusBadRequest)
				_, _ = fmt.Fprintf(w, `[{"type":"error","error_code":%d,"message":%q}]`, tc.code, tc.msg)
			})
			mux.HandleFunc("/bookmarks/4004/highlights", func(w http.ResponseWriter, r *http.Request) {
				writeJSON(t, w, []instapaper.Highlight{})
			})

			client, _ := newTestClient(t, mux)
			_, err := fetchArchive(client, fetchOptions{
				Directory: dir,
				Workers:   1,
				LogOut:    io.Discard,
			})
			if err != nil {
				t.Fatalf("expected nil error for %s (%d), got: %v", tc.name, tc.code, err)
			}

			hasHTML, htmlErr := st.HasHTML("4004")
			if htmlErr != nil {
				t.Fatalf("HasHTML(4004): %v", htmlErr)
			}
			if hasHTML {
				t.Fatalf("expected no HTML file for %s", tc.name)
			}
			if _, err := st.ReadMetadata("4004"); err != nil {
				t.Fatalf("expected metadata to be written for %s: %v", tc.name, err)
			}
		})
	}
}

func TestFetchArchive_DroppedConnectionRecoversPanic(t *testing.T) {
	client, server := newTestClient(t, nil)
	server.Close()

	_, err := fetchArchive(client, fetchOptions{
		Directory: t.TempDir(),
		Workers:   1,
		LogOut:    io.Discard,
	})
	if err == nil {
		t.Fatal("expected error for dropped connection, got nil")
	}

	_, authErr := callWithPanicRecovery(func() (struct{}, error) {
		return struct{}{}, client.Authenticate()
	})
	if authErr == nil {
		t.Fatal("expected error from Authenticate against closed server, got nil")
	}
}

func TestFetchArchive_RefusesNewerSchemaVersion(t *testing.T) {
	dir := t.TempDir()
	st := store.New(dir)
	if err := st.Init(); err != nil {
		t.Fatalf("Init: %v", err)
	}
	path, err := st.MetadataPath("5005")
	if err != nil {
		t.Fatalf("MetadataPath: %v", err)
	}
	newer := `{"schema_version":999,"id":"5005","url":"https://example.com/future","title":"Future"}`
	if err := os.WriteFile(path, []byte(newer), 0644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/folders/list", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(t, w, []instapaper.Folder{})
	})
	mux.HandleFunc("/bookmarks/list", func(w http.ResponseWriter, r *http.Request) {
		var resp instapaper.BookmarkListResponse
		if r.FormValue("folder_id") == instapaper.FolderIDUnread {
			resp.Bookmarks = []instapaper.Bookmark{
				{ID: 5005, URL: "https://example.com/future", Title: "Old"},
			}
		}
		writeJSON(t, w, resp)
	})

	client, _ := newTestClient(t, mux)
	_, err = fetchArchive(client, fetchOptions{
		Directory: dir,
		Workers:   1,
		LogOut:    io.Discard,
	})
	if err == nil || !strings.Contains(err.Error(), "schema_version") {
		t.Fatalf("expected schema_version error, got: %v", err)
	}

	after, readErr := os.ReadFile(path)
	if readErr != nil {
		t.Fatalf("ReadFile: %v", readErr)
	}
	if string(after) != newer {
		t.Fatalf("newer schema file was modified:\ngot:  %s\nwant: %s", string(after), newer)
	}
}

func TestFetchArchive_CSVShortRowReturnsRowNumberError(t *testing.T) {
	tests := []struct {
		name    string
		content string
		want    string
	}{
		{
			name:    "without header",
			content: "https://example.com/bad,Only Two\n",
			want:    "csv row 1 has 2 columns",
		},
		{
			name:    "with header",
			content: "URL,Title,Selection,Folder,Timestamp\nhttps://example.com/bad,Only Two\n",
			want:    "line 2",
		},
	}

	client, _ := newTestClient(t, http.NewServeMux())
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			csvPath := writeCSVFile(t, tc.content)
			_, err := fetchArchive(client, fetchOptions{
				Directory:     t.TempDir(),
				ExportCSVFile: csvPath,
				Workers:       1,
				LogOut:        io.Discard,
			})
			if err == nil {
				t.Fatal("expected error for short CSV row, got nil")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("expected error containing %q, got: %v", tc.want, err)
			}
		})
	}
}

func TestValidateAuthEnvAndEmail(t *testing.T) {
	tests := []struct {
		name         string
		clientID     string
		clientSecret string
		email        string
		wantErr      string
	}{
		{name: "valid", clientID: "id", clientSecret: "secret", email: "user@example.com"},
		{name: "missing client ID", clientSecret: "secret", email: "user@example.com", wantErr: "INSTAPAPER_CLIENT_ID"},
		{name: "whitespace client ID", clientID: "  ", clientSecret: "secret", email: "user@example.com", wantErr: "INSTAPAPER_CLIENT_ID"},
		{name: "missing client secret", clientID: "id", email: "user@example.com", wantErr: "INSTAPAPER_CLIENT_SECRET"},
		{name: "missing email", clientID: "id", clientSecret: "secret", wantErr: "-email"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := validateAuthEnvAndEmail(tc.clientID, tc.clientSecret, tc.email)
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("expected nil error, got %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("expected error containing %q, got %v", tc.wantErr, err)
			}
		})
	}
}

func TestValidateClientConfig(t *testing.T) {
	tests := []struct {
		name         string
		clientID     string
		clientSecret string
		email        string
		password     string
		wantErr      string
	}{
		{name: "valid", clientID: "id", clientSecret: "secret", email: "user@example.com", password: "pw"},
		{name: "missing client ID", clientSecret: "secret", email: "user@example.com", password: "pw", wantErr: "INSTAPAPER_CLIENT_ID"},
		{name: "missing client secret", clientID: "id", email: "user@example.com", password: "pw", wantErr: "INSTAPAPER_CLIENT_SECRET"},
		{name: "missing email", clientID: "id", clientSecret: "secret", password: "pw", wantErr: "-email"},
		{name: "missing password", clientID: "id", clientSecret: "secret", email: "user@example.com", wantErr: "password"},
		{name: "whitespace password", clientID: "id", clientSecret: "secret", email: "user@example.com", password: " \n ", wantErr: "password"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := validateClientConfig(tc.clientID, tc.clientSecret, tc.email, tc.password)
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("expected nil error, got %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("expected error containing %q, got %v", tc.wantErr, err)
			}
		})
	}
}
