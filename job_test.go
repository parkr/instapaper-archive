package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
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

func newTestJobWithServer(t *testing.T, handler http.HandlerFunc, data *bookmarkData, writer OutputWriter) (*InstapaperBookmarkDownloadJob, *httptest.Server) {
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
	}, server
}

func newTestJob(t *testing.T, handler http.HandlerFunc, data *bookmarkData, writer OutputWriter) *InstapaperBookmarkDownloadJob {
	t.Helper()
	job, _ := newTestJobWithServer(t, handler, data, writer)
	return job
}

func newTestJekyllWriter(t *testing.T) jekyllOutputWriter {
	t.Helper()
	w := jekyllOutputWriter{Directory: t.TempDir()}
	if err := w.Preflight(); err != nil {
		t.Fatalf("Preflight() failed: %v", err)
	}
	return w
}

func assertBookmarkFiles(t *testing.T, writer jekyllOutputWriter, data *bookmarkData, wantJSON, wantPost, wantMirror, wantHighlights bool) {
	t.Helper()
	files := []struct {
		name string
		path string
		want bool
	}{
		{
			name: "metadata JSON",
			path: filepath.Join(writer.Directory, "_data", fmt.Sprintf("%s.json", data.GetID())),
			want: wantJSON,
		},
		{
			name: "jekyll post",
			path: filepath.Join(writer.Directory, "_posts", fmt.Sprintf("%s-%s.html", data.GetYYYYMMDD(), data.GetID())),
			want: wantPost,
		},
		{
			name: "mirror text",
			path: filepath.Join(writer.Directory, "_mirror", fmt.Sprintf("%s.html", data.GetID())),
			want: wantMirror,
		},
		{
			name: "highlights JSON",
			path: filepath.Join(writer.Directory, "_data", fmt.Sprintf("%s.highlights.json", data.GetID())),
			want: wantHighlights,
		},
	}
	for _, f := range files {
		got, err := fileExists(f.path)
		if err != nil {
			t.Fatalf("fileExists(%s) returned unexpected error: %v", f.path, err)
		}
		if got != f.want {
			t.Errorf("%s (%s) exists = %v, want %v", f.name, f.path, got, f.want)
		}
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

func TestInstapaperBookmarkDownloadJob_Process_JekyllPartialWrites(t *testing.T) {
	const highlightsJSON = `[{"highlight_id":99,"bookmark_id":1234,"text":"Key quote","note":"My note","time":1700000000,"position":5}]`

	t.Run("transient GetText error writes metadata and highlights only", func(t *testing.T) {
		data := testAPIBookmarkData()
		writer := newTestJekyllWriter(t)
		job := newTestJob(t, func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/bookmarks/get_text":
				w.WriteHeader(http.StatusServiceUnavailable)
				_, _ = fmt.Fprint(w, `[{"type":"error","error_code":1500,"message":"Unexpected service error"}]`)
			case "/bookmarks/1234/highlights":
				w.WriteHeader(http.StatusOK)
				_, _ = fmt.Fprint(w, highlightsJSON)
			default:
				t.Errorf("unexpected request path: %s", r.URL.Path)
				http.NotFound(w, r)
			}
		}, data, writer)

		err := job.Process()
		if err == nil {
			t.Fatal("Process() returned nil, want error")
		}
		var apiErr *instapaper.APIError
		if !errors.As(err, &apiErr) || apiErr.ErrorCode != instapaper.ErrGeneric {
			t.Fatalf("expected wrapped *instapaper.APIError with code %d, got: %v", instapaper.ErrGeneric, err)
		}
		assertBookmarkFiles(t, writer, data, true, false, false, true)
	})

	t.Run("highlights error writes metadata post and mirror only", func(t *testing.T) {
		data := testAPIBookmarkData()
		writer := newTestJekyllWriter(t)
		job := newTestJob(t, func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/bookmarks/get_text":
				w.WriteHeader(http.StatusOK)
				_, _ = fmt.Fprint(w, "<p>Full article text</p>")
			case "/bookmarks/1234/highlights":
				w.WriteHeader(http.StatusBadRequest)
				_, _ = fmt.Fprint(w, `[{"type":"error","error_code":1040,"message":"Rate-limit exceeded"}]`)
			default:
				t.Errorf("unexpected request path: %s", r.URL.Path)
				http.NotFound(w, r)
			}
		}, data, writer)

		err := job.Process()
		if err == nil {
			t.Fatal("Process() returned nil, want error")
		}
		var apiErr *instapaper.APIError
		if !errors.As(err, &apiErr) || apiErr.ErrorCode != instapaper.ErrRateLimitExceeded {
			t.Fatalf("expected wrapped *instapaper.APIError with code %d, got: %v", instapaper.ErrRateLimitExceeded, err)
		}
		assertBookmarkFiles(t, writer, data, true, true, true, false)
	})

	t.Run("both GetText and highlights errors write metadata only and join errors", func(t *testing.T) {
		data := testAPIBookmarkData()
		writer := newTestJekyllWriter(t)
		job := newTestJob(t, func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/bookmarks/get_text":
				w.WriteHeader(http.StatusServiceUnavailable)
				_, _ = fmt.Fprint(w, `[{"type":"error","error_code":1500,"message":"Unexpected service error"}]`)
			case "/bookmarks/1234/highlights":
				w.WriteHeader(http.StatusBadRequest)
				_, _ = fmt.Fprint(w, `[{"type":"error","error_code":1040,"message":"Rate-limit exceeded"}]`)
			default:
				t.Errorf("unexpected request path: %s", r.URL.Path)
				http.NotFound(w, r)
			}
		}, data, writer)

		err := job.Process()
		if err == nil {
			t.Fatal("Process() returned nil, want joined error")
		}
		joined, ok := err.(interface{ Unwrap() []error })
		if !ok {
			t.Fatalf("expected joined error implementing Unwrap() []error, got %T: %v", err, err)
		}
		if len(joined.Unwrap()) != 2 {
			t.Fatalf("len(Unwrap()) = %d, want 2 (%v)", len(joined.Unwrap()), err)
		}
		if !strings.Contains(err.Error(), "fetching full text") || !strings.Contains(err.Error(), "fetching highlights") {
			t.Errorf("joined error %q missing expected text and highlights context", err.Error())
		}
		assertBookmarkFiles(t, writer, data, true, false, false, false)
	})

	permanentCases := []struct {
		name      string
		errorCode int
		message   string
	}{
		{
			name:      "permanent ErrTextGen 1550 writes all expected files",
			errorCode: instapaper.ErrTextGen,
			message:   "Error generating text version of this URL",
		},
		{
			name:      "permanent ErrDomainNotSupported 1221 writes all expected files",
			errorCode: instapaper.ErrDomainNotSupported,
			message:   "Domain has opted out of Instapaper compatibility",
		},
	}

	for _, tc := range permanentCases {
		t.Run(tc.name, func(t *testing.T) {
			data := testAPIBookmarkData()
			writer := newTestJekyllWriter(t)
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
			}, data, writer)

			if err := job.Process(); err != nil {
				t.Fatalf("Process() returned unexpected error: %v", err)
			}
			// Mirror file is only written when FullText is non-empty.
			assertBookmarkFiles(t, writer, data, true, true, false, true)
		})
	}
}

func TestInstapaperBookmarkDownloadJob_Process_DroppedConnection(t *testing.T) {
	t.Run("jekyll writer persists metadata only without panicking", func(t *testing.T) {
		data := testAPIBookmarkData()
		writer := newTestJekyllWriter(t)
		job, server := newTestJobWithServer(t, nil, data, writer)
		server.Close()

		err := job.Process()
		if err == nil {
			t.Fatal("Process() returned nil, want error for dropped connection")
		}
		if !strings.Contains(err.Error(), "fetching full text") || !strings.Contains(err.Error(), "fetching highlights") {
			t.Errorf("error %q missing expected context for both fetches", err.Error())
		}
		assertBookmarkFiles(t, writer, data, true, false, false, false)
	})

	t.Run("non-partial writer is not called without panicking", func(t *testing.T) {
		data := testAPIBookmarkData()
		writer := &stubOutputWriter{}
		job, server := newTestJobWithServer(t, nil, data, writer)
		server.Close()

		err := job.Process()
		if err == nil {
			t.Fatal("Process() returned nil, want error for dropped connection")
		}
		if writer.writeCalls != 0 {
			t.Errorf("Write called %d times, want 0", writer.writeCalls)
		}
	})
}
