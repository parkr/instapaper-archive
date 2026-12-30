package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"testing"

	"github.com/ochronus/instapaper-go-client/instapaper"
)

type stubOutputWriter struct {
	writeErr   error
	writeCalls int
	written    bookmarkData
}

func (s *stubOutputWriter) Preflight() error {
	return nil
}

func (s *stubOutputWriter) Write(d bookmarkData) error {
	s.writeCalls++
	s.written = d
	return s.writeErr
}

func newTestJob(t *testing.T, handler http.HandlerFunc, data *bookmarkData, writer OutputWriter) *InstapaperBookmarkDownloadJob {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/oauth/access_token", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = fmt.Fprint(w, "oauth_token=tok&oauth_token_secret=sec")
	})
	if handler != nil {
		mux.HandleFunc("/", handler)
	}

	apiClient, server, err := newTestInstapaperClient(testEmailAddress, testPassword, mux)
	if server != nil {
		t.Cleanup(server.Close)
	}
	if err != nil {
		t.Fatalf("failed to create test client: %v", err)
	}

	return &InstapaperBookmarkDownloadJob{
		APIClient:        apiClient,
		BookmarkService:  &instapaper.BookmarkService{Client: *apiClient},
		HighlightService: &instapaper.HighlightService{Client: *apiClient},
		BookmarkData:     data,
		OutputWriter:     writer,
	}
}

func testAPIBookmarkData() *bookmarkData {
	return &bookmarkData{
		Bookmark: &instapaper.Bookmark{
			ID:    1234,
			Title: "Example Article",
			URL:   "https://example.com/article",
			Hash:  "hash1234",
		},
	}
}

func TestIsPermanentNoTextError(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{
			name: "nil error",
			err:  nil,
			want: false,
		},
		{
			name: "generic error",
			err:  errors.New("network failure"),
			want: false,
		},
		{
			name: "ErrTextGen",
			err:  &instapaper.APIError{ErrorCode: instapaper.ErrTextGen, StatusCode: http.StatusBadRequest},
			want: true,
		},
		{
			name: "ErrDomainNotSupported",
			err:  &instapaper.APIError{ErrorCode: instapaper.ErrDomainNotSupported, StatusCode: http.StatusBadRequest},
			want: true,
		},
		{
			name: "wrapped ErrTextGen",
			err:  fmt.Errorf("wrapped: %w", &instapaper.APIError{ErrorCode: instapaper.ErrTextGen}),
			want: true,
		},
		{
			name: "ErrRateLimitExceeded",
			err:  &instapaper.APIError{ErrorCode: instapaper.ErrRateLimitExceeded, StatusCode: http.StatusBadRequest},
			want: false,
		},
		{
			name: "ErrUnmarshalError",
			err:  &instapaper.APIError{ErrorCode: instapaper.ErrUnmarshalError, StatusCode: http.StatusServiceUnavailable},
			want: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := isPermanentNoTextError(tc.err); got != tc.want {
				t.Errorf("isPermanentNoTextError(%v) = %v, want %v", tc.err, got, tc.want)
			}
		})
	}
}

