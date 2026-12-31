package main

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/ochronus/instapaper-go-client/instapaper"
)

func setLocalZone(t *testing.T, loc *time.Location) {
	t.Helper()
	orig := time.Local
	time.Local = loc
	t.Cleanup(func() {
		time.Local = orig
	})
}

func TestBookmarkData_GetTimeAndYYYYMMDD_UTCInvariance(t *testing.T) {
	// 2010-11-01T00:00:00Z is on 2010-10-31 in UTC-12 and 2010-11-01 in UTC+14.
	// 2010-11-01T23:59:59Z is on 2010-11-01 in UTC-12 and 2010-11-02 in UTC+14.
	const (
		startOfDay = 1288569600 // 2010-11-01 00:00:00 UTC
		endOfDay   = 1288655999 // 2010-11-01 23:59:59 UTC
	)

	zones := []*time.Location{
		time.FixedZone("UTC-12", -12*3600),
		time.FixedZone("UTC+14", 14*3600),
	}

	cases := []struct {
		name string
		data bookmarkData
		want int64
	}{
		{
			name: "csv start of day UTC",
			data: bookmarkData{
				BookmarkExportMeta: &bookmarkExportMeta{
					Timestamp: strconv.FormatInt(startOfDay, 10),
				},
			},
			want: startOfDay,
		},
		{
			name: "csv end of day UTC",
			data: bookmarkData{
				BookmarkExportMeta: &bookmarkExportMeta{
					Timestamp: strconv.FormatInt(endOfDay, 10),
				},
			},
			want: endOfDay,
		},
		{
			name: "api time start of day UTC",
			data: bookmarkData{
				Bookmark: &instapaper.Bookmark{
					Time: float32(startOfDay),
				},
			},
			want: startOfDay,
		},
	}

	for _, loc := range zones {
		t.Run(loc.String(), func(t *testing.T) {
			setLocalZone(t, loc)
			for _, tc := range cases {
				t.Run(tc.name, func(t *testing.T) {
					gotTime, ok := tc.data.GetTime()
					if !ok {
						t.Fatalf("GetTime() ok = false, want true")
					}
					if gotTime.Location() != time.UTC {
						t.Fatalf("GetTime() location = %v, want UTC", gotTime.Location())
					}
					if gotTime.Unix() != tc.want {
						t.Fatalf("GetTime() unix = %d, want %d", gotTime.Unix(), tc.want)
					}
					if got := tc.data.GetYYYYMMDD(); got != "2010-11-01" {
						t.Fatalf("GetYYYYMMDD() = %q, want %q", got, "2010-11-01")
					}
				})
			}
		})
	}
}

func TestBookmarkData_GetTimeAndYYYYMMDD_64BitPost2038(t *testing.T) {
	const post2038 = int64(2500000000) // 2049-03-22 04:26:40 UTC
	wantDate := time.Unix(post2038, 0).UTC().Format("2006-01-02")

	d := bookmarkData{
		BookmarkExportMeta: &bookmarkExportMeta{
			Timestamp: "2500000000",
		},
	}

	gotTime, ok := d.GetTime()
	if !ok {
		t.Fatalf("GetTime() ok = false, want true")
	}
	if gotTime.Location() != time.UTC {
		t.Fatalf("GetTime() location = %v, want UTC", gotTime.Location())
	}
	if gotTime.Unix() != post2038 {
		t.Fatalf("GetTime() unix = %d, want %d", gotTime.Unix(), post2038)
	}
	if got := d.GetYYYYMMDD(); got != wantDate {
		t.Fatalf("GetYYYYMMDD() = %q, want %q", got, wantDate)
	}
}

