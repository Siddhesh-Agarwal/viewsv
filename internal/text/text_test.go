package text

import (
	"reflect"
	"strings"
	"testing"
)

func TestSanitize(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{"plain ascii", "hello world", "hello world"},
		{"unicode preserved", "héllo 世界", "héllo 世界"},
		{"newline escaped", "a\nb", `a\nb`},
		{"carriage return escaped", "a\rb", `a\rb`},
		{"tab escaped", "a\tb", `a\tb`},
		{"nul escaped", "a\x00b", "a^@b"},
		{"esc escaped", "\x1b[31mred\x1b[0m", "^[[31mred^[[0m"},
		{"bell escaped", "ring\x07", "ring^G"},
		{"del escaped", "x\x7f", "x^?"},
		{"c1 escaped", "a\u0085b", `a\u0085b`},
		{"invalid utf8 replaced", string([]byte{'a', 0xff, 'b'}), "a\uFFFDb"},
		{"line separator escaped", "a\u2028b", `a\u2028b`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Sanitize(tt.in); got != tt.want {
				t.Errorf("sanitize(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestTruncate(t *testing.T) {
	tests := []struct {
		name  string
		in    string
		width int
		want  string
	}{
		{"fits exactly", "abc", 3, "abc"},
		{"shorter than width", "ab", 5, "ab"},
		{"ascii truncated", "abcdef", 4, "abc…"},
		{"width one truncated", "abc", 1, "…"},
		{"width zero", "abc", 0, ""},
		{"negative width", "abc", -2, ""},
		{"empty", "", 4, ""},
		{"wide chars truncated at boundary", "你好世界", 5, "你好…"},
		{"wide chars do not split", "你好世界", 4, "你…"},
		{"wide chars fit", "你好", 4, "你好"},
		{"mixed width", "a你b", 3, "a…"},
		{"exact fit after wide", "a你", 3, "a你"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Truncate(tt.in, tt.width)
			if got != tt.want {
				t.Errorf("truncate(%q, %d) = %q, want %q", tt.in, tt.width, got, tt.want)
			}
			if tt.width > 0 && DisplayWidth(got) > tt.width {
				t.Errorf("truncate(%q, %d) = %q has width %d > %d", tt.in, tt.width, got, DisplayWidth(got), tt.width)
			}
		})
	}
}

func TestWrapWords(t *testing.T) {
	tests := []struct {
		name  string
		in    string
		width int
		want  []string
	}{
		{"empty", "", 10, []string{""}},
		{"fits", "hello world", 20, []string{"hello world"}},
		{"wraps at spaces", "hello world foo", 10, []string{"hello", "world foo"}},
		{"long word hard wraps", "abcdefghij", 4, []string{"abcd", "efgh", "ij"}},
		{"long word after short", "a abcdefghij", 4, []string{"a", "abcd", "efgh", "ij"}},
		{"collapses whitespace", "  a   b\n c ", 10, []string{"a b c"}},
		{"zero width returns input", "a b", 0, []string{"a b"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := WrapWords(tt.in, tt.width)
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("wrapWords(%q, %d) = %#v, want %#v", tt.in, tt.width, got, tt.want)
			}
		})
	}
}

func TestWrapText(t *testing.T) {
	tests := []struct {
		name  string
		in    string
		width int
		want  []string
	}{
		{"empty", "", 4, []string{""}},
		{"short", "abc", 4, []string{"abc"}},
		{"ascii wrap", "abcdef", 4, []string{"abcd", "ef"}},
		{"exact", "abcd", 4, []string{"abcd"}},
		{"wide wrap", "你好世界", 4, []string{"你好", "世界"}},
		{"wide exceeding narrow width", "你好", 1, []string{"你", "好"}},
		{"existing newlines", "ab\ncd", 10, []string{"ab", "cd"}},
		{"zero width", "abc", 0, []string{"abc"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := WrapText(tt.in, tt.width)
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("wrapText(%q, %d) = %#v, want %#v", tt.in, tt.width, got, tt.want)
			}
		})
	}
}

func TestWidthsFor(t *testing.T) {
	long := strings.Repeat("x", 100)
	tests := []struct {
		name     string
		header   []string
		rows     [][]string
		cols     int
		maxWidth int
		want     []int
	}{
		{
			name:     "wide and unicode",
			header:   []string{"name", "note", "wide", ""},
			rows:     [][]string{{"Alice", long, "東京", ""}},
			cols:     4,
			maxWidth: 40,
			want:     []int{5, 40, 4, 1},
		},
		{
			name:     "escaped control characters count toward width",
			header:   []string{"a", "b"},
			rows:     [][]string{{"\x1b", "x"}},
			cols:     2,
			maxWidth: 40,
			want:     []int{2, 1},
		},
		{
			name:     "missing cells count as empty",
			header:   []string{"h"},
			rows:     [][]string{{}},
			cols:     1,
			maxWidth: 40,
			want:     []int{1},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := WidthsFor(tt.header, tt.rows, tt.cols, tt.maxWidth)
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("WidthsFor = %v, want %v", got, tt.want)
			}
		})
	}
}