func TestInstapaperBookmarkDownloadJob_Process_Success(t *testing.T) {
	const wantText = "<p>Full article text</p>"
	highlightsJSON := `[{"highlight_id":99,"bookmark_id":1234,"text":"Key quote","note":"My note","time":1700000000,"position":5}]`

	writer := &stubOutputWriter{}
	job := newTestJob(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/bookmarks/get_text":
			w.WriteHeader(http.StatusOK)
			_, _ = fmt.Fprint(w, wantText)
		case "/bookmarks/1234/highlights":
			w.WriteHeader(http.StatusOK)
			_, _ = fmt.Fprint(w, highlightsJSON)
		default:
			t.Errorf("unexpected request path: %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}, testAPIBookmarkData(), writer)

	if err := job.Process(); err != nil {
		t.Fatalf("Process() returned unexpected error: %v", err)
	}
	if writer.writeCalls != 1 {
		t.Fatalf("Write called %d times, want 1", writer.writeCalls)
	}
	if writer.written.FullText != wantText {
		t.Errorf("FullText = %q, want %q", writer.written.FullText, wantText)
	}
	if len(writer.written.Highlights) != 1 {
		t.Fatalf("len(Highlights) = %d, want 1", len(writer.written.Highlights))
	}
	if writer.written.Highlights[0].Text != "Key quote" {
		t.Errorf("Highlights[0].Text = %q, want %q", writer.written.Highlights[0].Text, "Key quote")
	}
}

func TestInstapaperBookmarkDownloadJob_Process_TransientGetTextError(t *testing.T) {
	tests := []struct {
		name          string
		statusCode    int
		body          string
		wantErrorCode int
	}{
		{
			name:          "rate limit JSON error",
			statusCode:    http.StatusBadRequest,
			body:          `[{"type":"error","error_code":1040,"message":"Rate-limit exceeded"}]`,
			wantErrorCode: instapaper.ErrRateLimitExceeded,
		},
		{
			name:          "service unavailable JSON error",
			statusCode:    http.StatusServiceUnavailable,
			body:          `[{"type":"error","error_code":1500,"message":"Unexpected service error"}]`,
			wantErrorCode: instapaper.ErrGeneric,
		},
		{
			name:          "non-JSON 503 error",
			statusCode:    http.StatusServiceUnavailable,
			body:          "Service Unavailable",
			wantErrorCode: instapaper.ErrUnmarshalError,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			writer := &stubOutputWriter{}
			job := newTestJob(t, func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/bookmarks/get_text":
					w.WriteHeader(tc.statusCode)
					_, _ = fmt.Fprint(w, tc.body)
				case "/bookmarks/1234/highlights":
					t.Errorf("HighlightService.List should not be called after transient GetText error")
					w.WriteHeader(http.StatusOK)
					_, _ = fmt.Fprint(w, "[]")
				default:
					t.Errorf("unexpected request path: %s", r.URL.Path)
					http.NotFound(w, r)
				}
			}, testAPIBookmarkData(), writer)

			err := job.Process()
			if err == nil {
				t.Fatal("Process() returned nil, want error")
			}
			var apiErr *instapaper.APIError
			if !errors.As(err, &apiErr) {
				t.Fatalf("expected error to wrap *instapaper.APIError, got %T: %v", err, err)
			}
			if apiErr.ErrorCode != tc.wantErrorCode {
				t.Errorf("apiErr.ErrorCode = %d, want %d", apiErr.ErrorCode, tc.wantErrorCode)
			}
			if writer.writeCalls != 0 {
				t.Errorf("Write called %d times, want 0", writer.writeCalls)
			}
		})
	}
}

func TestInstapaperBookmarkDownloadJob_Process_PermanentNoTextError(t *testing.T) {
	tests := []struct {
		name      string
		errorCode int
		message   string
	}{
		{
			name:      "ErrTextGen 1550",
			errorCode: instapaper.ErrTextGen,
			message:   "Error generating text version of this URL",
		},
		{
			name:      "ErrDomainNotSupported 1221",
			errorCode: instapaper.ErrDomainNotSupported,
			message:   "Domain has opted out of Instapaper compatibility",
		},
	}

	highlightsJSON := `[{"highlight_id":42,"bookmark_id":1234,"text":"Highlight on PDF","note":"","time":1700000000,"position":1}]`

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			writer := &stubOutputWriter{}
			job := newTestJob(t, func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/bookmarks/get_text":
					w.WriteHeader(http.StatusBadRequest)
					_ = json.NewEncoder(w).Encode([]map[string]any{
						{
							"type":       "error",
							"error_code": tc.errorCode,
							"message":    tc.message,
						},
					})
				case "/bookmarks/1234/highlights":
					w.WriteHeader(http.StatusOK)
					_, _ = fmt.Fprint(w, highlightsJSON)
				default:
					t.Errorf("unexpected request path: %s", r.URL.Path)
					http.NotFound(w, r)
				}
			}, testAPIBookmarkData(), writer)

			if err := job.Process(); err != nil {
				t.Fatalf("Process() returned unexpected error: %v", err)
			}
			if writer.writeCalls != 1 {
				t.Fatalf("Write called %d times, want 1", writer.writeCalls)
			}
			if writer.written.FullText != "" {
				t.Errorf("FullText = %q, want empty string", writer.written.FullText)
			}
			if len(writer.written.Highlights) != 1 || writer.written.Highlights[0].ID != 42 {
				t.Errorf("Highlights = %+v, want single highlight with ID 42", writer.written.Highlights)
			}
		})
	}
}

