package main

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/ochronus/instapaper-go-client/instapaper"
)

func TestListBookmarksFromFolders_MergesAndAdds(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/oauth/access_token", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("oauth_token=tok&oauth_token_secret=sec"))
	})
	mux.HandleFunc("/bookmarks/list", func(w http.ResponseWriter, r *http.Request) {
		folderID := r.FormValue("folder_id")
		var resp instapaper.BookmarkListResponse
		switch folderID {
		case instapaper.FolderIDUnread:
			resp.Bookmarks = []instapaper.Bookmark{
				{
					ID:    101,
					Title: "Existing Bookmark Title",
					URL:   "https://example.com/existing",
					Hash:  "hash101",
					Time:  1700000000,
				},
			}
		case "42":
			resp.Bookmarks = []instapaper.Bookmark{
				{
					ID:    202,
					Title: "API Only Bookmark",
					URL:   "https://example.com/api-only",
					Hash:  "hash202",
					Time:  1700000100,
				},
			}
		default:
			t.Errorf("unexpected folder_id: %q", folderID)
		}
		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(resp); err != nil {
			t.Errorf("failed to encode response: %v", err)
		}
	})

	client, server, err := newTestInstapaperClient(testEmailAddress, testPassword, mux)
	if server != nil {
		defer server.Close()
	}
	if err != nil {
		t.Fatalf("failed to create test client: %v", err)
	}

	existingMeta := &bookmarkExportMeta{
		URL:       "https://example.com/existing",
		Title:     "CSV Title",
		Selection: "CSV Selection",
		Folder:    instapaper.FolderIDUnread,
		Timestamp: "1699999999",
	}
	bookmarks := map[string]*bookmarkData{
		existingMeta.URL: {
			BookmarkExportMeta: existingMeta,
			ContainingFolder:   "csv-folder",
		},
	}
	folders := []instapaper.Folder{
		{ID: instapaper.FolderIDUnread, Title: "Unread", Slug: "unread"},
		{ID: "42", Title: "Reading List", Slug: "reading-list"},
	}

	svc := instapaper.BookmarkService{Client: *client}
	if err := listBookmarksFromFolders(svc, folders, bookmarks); err != nil {
		t.Fatalf("listBookmarksFromFolders failed: %v", err)
	}

	if len(bookmarks) != 2 {
		t.Fatalf("expected 2 bookmarks, got %d", len(bookmarks))
	}

	existing := bookmarks["https://example.com/existing"]
	if existing == nil {
		t.Fatal("expected existing bookmark to remain in map")
	}
	if existing.BookmarkExportMeta != existingMeta {
		t.Fatalf("expected BookmarkExportMeta to be preserved, got %+v", existing.BookmarkExportMeta)
	}
	if existing.Bookmark == nil || existing.Bookmark.ID != 101 {
		t.Fatalf("expected API bookmark ID 101 to be attached, got %+v", existing.Bookmark)
	}
	if existing.ContainingFolder != "csv-folder" {
		t.Fatalf("expected ContainingFolder %q to be preserved, got %q", "csv-folder", existing.ContainingFolder)
	}

	apiOnly := bookmarks["https://example.com/api-only"]
	if apiOnly == nil {
		t.Fatal("expected API-only bookmark to be added to map")
	}
	if apiOnly.Bookmark == nil || apiOnly.Bookmark.ID != 202 {
		t.Fatalf("expected API bookmark ID 202, got %+v", apiOnly.Bookmark)
	}
	if apiOnly.BookmarkExportMeta != nil {
		t.Fatalf("expected nil BookmarkExportMeta for API-only bookmark, got %+v", apiOnly.BookmarkExportMeta)
	}
	if apiOnly.ContainingFolder != "reading-list" {
		t.Fatalf("expected ContainingFolder %q, got %q", "reading-list", apiOnly.ContainingFolder)
	}
}

func TestListBookmarksFromFolders_PropagatesAPIError(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/oauth/access_token", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("oauth_token=tok&oauth_token_secret=sec"))
	})
	mux.HandleFunc("/bookmarks/list", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`[{"type":"error","error_code":1500,"message":"internal server error"}]`))
	})

	client, server, err := newTestInstapaperClient(testEmailAddress, testPassword, mux)
	if server != nil {
		defer server.Close()
	}
	if err != nil {
		t.Fatalf("failed to create test client: %v", err)
	}

	bookmarks := map[string]*bookmarkData{}
	folders := []instapaper.Folder{
		{ID: instapaper.FolderIDUnread, Title: "Unread", Slug: "unread"},
	}

	svc := instapaper.BookmarkService{Client: *client}
	if err := listBookmarksFromFolders(svc, folders, bookmarks); err == nil {
		t.Fatal("expected error from listBookmarksFromFolders, got nil")
	}
}
