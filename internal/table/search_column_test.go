package table

import (
	"context"
	"reflect"
	"testing"
)

func TestStoreSearchColumnMatchesOnlyRequestedColumn(t *testing.T) {
	csv := "name,note,extra\nalpha,alpha alpha,alpha\nbeta,alpha,ALPHA\nalpha\n"
	lim := DefaultLimits()
	st := mustOpenStore(t, csv, false, lim)
	drainStore(t, st, lim)

	tests := []struct {
		name  string
		col   int
		query string
		want  []Pos
	}{
		{"column 0", 0, "alpha", []Pos{{0, 0}, {2, 0}}},
		{"column 1", 1, "alpha", []Pos{{0, 1}, {1, 1}}},
		{"column 2 matches both cases", 2, "alpha", []Pos{{0, 2}, {1, 2}}},
		{"column 2 uppercase is case sensitive", 2, "ALPHA", []Pos{{1, 2}}},
		{"uppercase no match in column 0", 0, "ALPHA", nil},
		{"empty query", 0, "", nil},
		{"missing column", 3, "alpha", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			hl, err := st.SearchColumn(context.Background(), tt.query, tt.col, lim.HitMemBytes)
			if err != nil {
				t.Fatalf("SearchColumn(%q, %d): %v", tt.query, tt.col, err)
			}
			if hl == nil {
				t.Fatal("SearchColumn returned nil hit list")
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
