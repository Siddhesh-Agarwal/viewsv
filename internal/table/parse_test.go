package table

import (
	"reflect"
	"testing"
)

func TestStripBOM(t *testing.T) {
	tests := []struct {
		name string
		in   []byte
		want []byte
	}{
		{"no bom", []byte("a,b\n"), []byte("a,b\n")},
		{"bom", []byte("\xef\xbb\xbfa,b\n"), []byte("a,b\n")},
		{"bom only", []byte("\xef\xbb\xbf"), []byte{}},
		{"empty", []byte{}, []byte{}},
		{"partial bom untouched", []byte("\xef\xbb"), []byte("\xef\xbb")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := stripBOM(tt.in)
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("stripBOM(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestParseCSV(t *testing.T) {
	tests := []struct {
		name      string
		in        string
		delim     rune
		noHeader  bool
		want      *Grid
		wantError bool
	}{
		{
			name:  "basic with header",
			in:    "name,age\nAlice,30\nBob,25\n",
			delim: ',',
			want: &Grid{
				Header:    []string{"name", "age"},
				Rows:      [][]string{{"Alice", "30"}, {"Bob", "25"}},
				Cols:      2,
				HasHeader: true,
			},
		},
		{
			name:  "quoted fields with commas and escaped quotes",
			in:    "name,note\n\"Smith, John\",\"said \"\"hi\"\"\"\n",
			delim: ',',
			want: &Grid{
				Header:    []string{"name", "note"},
				Rows:      [][]string{{"Smith, John", `said "hi"`}},
				Cols:      2,
				HasHeader: true,
			},
		},
		{
			name:  "embedded newline in quoted field",
			in:    "a,b\n\"line1\nline2\",c\n",
			delim: ',',
			want: &Grid{
				Header:    []string{"a", "b"},
				Rows:      [][]string{{"line1\nline2", "c"}},
				Cols:      2,
				HasHeader: true,
			},
		},
		{
			name:  "ragged rows padded to widest row",
			in:    "a,b,c\n1\n2,3,4,5\n",
			delim: ',',
			want: &Grid{
				Header:    []string{"a", "b", "c", ""},
				Rows:      [][]string{{"1", "", "", ""}, {"2", "3", "4", "5"}},
				Cols:      4,
				HasHeader: true,
			},
		},
		{
			name:  "utf-8 bom stripped",
			in:    "\xef\xbb\xbfname,age\nA,1\n",
			delim: ',',
			want: &Grid{
				Header:    []string{"name", "age"},
				Rows:      [][]string{{"A", "1"}},
				Cols:      2,
				HasHeader: true,
			},
		},
		{
			name:  "crlf line endings",
			in:    "a,b\r\n1,2\r\n",
			delim: ',',
			want: &Grid{
				Header:    []string{"a", "b"},
				Rows:      [][]string{{"1", "2"}},
				Cols:      2,
				HasHeader: true,
			},
		},
		{
			name:  "empty file",
			in:    "",
			delim: ',',
			want:  &Grid{Header: []string{}, Rows: [][]string{}, Cols: 0, HasHeader: true},
		},
		{
			name:  "blank lines only",
			in:    "\n\n\r\n",
			delim: ',',
			want:  &Grid{Header: []string{}, Rows: [][]string{}, Cols: 0, HasHeader: true},
		},
		{
			name:  "header only",
			in:    "a,b\n",
			delim: ',',
			want: &Grid{
				Header:    []string{"a", "b"},
				Rows:      [][]string{},
				Cols:      2,
				HasHeader: true,
			},
		},
		{
			name:     "no header generates column labels",
			in:       "1,2\n3,4\n",
			delim:    ',',
			noHeader: true,
			want: &Grid{
				Header:    []string{"A", "B"},
				Rows:      [][]string{{"1", "2"}, {"3", "4"}},
				Cols:      2,
				HasHeader: false,
			},
		},
		{
			name:     "no header empty file",
			in:       "",
			delim:    ',',
			noHeader: true,
			want:     &Grid{Header: []string{}, Rows: [][]string{}, Cols: 0, HasHeader: false},
		},
		{
			name:  "tab delimiter",
			in:    "a\tb\n1\t2\n",
			delim: '\t',
			want: &Grid{
				Header:    []string{"a", "b"},
				Rows:      [][]string{{"1", "2"}},
				Cols:      2,
				HasHeader: true,
			},
		},
		{
			name:  "trailing empty field preserved",
			in:    "a,b,\n1,2,\n",
			delim: ',',
			want: &Grid{
				Header:    []string{"a", "b", ""},
				Rows:      [][]string{{"1", "2", ""}},
				Cols:      3,
				HasHeader: true,
			},
		},
		{
			name:  "unterminated quote tolerated",
			in:    "a,b\n\"oops,2\n",
			delim: ',',
			want: &Grid{
				Header:    []string{"a", "b"},
				Rows:      [][]string{{"oops,2\n", ""}},
				Cols:      2,
				HasHeader: true,
			},
		},
		{
			name:  "header shorter than data",
			in:    "a\n1,2,3\n",
			delim: ',',
			want: &Grid{
				Header:    []string{"a", "", ""},
				Rows:      [][]string{{"1", "2", "3"}},
				Cols:      3,
				HasHeader: true,
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseCSV([]byte(tt.in), tt.delim, tt.noHeader)
			if tt.wantError {
				if err == nil {
					t.Fatal("expected error, got nil")
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got.Cols != tt.want.Cols || got.HasHeader != tt.want.HasHeader {
				t.Fatalf("Cols=%d HasHeader=%v, want Cols=%d HasHeader=%v", got.Cols, got.HasHeader, tt.want.Cols, tt.want.HasHeader)
			}
			if !reflect.DeepEqual(got.Header, tt.want.Header) {
				t.Errorf("Header = %#v, want %#v", got.Header, tt.want.Header)
			}
			if !reflect.DeepEqual(got.Rows, tt.want.Rows) {
				t.Errorf("Rows = %#v, want %#v", got.Rows, tt.want.Rows)
			}
		})
	}
}

func TestParseCSVPadsRowsToCols(t *testing.T) {
	g, err := ParseCSV([]byte("a,b,c\n1\n"), ',', false)
	if err != nil {
		t.Fatal(err)
	}
	for i, row := range g.Rows {
		if len(row) != g.Cols {
			t.Errorf("row %d has %d fields, want %d", i, len(row), g.Cols)
		}
	}
	if len(g.Header) != g.Cols {
		t.Errorf("header has %d fields, want %d", len(g.Header), g.Cols)
	}
}

func TestSniffDelimiter(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want rune
	}{
		{"comma", "a,b,c\n1,2,3\n4,5,6\n", ','},
		{"tab with commas in text", "name\tnote\nAlice\tlikes a,b,c\nBob\tx,y\n", '\t'},
		{"semicolon", "a;b;c\n1;2;3\n", ';'},
		{"pipe", "a|b|c\n1|2|3\n", '|'},
		{"single column defaults to comma", "hello\nworld\n", ','},
		{"empty defaults to comma", "", ','},
		{"quoted commas", "\"a,b\",c\n\"d,e\",f\n", ','},
		{"ragged comma", "a,b,c\n1,2\n3,4,5\n", ','},
		{"bom before header", "\xef\xbb\xbfa;b\n1;2\n", ';'},
		{"single row semicolon", "a;b;c", ';'},
		{"tab preferred over other characters", "a\tb\nc\td\ne\tf\n", '\t'},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := sniffDelimiter([]byte(tt.in)); got != tt.want {
				t.Errorf("sniffDelimiter(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestDelimiterFromFilename(t *testing.T) {
	tests := []struct {
		name   string
		file   string
		want   rune
		wantOK bool
	}{
		{"csv", "data.csv", ',', true},
		{"upper csv", "DATA.CSV", ',', true},
		{"tsv", "data.tsv", '\t', true},
		{"tab", "data.tab", '\t', true},
		{"txt unknown", "data.txt", 0, false},
		{"no extension", "data", 0, false},
		{"tsv in middle", "data.tsv.txt", 0, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := delimiterFromFilename(tt.file)
			if got != tt.want || ok != tt.wantOK {
				t.Errorf("delimiterFromFilename(%q) = (%q, %v), want (%q, %v)", tt.file, got, ok, tt.want, tt.wantOK)
			}
		})
	}
}

func TestResolveDelimiter(t *testing.T) {
	tests := []struct {
		name     string
		override rune
		filename string
		data     string
		want     rune
	}{
		{"override wins over extension", ';', "data.tsv", "a\tb\n", ';'},
		{"tsv extension ignores content", 0, "data.tsv", "a,b\n1,2\n", '\t'},
		{"csv extension wins", 0, "data.csv", "a\tb\n1\t2\n", ','},
		{"unknown extension sniffs", 0, "data.txt", "a;b\n1;2\n", ';'},
		{"stdin name sniffs", 0, "", "a|b\n1|2\n", '|'},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := resolveDelimiter(tt.override, tt.filename, []byte(tt.data)); got != tt.want {
				t.Errorf("resolveDelimiter(%q, %q) = %q, want %q", tt.override, tt.filename, got, tt.want)
			}
		})
	}
}

func TestParseDelimiterFlag(t *testing.T) {
	tests := []struct {
		name      string
		in        string
		want      rune
		wantError bool
	}{
		{"comma", ",", ',', false},
		{"semicolon", ";", ';', false},
		{"pipe", "|", '|', false},
		{"literal tab", "\t", '\t', false},
		{"backslash t", `\t`, '\t', false},
		{"word tab", "tab", '\t', false},
		{"empty", "", 0, true},
		{"too long", "ab", 0, true},
		{"quote rejected", "\"", 0, true},
		{"newline rejected", "\n", 0, true},
		{"carriage return rejected", "\r", 0, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseDelimiterFlag(tt.in)
			if tt.wantError {
				if err == nil {
					t.Fatalf("ParseDelimiterFlag(%q) expected error, got %q", tt.in, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("ParseDelimiterFlag(%q) unexpected error: %v", tt.in, err)
			}
			if got != tt.want {
				t.Errorf("ParseDelimiterFlag(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestColumnLabels(t *testing.T) {
	tests := []struct {
		n    int
		want []string
	}{
		{0, []string{}},
		{1, []string{"A"}},
		{3, []string{"A", "B", "C"}},
		{26, []string{"A", "Z"}},
		{28, []string{"A", "Z", "AA", "AB"}},
		{53, []string{"A", "Z", "AA", "AZ", "BA"}},
	}
	for _, tt := range tests {
		got := columnLabels(tt.n)
		if len(got) != tt.n {
			t.Errorf("columnLabels(%d) returned %d labels, want %d", tt.n, len(got), tt.n)
			continue
		}
		if len(tt.want) > 0 {
			if got[0] != tt.want[0] || got[len(got)-1] != tt.want[len(tt.want)-1] {
				t.Errorf("columnLabels(%d) = %v, want endpoints %v", tt.n, got, tt.want)
			}
		}
		if tt.n == 28 {
			if !reflect.DeepEqual(got, []string{"A", "B", "C", "D", "E", "F", "G", "H", "I", "J", "K", "L", "M", "N", "O", "P", "Q", "R", "S", "T", "U", "V", "W", "X", "Y", "Z", "AA", "AB"}) {
				t.Errorf("columnLabels(28) = %v", got)
			}
		}
	}
}
