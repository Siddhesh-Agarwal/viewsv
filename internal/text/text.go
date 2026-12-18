package text

import (
	"fmt"
	"strings"

	"github.com/mattn/go-runewidth"
)

// Sanitize makes a cell safe to print: valid UTF-8, control characters and
// line/paragraph separators shown as visible escapes.
func Sanitize(s string) string {
	s = strings.ToValidUTF8(s, "\uFFFD")
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch {
		case r == '\n':
			b.WriteString(`\n`)
		case r == '\r':
			b.WriteString(`\r`)
		case r == '\t':
			b.WriteString(`\t`)
		case r < 0x20:
			b.WriteByte('^')
			b.WriteByte(byte(r + '@'))
		case r == 0x7f:
			b.WriteString("^?")
		case r >= 0x80 && r <= 0x9f:
			fmt.Fprintf(&b, "\\u%04x", r)
		case r == '\u2028':
			b.WriteString(`\u2028`)
		case r == '\u2029':
			b.WriteString(`\u2029`)
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// DisplayWidth returns the number of terminal cells s occupies.
func DisplayWidth(s string) int {
	return runewidth.StringWidth(s)
}

// WidthsFor measures every column, capping widths at maxWidth cells with a
// minimum of 1. Missing header cells and missing row fields count as empty.
func WidthsFor(header []string, rows [][]string, cols, maxWidth int) []int {
	widths := make([]int, cols)
	for c := 0; c < cols; c++ {
		w := 0
		if c < len(header) {
			w = DisplayWidth(Sanitize(header[c]))
		}
		for r := range rows {
			if c < len(rows[r]) {
				if cw := DisplayWidth(Sanitize(rows[r][c])); cw > w {
					w = cw
				}
			}
		}
		if w > maxWidth {
			w = maxWidth
		}
		if w < 1 {
			w = 1
		}
		widths[c] = w
	}
	return widths
}

// Truncate shortens s to at most width terminal cells, ending with an ellipsis
// when content is cut. It never splits a wide character or grapheme cluster.
func Truncate(s string, width int) string {
	if width <= 0 {
		return ""
	}
	if DisplayWidth(s) <= width {
		return s
	}
	return runewidth.Truncate(s, width, "…")
}

// WrapText hard-wraps s to the given cell width, preserving any newlines.
func WrapText(s string, width int) []string {
	if width <= 0 || s == "" {
		return []string{s}
	}
	return strings.Split(runewidth.Wrap(s, width), "\n")
}

// WrapWords wraps prose at word boundaries, falling back to hard wrapping for
// words wider than width. Existing whitespace is collapsed.
func WrapWords(s string, width int) []string {
	if width <= 0 {
		return []string{s}
	}
	words := strings.Fields(s)
	if len(words) == 0 {
		return []string{""}
	}
	var lines []string
	cur := ""
	for _, word := range words {
		ww := DisplayWidth(word)
		if ww > width {
			if cur != "" {
				lines = append(lines, cur)
				cur = ""
			}
			parts := WrapText(word, width)
			if len(parts) > 1 {
				lines = append(lines, parts[:len(parts)-1]...)
			}
			cur = parts[len(parts)-1]
			continue
		}
		if cur == "" {
			cur = word
			continue
		}
		if DisplayWidth(cur)+1+ww <= width {
			cur += " " + word
		} else {
			lines = append(lines, cur)
			cur = word
		}
	}
	if cur != "" {
		lines = append(lines, cur)
	}
	if len(lines) == 0 {
		return []string{""}
	}
	return lines
}
