package main

import (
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

// searchGrid returns all data cells containing query, in row-major order.
// Header cells are not searched.
func searchGrid(g *Grid, query string) []Pos {
	if g == nil || query == "" {
		return nil
	}
	sensitive := isCaseSensitiveQuery(query)
	needle := query
	if !sensitive {
		needle = strings.ToLower(query)
	}
	var hits []Pos
	for r, row := range g.Rows {
		for c := 0; c < g.Cols && c < len(row); c++ {
			hay := row[c]
			if !sensitive {
				hay = strings.ToLower(hay)
			}
			if strings.Contains(hay, needle) {
				hits = append(hits, Pos{Row: r, Col: c})
			}
		}
	}
	return hits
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