func TestInstapaperBookmarkDownloadJob_Process_HighlightsError(t *testing.T) {
	tests := []struct {
		name          string
		statusCode    int
		body          string
		wantErrorCode int
	}{
		{
			name:          "rate limit JSON error",
			statusCode:    http.StatusBadRequest,
			body:          `[{"type":"error","error_code":1040,"message":"Rate-limit exceeded"}]`,
			wantErrorCode: instapaper.ErrRateLimitExceeded,
		},
		{
			name:          "non-JSON 503 error",
			statusCode:    http.StatusServiceUnavailable,
			body:          "Service Unavailable",
			wantErrorCode: instapaper.ErrUnmarshalError,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			writer := &stubOutputWriter{}
			job := newTestJob(t, func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/bookmarks/get_text":
					w.WriteHeader(http.StatusOK)
					_, _ = fmt.Fprint(w, "<p>Body</p>")
				case "/bookmarks/1234/highlights":
					w.WriteHeader(tc.statusCode)
					_, _ = fmt.Fprint(w, tc.body)
				default:
					t.Errorf("unexpected request path: %s", r.URL.Path)
					http.NotFound(w, r)
				}
			}, testAPIBookmarkData(), writer)

			err := job.Process()
			if err == nil {
				t.Fatal("Process() returned nil, want error")
			}
			var apiErr *instapaper.APIError
			if !errors.As(err, &apiErr) {
				t.Fatalf("expected error to wrap *instapaper.APIError, got %T: %v", err, err)
			}
			if apiErr.ErrorCode != tc.wantErrorCode {
				t.Errorf("apiErr.ErrorCode = %d, want %d", apiErr.ErrorCode, tc.wantErrorCode)
			}
			if writer.writeCalls != 0 {
				t.Errorf("Write called %d times, want 0", writer.writeCalls)
			}
		})
	}
}

func TestInstapaperBookmarkDownloadJob_Process_CSVOnlyBookmark(t *testing.T) {
	writer := &stubOutputWriter{}
	data := &bookmarkData{
		Bookmark: nil,
		BookmarkExportMeta: &bookmarkExportMeta{
			URL:       "https://example.com/csv-only",
			Title:     "CSV Only",
			Timestamp: "1700000000",
		},
	}
	job := newTestJob(t, func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected API call for CSV-only bookmark: %s", r.URL.Path)
		http.NotFound(w, r)
	}, data, writer)

	if err := job.Process(); err != nil {
		t.Fatalf("Process() returned unexpected error: %v", err)
	}
	if writer.writeCalls != 1 {
		t.Fatalf("Write called %d times, want 1", writer.writeCalls)
	}
}

func TestInstapaperBookmarkDownloadJob_Process_WriteError(t *testing.T) {
	wantErr := errors.New("disk full")
	writer := &stubOutputWriter{writeErr: wantErr}
	job := newTestJob(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/bookmarks/get_text":
			w.WriteHeader(http.StatusOK)
			_, _ = fmt.Fprint(w, "<p>Body</p>")
		case "/bookmarks/1234/highlights":
			w.WriteHeader(http.StatusOK)
			_, _ = fmt.Fprint(w, "[]")
		default:
			t.Errorf("unexpected request path: %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}, testAPIBookmarkData(), writer)

	err := job.Process()
	if !errors.Is(err, wantErr) {
		t.Fatalf("Process() error = %v, want %v", err, wantErr)
	}
	if writer.writeCalls != 1 {
		t.Fatalf("Write called %d times, want 1", writer.writeCalls)
	}
}
