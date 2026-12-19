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

// search streams the backing file and returns all data cells matching query.
// The store must not be closed and its scan must have reached EOF.
func (s *Store) Search(ctx context.Context, query string, memLimit int) (*HitList, error) {
	return s.search(ctx, query, -1, false, memLimit)
}

// SearchRegex is like Search but treats query as a regular expression.
func (s *Store) SearchRegex(ctx context.Context, query string, memLimit int) (*HitList, error) {
	return s.search(ctx, query, -1, true, memLimit)
}

// SearchColumn is like Search but only examines data cells in column col.
func (s *Store) SearchColumn(ctx context.Context, query string, col, memLimit int) (*HitList, error) {
	return s.search(ctx, query, col, false, memLimit)
}

// SearchColumnRegex is like SearchColumn but treats query as a regular expression.
func (s *Store) SearchColumnRegex(ctx context.Context, query string, col, memLimit int) (*HitList, error) {
	return s.search(ctx, query, col, true, memLimit)
}

func (s *Store) search(ctx context.Context, query string, col int, regex bool, memLimit int) (*HitList, error) {
	if query == "" {
		return NewHitList(memLimit), nil
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	var match func(string) bool
	if regex {
		re, err := regexp.Compile(query)
		if err != nil {
			return nil, fmt.Errorf("invalid regex: %w", err)
		}
		match = re.MatchString
	} else {
		sensitive := isCaseSensitiveQuery(query)
		match = func(value string) bool { return cellMatches(value, query, sensitive) }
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
	expectedRows := s.publishedRows
	expectHeader := !s.noHeader && s.cols > 0
	delim := s.delim
	s.mu.Unlock()

	// Read from the backing file at baseOffset so a leading UTF-8 BOM is
	// skipped and each search has its own cursor. Regular files are bounded to
	// the size snapshot taken when they were opened.
	length := int64(1) << 62
	if totalBytes >= 0 {
		length = max(int64(0), totalBytes-baseOffset)
	}
	sr := io.NewSectionReader(file, baseOffset, length)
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

	row := 0
	for {
		if err := ctx.Err(); err != nil {
			hits.Close()
			return nil, err
		}
		rec, err := r.Read()
		if err == io.EOF {
			if row < expectedRows {
				hits.Close()
				return nil, s.wrapScanError(io.ErrUnexpectedEOF)
			}
			break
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
		row++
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