func TestBookmarkData_GetTimeAndYYYYMMDD_PrefersExactCSVOverFloat32(t *testing.T) {
	// 1704153600 is 2024-01-02 00:00:00 UTC (an exact multiple of 128).
	// One second earlier (1704153599, 2024-01-01 23:59:59 UTC) rounds up to
	// 1704153600 when converted to float32.
	const exactUnix = int64(1704153599)
	lossy := float32(exactUnix)
	if time.Unix(int64(lossy), 0).UTC().Format("2006-01-02") != "2024-01-02" {
		t.Fatalf("precondition failed: float32(%d) = %f did not round across midnight UTC", exactUnix, lossy)
	}

	d := bookmarkData{
		Bookmark: &instapaper.Bookmark{
			Time: lossy,
		},
		BookmarkExportMeta: &bookmarkExportMeta{
			Timestamp: strconv.FormatInt(exactUnix, 10),
		},
	}

	gotTime, ok := d.GetTime()
	if !ok {
		t.Fatalf("GetTime() ok = false, want true")
	}
	if gotTime.Location() != time.UTC {
		t.Fatalf("GetTime() location = %v, want UTC", gotTime.Location())
	}
	if gotTime.Unix() != exactUnix {
		t.Fatalf("GetTime() unix = %d, want %d", gotTime.Unix(), exactUnix)
	}
	if got := d.GetYYYYMMDD(); got != "2024-01-01" {
		t.Fatalf("GetYYYYMMDD() = %q, want %q", got, "2024-01-01")
	}
}

func TestBookmarkData_GetTimeAndYYYYMMDD_UnparseableCSVFallsBackToAPITime(t *testing.T) {
	const apiUnix = float32(1288608076)
	wantTime := time.Unix(int64(apiUnix), 0).UTC()
	wantDate := wantTime.Format("2006-01-02")

	d := bookmarkData{
		Bookmark: &instapaper.Bookmark{
			Time: apiUnix,
		},
		BookmarkExportMeta: &bookmarkExportMeta{
			Timestamp: "not-a-timestamp",
		},
	}

	gotTime, ok := d.GetTime()
	if !ok {
		t.Fatalf("GetTime() ok = false, want true")
	}
	if gotTime.Location() != time.UTC {
		t.Fatalf("GetTime() location = %v, want UTC", gotTime.Location())
	}
	if !gotTime.Equal(wantTime) {
		t.Fatalf("GetTime() = %v, want %v", gotTime, wantTime)
	}
	if got := d.GetYYYYMMDD(); got != wantDate {
		t.Fatalf("GetYYYYMMDD() = %q, want %q", got, wantDate)
	}
}

func TestBookmarkData_GetTimeAndYYYYMMDD_FallbacksAndNoValidTime(t *testing.T) {
	cases := []struct {
		name     string
		data     bookmarkData
		wantDate string
	}{
		{
			name:     "empty bookmarkData",
			data:     bookmarkData{},
			wantDate: "2000-01-01",
		},
		{
			name: "zero api time and empty csv timestamp",
			data: bookmarkData{
				Bookmark:           &instapaper.Bookmark{Time: 0},
				BookmarkExportMeta: &bookmarkExportMeta{Timestamp: ""},
			},
			wantDate: "2000-01-01",
		},
		{
			name: "unparseable csv timestamp without api time",
			data: bookmarkData{
				BookmarkExportMeta: &bookmarkExportMeta{Timestamp: "not-a-timestamp"},
			},
			wantDate: "2001-10-10",
		},
		{
			name: "negative csv timestamp without valid api time",
			data: bookmarkData{
				BookmarkExportMeta: &bookmarkExportMeta{Timestamp: "-100"},
			},
			wantDate: "2001-10-10",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotTime, ok := tc.data.GetTime()
			if ok {
				t.Fatalf("GetTime() ok = true (%v), want false", gotTime)
			}
			if gotTime.Location() != time.UTC {
				t.Fatalf("GetTime() location = %v, want UTC", gotTime.Location())
			}
			if !gotTime.IsZero() {
				t.Fatalf("GetTime() = %v, want zero time", gotTime)
			}
			if got := tc.data.GetYYYYMMDD(); got != tc.wantDate {
				t.Fatalf("GetYYYYMMDD() = %q, want %q", got, tc.wantDate)
			}
		})
	}
}

