package table

import (
	"bytes"
	"encoding/csv"
	"fmt"
	"path/filepath"
	"strings"
	"unicode/utf8"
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

// ParseCSV parses delimiter-separated data with encoding/csv. When noHeader is
// true the first record is data and spreadsheet-style labels (A, B, ...) are
// generated for the header row.
func ParseCSV(data []byte, delim rune, noHeader bool) (*Grid, error) {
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

// ParseDelimiterFlag parses the -d value: a single rune, `\t`, or "tab".
func ParseDelimiterFlag(s string) (rune, error) {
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
