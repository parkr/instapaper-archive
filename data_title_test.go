package main

import (
	"testing"

	"github.com/ochronus/instapaper-go-client/instapaper"
)

func TestBookmarkData_GetTitle(t *testing.T) {
	tests := []struct {
		name string
		data bookmarkData
		want string
	}{
		{
			name: "API title preferred over CSV export title",
			data: bookmarkData{
				Bookmark:           &instapaper.Bookmark{Title: "API Title"},
				BookmarkExportMeta: &bookmarkExportMeta{Title: "CSV Title"},
			},
			want: "API Title",
		},
		{
			name: "API title when CSV export meta is nil",
			data: bookmarkData{
				Bookmark: &instapaper.Bookmark{Title: "API Title"},
			},
			want: "API Title",
		},
		{
			name: "falls back to CSV export title when API bookmark is nil",
			data: bookmarkData{
				BookmarkExportMeta: &bookmarkExportMeta{Title: "CSV Title"},
			},
			want: "CSV Title",
		},
		{
			name: "falls back to CSV export title when API bookmark has empty title",
			data: bookmarkData{
				Bookmark:           &instapaper.Bookmark{Title: ""},
				BookmarkExportMeta: &bookmarkExportMeta{Title: "CSV Title"},
			},
			want: "CSV Title",
		},
		{
			name: "falls back to NO_TITLE when both are nil",
			data: bookmarkData{},
			want: "NO_TITLE",
		},
		{
			name: "falls back to NO_TITLE when API bookmark is nil and CSV title is empty",
			data: bookmarkData{
				BookmarkExportMeta: &bookmarkExportMeta{Title: ""},
			},
			want: "NO_TITLE",
		},
		{
			name: "falls back to NO_TITLE when API title is empty and CSV export meta is nil",
			data: bookmarkData{
				Bookmark: &instapaper.Bookmark{Title: ""},
			},
			want: "NO_TITLE",
		},
		{
			name: "falls back to NO_TITLE when both titles are empty",
			data: bookmarkData{
				Bookmark:           &instapaper.Bookmark{Title: ""},
				BookmarkExportMeta: &bookmarkExportMeta{Title: ""},
			},
			want: "NO_TITLE",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := tc.data.GetTitle()
			if got == "NO_HASH" {
				t.Fatalf("GetTitle() returned %q, must never return NO_HASH", got)
			}
			if got != tc.want {
				t.Fatalf("GetTitle() = %q, want %q", got, tc.want)
			}
		})
	}
}
