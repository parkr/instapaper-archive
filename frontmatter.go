package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"unicode"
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

// escapeLiquidRaw prevents any Liquid tag inside s from closing an enclosing
// {% raw %} block while rendering back to the exact original text.
func escapeLiquidRaw(s string) string {
	return strings.ReplaceAll(s, "{%", "{% endraw %}{{ '{%' }}{% raw %}")
}