func TestJekyllOutputWriter_SkipsDuplicatePostForSameID(t *testing.T) {
	dir := t.TempDir()
	w := jekyllOutputWriter{Directory: dir}
	if err := w.Preflight(); err != nil {
		t.Fatalf("Preflight() error = %v", err)
	}

	postsDir := filepath.Join(dir, "_posts")
	oldPostPath := filepath.Join(postsDir, "2024-01-01-123.html")
	sentinel := "existing post sentinel"
	if err := os.WriteFile(oldPostPath, []byte(sentinel), 0644); err != nil {
		t.Fatalf("WriteFile(%s) error = %v", oldPostPath, err)
	}

	bookmark := bookmarkData{
		Bookmark: &instapaper.Bookmark{
			ID:    123,
			Title: "Test Post",
		},
		BookmarkExportMeta: &bookmarkExportMeta{
			Timestamp: "1704153600", // 2024-01-02 00:00:00 UTC
		},
		FullText: "new body",
	}

	if err := w.Write(bookmark); err != nil {
		t.Fatalf("Write() error = %v", err)
	}

	newPostPath := filepath.Join(postsDir, "2024-01-02-123.html")
	if _, err := os.Stat(newPostPath); !os.IsNotExist(err) {
		t.Fatalf("expected %s not to be created, stat err = %v", newPostPath, err)
	}

	got, err := os.ReadFile(oldPostPath)
	if err != nil {
		t.Fatalf("ReadFile(%s) error = %v", oldPostPath, err)
	}
	if string(got) != sentinel {
		t.Fatalf("existing post content = %q, want %q", string(got), sentinel)
	}
}

func TestJekyllOutputWriter_WritesPostWhenOnlyNeighboringIDsExist(t *testing.T) {
	dir := t.TempDir()
	w := jekyllOutputWriter{Directory: dir}
	if err := w.Preflight(); err != nil {
		t.Fatalf("Preflight() error = %v", err)
	}

	postsDir := filepath.Join(dir, "_posts")
	neighbors := []string{
		"2024-01-01-9123.html",
		"2024-01-01-1234.html",
		"2024-01-01-999-123.html",
	}
	for _, name := range neighbors {
		p := filepath.Join(postsDir, name)
		if err := os.WriteFile(p, []byte("neighbor"), 0644); err != nil {
			t.Fatalf("WriteFile(%s) error = %v", p, err)
		}
	}

	bookmark := bookmarkData{
		Bookmark: &instapaper.Bookmark{
			ID:    123,
			Title: "Test Post",
		},
		BookmarkExportMeta: &bookmarkExportMeta{
			Timestamp: "1704153600", // 2024-01-02 00:00:00 UTC
		},
		FullText: "body",
	}

	if err := w.Write(bookmark); err != nil {
		t.Fatalf("Write() error = %v", err)
	}

	newPostPath := filepath.Join(postsDir, "2024-01-02-123.html")
	if _, err := os.Stat(newPostPath); err != nil {
		t.Fatalf("expected %s to be created, stat err = %v", newPostPath, err)
	}
}

func TestIsPostFilenameForID(t *testing.T) {
	cases := []struct {
		name string
		file string
		id   string
		want bool
	}{
		{name: "valid match", file: "2024-01-01-123.html", id: "123", want: true},
		{name: "different date", file: "2020-12-31-123.html", id: "123", want: true},
		{name: "valid sha id", file: "2024-01-01-sha-0123456789.html", id: "sha-0123456789", want: true},
		{name: "wrong id prefix", file: "2024-01-01-9123.html", id: "123", want: false},
		{name: "wrong id suffix", file: "2024-01-01-1234.html", id: "123", want: false},
		{name: "extra segment", file: "2024-01-01-999-123.html", id: "123", want: false},
		{name: "non-digit date", file: "202a-01-01-123.html", id: "123", want: false},
		{name: "wrong date separator", file: "2024/01-01-123.html", id: "123", want: false},
		{name: "wrong separator before id", file: "2024-01-01_123.html", id: "123", want: false},
		{name: "wrong extension", file: "2024-01-01-123.md", id: "123", want: false},
		{name: "short name", file: "123.html", id: "123", want: false},
		{name: "empty name", file: "", id: "123", want: false},
		{name: "directory path prefix", file: "_posts/2024-01-01-123.html", id: "123", want: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := isPostFilenameForID(tc.file, tc.id); got != tc.want {
				t.Fatalf("isPostFilenameForID(%q, %q) = %v, want %v", tc.file, tc.id, got, tc.want)
			}
		})
	}
}
