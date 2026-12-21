package table

import (
	"context"
	"encoding/csv"
	"fmt"
	"io"
	"regexp"
	"strings"
	"unicode"
)

// Pos identifies a data cell by zero-based row and column.
type Pos struct {
	Row int
	Col int
}

// isCaseSensitiveQuery reports whether query contains an uppercase letter.
// Queries with no uppercase letters match case-insensitively.
func isCaseSensitiveQuery(query string) bool {
	for _, r := range query {
		if unicode.IsUpper(r) {
			return true
		}
	}
	return false
}

func cellMatches(value, query string, sensitive bool) bool {
	if !sensitive {
		value = strings.ToLower(value)
		query = strings.ToLower(query)
	}
	return strings.Contains(value, query)
}

// searchGrid returns all data cells containing query, in row-major order.
// Header cells are not searched.
func searchGrid(g *Grid, query string) []Pos {
	if g == nil || query == "" {
		return nil
	}
	sensitive := isCaseSensitiveQuery(query)
	var hits []Pos
	for r, row := range g.Rows {
		for c := 0; c < g.Cols && c < len(row); c++ {
			if cellMatches(row[c], query, sensitive) {
				hits = append(hits, Pos{Row: r, Col: c})
			}
		}
	}
	return hits
}

func newCellMatcher(query string, regex bool) (func(string) bool, error) {
	if regex {
		re, err := regexp.Compile(query)
		if err != nil {
			return nil, fmt.Errorf("invalid regex: %w", err)
		}
		return re.MatchString, nil
	}
	sensitive := isCaseSensitiveQuery(query)
	return func(value string) bool { return cellMatches(value, query, sensitive) }, nil
}

// search streams the backing file and returns all data cells matching query.
// The store must not be closed and its scan must have reached EOF.
func (s *csvStore) search(ctx context.Context, query string, col int, regex bool, memLimit int) (*HitList, error) {
	if query == "" {
		return NewHitList(memLimit), nil
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	match, err := newCellMatcher(query, regex)
	if err != nil {
		return nil, err
	}

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil, ErrTableStoreClosed
	}
	if !s.done {
		s.mu.Unlock()
		return nil, fmt.Errorf("search: table scan not complete")
	}
	file := s.in.file
	baseOffset := s.baseOffset
	totalBytes := s.totalBytes
	expectHeader := !s.noHeader && s.cols > 0
	delim := s.delim
	start, expectedRows := s.visibleWindowLocked()
	searchOffset := baseOffset
	skipRows := 0
	if start > 0 {
		ref, ok, err := s.ix.Lookup(start)
		if err != nil {
			s.mu.Unlock()
			return nil, err
		}
		if !ok {
			s.mu.Unlock()
			return nil, fmt.Errorf("search: row %d: no block", start)
		}
		searchOffset = ref.Offset
		skipRows = start - ref.StartRow
		expectHeader = false
	}
	s.mu.Unlock()

	if expectedRows == 0 {
		return NewHitList(memLimit), nil
	}

	// Read from the backing file at the window start so a leading UTF-8 BOM
	// is skipped and each search has its own cursor. Regular files are bounded
	// to the size snapshot taken when they were opened.
	length := int64(1) << 62
	if totalBytes >= 0 {
		length = max(int64(0), totalBytes-searchOffset)
	}
	sr := io.NewSectionReader(file, searchOffset, length)
	r := csv.NewReader(sr)
	r.Comma = delim
	r.FieldsPerRecord = -1
	r.LazyQuotes = true

	hits := NewHitList(memLimit)
	if expectHeader {
		_, err := r.Read()
		if err == io.EOF {
			err = io.ErrUnexpectedEOF
		}
		if err != nil {
			hits.Close()
			return nil, s.wrapScanError(err)
		}
	}
	for i := 0; i < skipRows; i++ {
		if _, err := r.Read(); err != nil {
			if err == io.EOF {
				err = io.ErrUnexpectedEOF
			}
			hits.Close()
			return nil, s.wrapScanError(err)
		}
	}

	for row := 0; row < expectedRows; row++ {
		if err := ctx.Err(); err != nil {
			hits.Close()
			return nil, err
		}
		rec, err := r.Read()
		if err == io.EOF {
			err = io.ErrUnexpectedEOF
		}
		if err != nil {
			hits.Close()
			return nil, s.wrapScanError(err)
		}
		for c, value := range rec {
			if col >= 0 && c != col {
				continue
			}
			if match(value) {
				if err := hits.Append(Pos{Row: row, Col: c}); err != nil {
					hits.Close()
					return nil, err
				}
			}
		}
	}
	return hits, nil
}

// firstMatchFrom returns the first match at or after (row, col) in row-major
// order, wrapping to the first match. It is used when a search completes.
func firstMatchFrom(hits []Pos, row, col int) (Pos, bool) {
	for _, p := range hits {
		if p.Row > row || (p.Row == row && p.Col >= col) {
			return p, true
		}
	}
	if len(hits) > 0 {
		return hits[0], true
	}
	return Pos{}, false
}

// nextMatch returns the first match strictly after (row, col), wrapping.
func nextMatch(hits []Pos, row, col int) (Pos, bool) {
	for _, p := range hits {
		if p.Row > row || (p.Row == row && p.Col > col) {
			return p, true
		}
	}
	if len(hits) > 0 {
		return hits[0], true
	}
	return Pos{}, false
}

// prevMatch returns the last match strictly before (row, col), wrapping.
func prevMatch(hits []Pos, row, col int) (Pos, bool) {
	for i := len(hits) - 1; i >= 0; i-- {
		p := hits[i]
		if p.Row < row || (p.Row == row && p.Col < col) {
			return p, true
		}
	}
	if len(hits) > 0 {
		return hits[len(hits)-1], true
	}
	return Pos{}, false
}
