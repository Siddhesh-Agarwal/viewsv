package ui

import (
	"bytes"
	"encoding/json"
	"strings"
)

// prettyJSON returns value indented with two spaces and ok=true when the
// trimmed value is a valid JSON object or array.
func prettyJSON(value string) (string, bool) {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" || (trimmed[0] != '{' && trimmed[0] != '[') {
		return "", false
	}
	var buf bytes.Buffer
	if err := json.Indent(&buf, []byte(trimmed), "", "  "); err != nil {
		return "", false
	}
	return buf.String(), true
}
