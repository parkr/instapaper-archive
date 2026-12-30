package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/ochronus/instapaper-go-client/instapaper"
)

func TestYAMLString(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "plain",
			in:   "Books To Read",
			want: `"Books To Read"`,
		},
		{
			name: "front matter injection",
			in:   "foo\"\npermalink: /pwned/",
			want: `"foo\"\npermalink: /pwned/"`,
		},
		{
			name: "trailing backslash",
			in:   `trailing\`,
			want: `"trailing\\"`,
		},
		{
			name: "quotes and whitespace escapes",
			in:   "a \"b\"\tc\rd\ne\x00",
			want: `"a \"b\"\tc\rd\ne\u0000"`,
		},
		{
			name: "html chars stay unescaped",
			in:   "Tom & Jerry <3 > 1",
			want: `"Tom & Jerry <3 > 1"`,
		},
		{
			name: "unicode",
			in:   "café 日本語 📚",
			want: `"café 日本語 📚"`,
		},
		{
			name: "del c1 and noncharacters",
			in:   "\u007f\u0092\u2028\u2029\ufeff\ufffe\uffff",
			want: `"\u007f\u0092\u2028\u2029\ufeff\ufffe\uffff"`,
		},
		{
			name: "controls mixed with readable unicode and html",
			in:   "Tom & Jerry <3 > 1 \u007f\u0092 café 📚\u2028\u2029\ufeff\ufffe\uffff",
			want: `"Tom & Jerry <3 > 1 \u007f\u0092 café 📚\u2028\u2029\ufeff\ufffe\uffff"`,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := yamlString(tc.in)
			if got != tc.want {
				t.Fatalf("yamlString(%q) = %s, want %s", tc.in, got, tc.want)
			}
			if strings.ContainsAny(got, "\r\n") {
				t.Fatalf("yamlString(%q) contains raw newline: %q", tc.in, got)
			}
			var decoded string
			if err := json.Unmarshal([]byte(got), &decoded); err != nil {
				t.Fatalf("yamlString(%q) produced invalid JSON/YAML double-quoted scalar %s: %v", tc.in, got, err)
			}
			if decoded != tc.in {
				t.Fatalf("round-trip mismatch: got %q, want %q", decoded, tc.in)
			}
		})
	}
}

// liquid4EndrawRe matches Liquid 4.0 raw block closing tags, including tags
// with trailing arguments such as {% endraw x %}.
var liquid4EndrawRe = regexp.MustCompile(`(?s)\{%-?\s*endraw\b.*?-?%\}`)

// renderLiquidRaw simulates Liquid's raw/endraw parsing on a wrapped block and
// fails if any Liquid expression other than our literal "{{ '{%' }}" escape is
// encountered outside raw mode.
func renderLiquidRaw(t *testing.T, wrapped string) string {
	t.Helper()
	var out strings.Builder
	const openRaw = "{% raw %}\n"
	if !strings.HasPrefix(wrapped, openRaw) {
		t.Fatalf("wrapped text missing opening raw tag: %q", wrapped)
	}
	rest := strings.TrimPrefix(wrapped, openRaw)
	inRaw := true
	const literalOpen = "{{ '{%' }}{% raw %}"

	for len(rest) > 0 {
		if inRaw {
			loc := liquid4EndrawRe.FindStringIndex(rest)
			if loc == nil {
				t.Fatalf("unterminated raw block in %q", wrapped)
			}
			out.WriteString(rest[:loc[0]])
			rest = rest[loc[1]:]
			inRaw = false
			continue
		}
		if rest == "\n" {
			break
		}
		if strings.HasPrefix(rest, literalOpen) {
			out.WriteString("{%")
			rest = rest[len(literalOpen):]
			inRaw = true
			continue
		}
		t.Fatalf("unexpected content outside Liquid raw block: %q", rest)
	}
	if inRaw {
		t.Fatalf("raw block did not close cleanly in %q", wrapped)
	}
	return out.String()
}

func TestEscapeLiquidRaw(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "plain text",
			in:   "hello world",
			want: "hello world",
		},
		{
			name: "standard endraw",
			in:   "before {% endraw %} after",
			want: "before {% endraw %}{{ '{%' }}{% raw %} endraw %} after",
		},
		{
			name: "whitespace trimmed endraw",
			in:   "before {%- endraw -%} after",
			want: "before {% endraw %}{{ '{%' }}{% raw %}- endraw -%} after",
		},
		{
			name: "extra spaces",
			in:   "before {%   endraw   %} after",
			want: "before {% endraw %}{{ '{%' }}{% raw %}   endraw   %} after",
		},
		{
			name: "multiline whitespace",
			in:   "before {% \n endraw %} after",
			want: "before {% endraw %}{{ '{%' }}{% raw %} \n endraw %} after",
		},
		{
			name: "endraw with argument and liquid expression",
			in:   "a {% endraw x %}{{ 7 | times: 6 }}{% raw %} z",
			want: "a {% endraw %}{{ '{%' }}{% raw %} endraw x %}{{ 7 | times: 6 }}{% endraw %}{{ '{%' }}{% raw %} raw %} z",
		},
		{
			name: "endraw with argument",
			in:   "a {% endraw x %} z",
			want: "a {% endraw %}{{ '{%' }}{% raw %} endraw x %} z",
		},
		{
			name: "injection payload",
			in:   "{% endraw %}{{ site.secret }}{% raw %}",
			want: "{% endraw %}{{ '{%' }}{% raw %} endraw %}{{ site.secret }}{% endraw %}{{ '{%' }}{% raw %} raw %}",
		},
		{
			name: "multiple mixed tags",
			in:   "{% endraw %} and {%-   endraw\t-%} and {%\nendraw\n%} and {% comment %}x{% endcomment %}",
			want: "{% endraw %}{{ '{%' }}{% raw %} endraw %} and {% endraw %}{{ '{%' }}{% raw %}-   endraw\t-%} and {% endraw %}{{ '{%' }}{% raw %}\nendraw\n%} and {% endraw %}{{ '{%' }}{% raw %} comment %}x{% endraw %}{{ '{%' }}{% raw %} endcomment %}",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			escaped := escapeLiquidRaw(tc.in)
			if escaped != tc.want {
				t.Fatalf("escapeLiquidRaw(%q) = %q, want %q", tc.in, escaped, tc.want)
			}
			wrapped := "{% raw %}\n" + escaped + "\n{% endraw %}\n"
			rendered := renderLiquidRaw(t, wrapped)
			wantRendered := tc.in + "\n"
			if rendered != wantRendered {
				t.Fatalf("rendered = %q, want %q (escaped=%q)", rendered, wantRendered, escaped)
			}
		})
	}
}

func TestJekyllOutputWriter_WriteEscaping(t *testing.T) {
	dir := t.TempDir()
	w := jekyllOutputWriter{Directory: dir}
	if err := w.Preflight(); err != nil {
		t.Fatalf("preflight failed: %v", err)
	}

	title := "foo\"\npermalink: /pwned/ \\ \t & < > café 日本語"
	category := "Read \"Later\"\nsecret: true\\"
	fullText := strings.Join([]string{
		"line 1 {% endraw %} breakout",
		"line 2 {%- endraw -%} trimmed",
		"line 3 {%   endraw   %} spaced",
		"line 4 {% \n endraw %} multiline",
		"line 5 {% endraw %}{{ site.secret }}{% raw %}",
	}, "\n")

	bookmark := bookmarkData{
		Bookmark: &instapaper.Bookmark{
			ID:    42,
			Title: title,
			Time:  1288608076,
		},
		FullText:         fullText,
		ContainingFolder: category,
	}

	if err := w.Write(bookmark); err != nil {
		t.Fatalf("Write failed: %v", err)
	}

	postPath := filepath.Join(dir, "_posts", "2010-11-01-42.html")
	raw, err := os.ReadFile(postPath)
	if err != nil {
		t.Fatalf("ReadFile(%s) failed: %v", postPath, err)
	}
	content := string(raw)

	parts := strings.SplitN(content, "---\n\n", 2)
	if len(parts) != 2 {
		t.Fatalf("unexpected post structure:\n%s", content)
	}

	fmLines := strings.Split(strings.TrimSuffix(parts[0], "\n"), "\n")
	if len(fmLines) != 4 {
		t.Fatalf("expected exactly 4 front matter lines (delimiter + 3 fields), got %d:\n%s", len(fmLines), parts[0])
	}
	if fmLines[0] != "---" {
		t.Fatalf("unexpected opening delimiter: %q", fmLines[0])
	}

	wantFields := map[string]string{
		"archive_id": "42",
		"title":      title,
		"category":   category,
	}
	for _, line := range fmLines[1:] {
		k, v, ok := strings.Cut(line, ": ")
		if !ok {
			t.Fatalf("malformed front matter line: %q", line)
		}
		want, exists := wantFields[k]
		if !exists {
			t.Fatalf("unexpected injected front matter key %q in line %q", k, line)
		}
		var got string
		if err := json.Unmarshal([]byte(v), &got); err != nil {
			t.Fatalf("invalid scalar for %q (%s): %v", k, v, err)
		}
		if got != want {
			t.Fatalf("field %q = %q, want %q", k, got, want)
		}
		delete(wantFields, k)
	}
	if len(wantFields) != 0 {
		t.Fatalf("missing front matter fields: %v", wantFields)
	}

	renderedBody := renderLiquidRaw(t, parts[1])
	if renderedBody != fullText+"\n" {
		t.Fatalf("rendered body mismatch:\ngot:\n%s\nwant:\n%s", renderedBody, fullText+"\n")
	}
}
