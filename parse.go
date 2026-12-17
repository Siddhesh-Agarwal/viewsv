package main

import (
	"bytes"
	"encoding/csv"
	"fmt"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/mattn/go-runewidth"
)

const (
	defaultDelimiter = ','
	sniffSampleBytes = 64 * 1024
)

// Grid is a parsed table. Header always has length Cols; every data row is
// padded or kept to exactly Cols fields.
type Grid struct {
	Header    []string
	Rows      [][]string
	Cols      int
	HasHeader bool
}

func stripBOM(data []byte) []byte {
	return bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
}

// parseCSV parses delimiter-separated data with encoding/csv. When noHeader is
// true the first record is data and spreadsheet-style labels (A, B, ...) are
// generated for the header row.
func parseCSV(data []byte, delim rune, noHeader bool) (*Grid, error) {
	data = stripBOM(data)
	r := csv.NewReader(bytes.NewReader(data))
	r.Comma = delim
	r.FieldsPerRecord = -1
	r.LazyQuotes = true

	records, err := r.ReadAll()
	if err != nil {
		return nil, fmt.Errorf("parse CSV: %w", err)
	}

	cols := 0
	for _, rec := range records {
		if len(rec) > cols {
			cols = len(rec)
		}
	}
	pad := func(rec []string) []string {
		out := make([]string, cols)
		copy(out, rec)
		return out
	}

	g := &Grid{Cols: cols, HasHeader: !noHeader}
	if noHeader {
		g.Header = columnLabels(cols)
		g.Rows = make([][]string, len(records))
		for i, rec := range records {
			g.Rows[i] = pad(rec)
		}
		return g, nil
	}
	if len(records) == 0 {
		g.Header = []string{}
		g.Rows = [][]string{}
		return g, nil
	}
	g.Header = pad(records[0])
	g.Rows = make([][]string, 0, len(records)-1)
	for _, rec := range records[1:] {
		g.Rows = append(g.Rows, pad(rec))
	}
	return g, nil
}

// delimiterFromFilename infers a delimiter from the file extension.
func delimiterFromFilename(name string) (rune, bool) {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".csv":
		return ',', true
	case ".tsv", ".tab":
		return '\t', true
	}
	return 0, false
}

// resolveDelimiter picks the delimiter: explicit flag, then extension, then
// content sniffing.
func resolveDelimiter(override rune, filename string, data []byte) rune {
	if override != 0 {
		return override
	}
	if d, ok := delimiterFromFilename(filename); ok {
		return d
	}
	return sniffDelimiter(data)
}

// sniffDelimiter chooses the candidate that yields the most consistent field
// count (at least two fields) over the first records of the file.
func sniffDelimiter(data []byte) rune {
	data = stripBOM(data)
	sample := data
	if len(sample) > sniffSampleBytes {
		sample = sample[:sniffSampleBytes]
		if i := bytes.LastIndexByte(sample, '\n'); i >= 0 {
			sample = sample[:i+1]
		}
	}

	candidates := []rune{',', '\t', ';', '|'}
	best := defaultDelimiter
	bestConsistency := 0.0
	bestFields := 0
	for _, d := range candidates {
		r := csv.NewReader(bytes.NewReader(sample))
		r.Comma = d
		r.FieldsPerRecord = -1
		r.LazyQuotes = true

		counts := make(map[int]int)
		total := 0
		for total < 50 {
			rec, err := r.Read()
			if err != nil {
				break
			}
			counts[len(rec)]++
			total++
		}
		if total == 0 {
			continue
		}
		modeFields, modeCount := 0, 0
		for fields, count := range counts {
			if count > modeCount || (count == modeCount && fields > modeFields) {
				modeFields, modeCount = fields, count
			}
		}
		if modeFields < 2 {
			continue
		}
		consistency := float64(modeCount) / float64(total)
		if consistency > bestConsistency || (consistency == bestConsistency && modeFields > bestFields) {
			best = d
			bestConsistency = consistency
			bestFields = modeFields
		}
	}
	return best
}

// validDelim mirrors encoding/csv's accepted delimiters.
func validDelim(r rune) bool {
	return r != 0 && r != '"' && r != '\r' && r != '\n' && utf8.ValidRune(r) && r != utf8.RuneError
}

// parseDelimiterFlag parses the -d value: a single rune, `\t`, or "tab".
func parseDelimiterFlag(s string) (rune, error) {
	if s == `\t` || strings.EqualFold(s, "tab") {
		return '\t', nil
	}
	if utf8.RuneCountInString(s) != 1 {
		return 0, fmt.Errorf("delimiter must be a single character, got %q", s)
	}
	r, _ := utf8.DecodeRuneInString(s)
	if !validDelim(r) {
		return 0, fmt.Errorf("invalid delimiter %q", s)
	}
	return r, nil
}

// columnLabels returns A, B, ..., Z, AA, AB, ... for n columns.
func columnLabels(n int) []string {
	labels := make([]string, n)
	for i := 0; i < n; i++ {
		labels[i] = columnLabel(i)
	}
	return labels
}

func columnLabel(i int) string {
	var b []byte
	for i >= 0 {
		b = append([]byte{byte('A' + i%26)}, b...)
		i = i/26 - 1
	}
	return string(b)
}

// sanitize makes a cell safe to print: valid UTF-8, control characters and
// line/paragraph separators shown as visible escapes.
func sanitize(s string) string {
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

func displayWidth(s string) int {
	return runewidth.StringWidth(s)
}

// widthsFor measures every column, capping widths at maxWidth cells with a
// minimum of 1. Missing header cells and missing row fields count as empty.
func widthsFor(header []string, rows [][]string, cols, maxWidth int) []int {
	widths := make([]int, cols)
	for c := 0; c < cols; c++ {
		w := 0
		if c < len(header) {
			w = displayWidth(sanitize(header[c]))
		}
		for r := range rows {
			if c < len(rows[r]) {
				if cw := displayWidth(sanitize(rows[r][c])); cw > w {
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

// truncate shortens s to at most width terminal cells, ending with an ellipsis
// when content is cut. It never splits a wide character or grapheme cluster.
func truncate(s string, width int) string {
	if width <= 0 {
		return ""
	}
	if displayWidth(s) <= width {
		return s
	}
	return runewidth.Truncate(s, width, "…")
}

// wrapText hard-wraps s to the given cell width, preserving any newlines.
func wrapText(s string, width int) []string {
	if width <= 0 || s == "" {
		return []string{s}
	}
	return strings.Split(runewidth.Wrap(s, width), "\n")
}

// wrapWords wraps prose at word boundaries, falling back to hard wrapping for
// words wider than width. Existing whitespace is collapsed.
func wrapWords(s string, width int) []string {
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
		ww := displayWidth(word)
		if ww > width {
			if cur != "" {
				lines = append(lines, cur)
				cur = ""
			}
			parts := wrapText(word, width)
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
		if displayWidth(cur)+1+ww <= width {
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
