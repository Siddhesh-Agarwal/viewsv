package table

import (
	"context"
	"reflect"
	"strings"
	"testing"
)

func TestStoreSearchRegex(t *testing.T) {
	csv := "h1,h2,h3\nAlpha,beta,123\ngamma,ALPHA,456\nfoo42,bar,789\nalpha\n"
	lim := DefaultLimits()
	st := mustOpenStore(t, csv, false, lim)
	drainStore(t, st, lim)

	tests := []struct {
		name  string
		query string
		want  []Pos
	}{
		{"case sensitive by default", "alpha", []Pos{{3, 0}}},
		{"inline case insensitive flag", "(?i)alpha", []Pos{{0, 0}, {1, 1}, {3, 0}}},
		{"escapes and anchors", `^foo\d+$`, []Pos{{2, 0}}},
		{"repeated uppercase class", `[A-Z]{2,}`, []Pos{{1, 1}}},
		{"no matches", "nomatch", nil},
		{"empty query", "", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			hl, err := st.SearchRegex(context.Background(), tt.query, lim.HitMemBytes)
			if err != nil {
				t.Fatalf("SearchRegex(%q): %v", tt.query, err)
			}
			if hl == nil {
				t.Fatal("SearchRegex returned nil hit list")
			}
			t.Cleanup(func() { hl.Close() })
			if got := hl.Count(); got != len(tt.want) {
				t.Errorf("count = %d, want %d", got, len(tt.want))
			}
			flags, err := hl.FlagsForRows(0, 10)
			if err != nil {
				t.Fatalf("FlagsForRows: %v", err)
			}
			if want := hitSet(tt.want); !reflect.DeepEqual(flags, want) {
				t.Errorf("flags = %#v, want %#v", flags, want)
			}
		})
	}
}

func TestStoreSearchColumnRegex(t *testing.T) {
	csv := "h1,h2,h3\nAlpha,beta,123\ngamma,ALPHA,456\nfoo42,bar,789\nalpha\n"
	lim := DefaultLimits()
	st := mustOpenStore(t, csv, false, lim)
	drainStore(t, st, lim)

	tests := []struct {
		name  string
		col   int
		query string
		want  []Pos
	}{
		{"column 1 case insensitive", 1, "(?i)alpha", []Pos{{1, 1}}},
		{"column 1 lowercase words", 1, `^[a-z]+$`, []Pos{{0, 1}, {2, 1}}},
		{"column 2 digits", 2, `^\d+$`, []Pos{{0, 2}, {1, 2}, {2, 2}}},
		{"missing column", 4, `.*`, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			hl, err := st.SearchColumnRegex(context.Background(), tt.query, tt.col, lim.HitMemBytes)
			if err != nil {
				t.Fatalf("SearchColumnRegex(%q, %d): %v", tt.query, tt.col, err)
			}
			if hl == nil {
				t.Fatal("SearchColumnRegex returned nil hit list")
			}
			t.Cleanup(func() { hl.Close() })
			flags, err := hl.FlagsForRows(0, 10)
			if err != nil {
				t.Fatalf("FlagsForRows: %v", err)
			}
			if want := hitSet(tt.want); !reflect.DeepEqual(flags, want) {
				t.Errorf("flags = %#v, want %#v", flags, want)
			}
		})
	}
}

func TestStoreSearchRegexInvalidPattern(t *testing.T) {
	csv := "a,b\nx,y\n"
	lim := DefaultLimits()
	st := mustOpenStore(t, csv, false, lim)
	drainStore(t, st, lim)

	for _, search := range []func() (*HitList, error){
		func() (*HitList, error) {
			return st.SearchRegex(context.Background(), "[", lim.HitMemBytes)
		},
		func() (*HitList, error) {
			return st.SearchColumnRegex(context.Background(), "(", 0, lim.HitMemBytes)
		},
	} {
		hl, err := search()
		if err == nil {
			if hl != nil {
				hl.Close()
			}
			t.Fatal("invalid regex returned nil error")
		}
		if hl != nil {
			hl.Close()
			t.Error("invalid regex returned a hit list")
		}
		if !strings.Contains(err.Error(), "invalid regex") {
			t.Errorf("error = %q, want invalid regex context", err)
		}
	}
}
