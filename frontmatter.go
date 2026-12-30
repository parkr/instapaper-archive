package main

import (
	"bytes"
	"encoding/json"
	"regexp"
	"strings"
)

var liquidEndrawRe = regexp.MustCompile(`\{%-?\s*endraw\s*-?%\}`)

// yamlString encodes s as a YAML 1.2 double-quoted scalar using JSON encoding
// without HTML escaping so &, <, and > remain readable.
func yamlString(s string) string {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(s)
	return strings.TrimSuffix(buf.String(), "\n")
}

// escapeLiquidRaw prevents Liquid endraw tags inside s from closing an
// enclosing {% raw %} block while rendering back to the exact original text.
func escapeLiquidRaw(s string) string {
	return liquidEndrawRe.ReplaceAllStringFunc(s, func(m string) string {
		return "{% endraw %}{{ '{%' }}{% raw %}" + m[2:]
	})
}
