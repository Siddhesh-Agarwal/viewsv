package table

import (
	"reflect"
	"testing"
)

func TestIsCaseSensitiveQuery(t *testing.T) {
	tests := []struct {
		query string
		want  bool
	}{
		{"", false},
		{"foo", false},
		{"123 _-", false},
		{"Foo", true},
		{"FOO", true},
		{"fooBar", true},
		{"Ä", true},
		{"ä", false},
		{"café", false},
		{"Café", true},
		{"日本語", false},
	}
	for _, tt := range tests {
		if got := isCaseSensitiveQuery(tt.query); got != tt.want {
			t.Errorf("isCaseSensitiveQuery(%q) = %v, want %v", tt.query, got, tt.want)
		}
	}
}

func TestSearchGrid(t *testing.T) {
	standard := "Name,Note\nAlice,hello\nBob,HELLO world\nCarol,Hello\nDave,help\n"
	unicodeCSV := "word,other\ncafé,Äpfel\nCAFÉ,äpfel\n"
	tests := []struct {
		name  string
		csv   string
		query string
		want  []Pos
	}{
		{
			name:  "lowercase query is case insensitive",
			csv:   standard,
			query: "hello",
			want:  []Pos{{0, 1}, {1, 1}, {2, 1}},
		},
		{
			name:  "query with uppercase is case sensitive",
			csv:   standard,
			query: "Hello",
			want:  []Pos{{2, 1}},
		},
		{
			name:  "all caps query is case sensitive",
			csv:   standard,
			query: "HELLO",
			want:  []Pos{{1, 1}},
		},
		{
			name:  "matches substring in first column",
			csv:   standard,
			query: "ali",
			want:  []Pos{{0, 0}},
		},
		{
			name:  "case sensitive first column",
			csv:   standard,
			query: "Ali",
			want:  []Pos{{0, 0}},
		},
		{
			name:  "no matches",
			csv:   standard,
			query: "zzz",
			want:  nil,
		},
		{
			name:  "empty query",
			csv:   standard,
			query: "",
			want:  nil,
		},
		{
			name:  "header is not searched",
			csv:   standard,
			query: "Name",
			want:  nil,
		},
		{
			name:  "unicode case insensitive",
			csv:   unicodeCSV,
			query: "café",
			want:  []Pos{{0, 0}, {1, 0}},
		},
		{
			name:  "unicode uppercase query is sensitive",
			csv:   unicodeCSV,
			query: "Äpfel",
			want:  []Pos{{0, 1}},
		},
		{
			name:  "unicode lowercase query matches both cases",
			csv:   unicodeCSV,
			query: "äpfel",
			want:  []Pos{{0, 1}, {1, 1}},
		},
		{
			name:  "embedded newline is searchable",
			csv:   "a,b\n\"line1\nline2\",x\n",
			query: "line2",
			want:  []Pos{{0, 0}},
		},
		{
			name:  "empty grid",
			csv:   "",
			query: "x",
			want:  nil,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			g, err := ParseCSV([]byte(tt.csv), ',', false)
			if err != nil {
				t.Fatalf("parseCSV: %v", err)
			}
			got := searchGrid(g, tt.query)
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("searchGrid(%q) = %#v, want %#v", tt.query, got, tt.want)
			}
		})
	}
}

func TestMatchNavigation(t *testing.T) {
	hits := []Pos{{0, 1}, {0, 3}, {2, 0}}
	tests := []struct {
		name     string
		fn       func([]Pos, int, int) (Pos, bool)
		row, col int
		want     Pos
		wantOK   bool
	}{
		{"next from before first", nextMatch, 0, 0, Pos{0, 1}, true},
		{"next from a match", nextMatch, 0, 1, Pos{0, 3}, true},
		{"next from between", nextMatch, 0, 2, Pos{0, 3}, true},
		{"next between rows", nextMatch, 0, 3, Pos{2, 0}, true},
		{"next wraps at end", nextMatch, 2, 0, Pos{0, 1}, true},
		{"next wraps from after last", nextMatch, 9, 0, Pos{0, 1}, true},
		{"prev from before first wraps", prevMatch, 0, 0, Pos{2, 0}, true},
		{"prev from match wraps back", prevMatch, 0, 1, Pos{2, 0}, true},
		{"prev from last", prevMatch, 0, 3, Pos{0, 1}, true},
		{"prev from last match", prevMatch, 2, 0, Pos{0, 3}, true},
		{"prev wraps from after last", prevMatch, 9, 0, Pos{2, 0}, true},
		{"first from start", firstMatchFrom, 0, 0, Pos{0, 1}, true},
		{"first includes current cell", firstMatchFrom, 0, 1, Pos{0, 1}, true},
		{"first after current", firstMatchFrom, 0, 2, Pos{0, 3}, true},
		{"first wraps after last", firstMatchFrom, 3, 0, Pos{0, 1}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := tt.fn(hits, tt.row, tt.col)
			if got != tt.want || ok != tt.wantOK {
				t.Errorf("(%d,%d) = (%v,%v), want (%v,%v)", tt.row, tt.col, got, ok, tt.want, tt.wantOK)
			}
		})
	}

	for _, fn := range []func([]Pos, int, int) (Pos, bool){nextMatch, prevMatch, firstMatchFrom} {
		if _, ok := fn(nil, 0, 0); ok {
			t.Errorf("empty hits should not yield a match")
		}
	}
}
