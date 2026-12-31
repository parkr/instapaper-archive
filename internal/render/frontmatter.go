package render

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"time"
	"unicode"

	"github.com/parkr/instapaper-archive/v2/internal/store"
)

// yamlString encodes s as a YAML 1.2 double-quoted scalar using JSON encoding
// without HTML escaping so &, <, and > remain readable, while escaping control
// characters and noncharacters rejected by Ruby's Psych YAML parser.
func yamlString(s string) string {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(s)
	encoded := strings.TrimSuffix(buf.String(), "\n")
	var out strings.Builder
	out.Grow(len(encoded))
	for _, r := range encoded {
		if unicode.IsControl(r) || r == '\u2028' || r == '\u2029' || r == '\ufeff' || r == '\ufffe' || r == '\uffff' {
			fmt.Fprintf(&out, `\u%04x`, r)
		} else {
			out.WriteRune(r)
		}
	}
	return out.String()
}

// yamlStringSlice emits items as an inline YAML array of double-quoted scalars.
func yamlStringSlice(items []string) string {
	var out strings.Builder
	out.WriteByte('[')
	for i, item := range items {
		if i > 0 {
			out.WriteString(", ")
		}
		out.WriteString(yamlString(item))
	}
	out.WriteByte(']')
	return out.String()
}

// escapeLiquidRaw prevents any Liquid tag inside s from closing an enclosing
// {% raw %} block while rendering back to the exact original text.
func escapeLiquidRaw(s string) string {
	return strings.ReplaceAll(s, "{%", "{% endraw %}{{ '{%' }}{% raw %}")
}

// escapeHugoShortcodes breaks Hugo shortcode delimiters so Hugo does not attempt
// to parse shortcodes (including unmatched ones) while browsers render them literally.
func escapeHugoShortcodes(s string) string {
	s = strings.ReplaceAll(s, "{{<", "&#123;{<")
	s = strings.ReplaceAll(s, "{{%", "&#123;{%")
	return s
}

func bookmarkTitle(b store.Bookmark) string {
	if b.Title != "" {
		return b.Title
	}
	return "NO_TITLE"
}

func bookmarkDate(b store.Bookmark) (ymd, year, rfc3339 string) {
	if b.SavedAt > 0 {
		t := time.Unix(b.SavedAt, 0).UTC()
		return t.Format("2006-01-02"), t.Format("2006"), t.Format(time.RFC3339)
	}
	return "2000-01-01", "2000", "2000-01-01T00:00:00Z"
}

func folderLabels(b store.Bookmark) []string {
	if len(b.Folders) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(b.Folders))
	var labels []string
	for _, f := range b.Folders {
		label := strings.TrimSpace(f.Title)
		if label == "" {
			label = strings.TrimSpace(f.Slug)
		}
		if label == "" {
			continue
		}
		if _, ok := seen[label]; ok {
			continue
		}
		seen[label] = struct{}{}
		labels = append(labels, label)
	}
	return labels
}
