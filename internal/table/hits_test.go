package table

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func hitSet(positions []Pos) map[Pos]struct{} {
	if len(positions) == 0 {
		return nil
	}
	set := make(map[Pos]struct{}, len(positions))
	for _, p := range positions {
		set[p] = struct{}{}
	}
	return set
}

func newLoadedHitList(t *testing.T, memLimit int, hits []Pos) *HitList {
	t.Helper()
	hl := NewHitList(memLimit)
	for _, p := range hits {
		if err := hl.Append(p); err != nil {
			hl.Close()
			t.Fatalf("append(%v): %v", p, err)
		}
	}
	t.Cleanup(func() { hl.Close() })
	return hl
}

func TestHitListQueriesMemoryAndSpilled(t *testing.T) {
	hits := []Pos{{0, 1}, {0, 3}, {2, 0}}
	cases := []struct {
		name     string
		op       func(*HitList, int, int) (Pos, bool, error)
		row, col int
		want     Pos
		wantOK   bool
	}{
		{"next from before first", (*HitList).NextFrom, 0, 0, Pos{0, 1}, true},
		{"next from a match", (*HitList).NextFrom, 0, 1, Pos{0, 3}, true},
		{"next from between", (*HitList).NextFrom, 0, 2, Pos{0, 3}, true},
		{"next between rows", (*HitList).NextFrom, 0, 3, Pos{2, 0}, true},
		{"next wraps at end", (*HitList).NextFrom, 2, 0, Pos{0, 1}, true},
		{"next wraps from after last", (*HitList).NextFrom, 9, 0, Pos{0, 1}, true},
		{"prev from before first wraps", (*HitList).PrevFrom, 0, 0, Pos{2, 0}, true},
		{"prev from match wraps back", (*HitList).PrevFrom, 0, 1, Pos{2, 0}, true},
		{"prev from last", (*HitList).PrevFrom, 0, 3, Pos{0, 1}, true},
		{"prev from last match", (*HitList).PrevFrom, 2, 0, Pos{0, 3}, true},
		{"prev wraps from after last", (*HitList).PrevFrom, 9, 0, Pos{2, 0}, true},
		{"first from start", (*HitList).FirstFrom, 0, 0, Pos{0, 1}, true},
		{"first includes current cell", (*HitList).FirstFrom, 0, 1, Pos{0, 1}, true},
		{"first after current", (*HitList).FirstFrom, 0, 2, Pos{0, 3}, true},
		{"first wraps after last", (*HitList).FirstFrom, 3, 0, Pos{0, 1}, true},
	}
	modes := []struct {
		name      string
		memLimit  int
		wantInMem bool
	}{
		{"memory", 1 << 20, true},
		{"spilled", 32, false},
	}
	for _, mode := range modes {
		t.Run(mode.name, func(t *testing.T) {
			hl := newLoadedHitList(t, mode.memLimit, hits)
			if got := hl.InMemory(); got != mode.wantInMem {
				t.Fatalf("inMemory() = %v, want %v", got, mode.wantInMem)
			}
			if got := hl.Count(); got != len(hits) {
				t.Fatalf("count() = %d, want %d", got, len(hits))
			}
			for _, tc := range cases {
				t.Run(tc.name, func(t *testing.T) {
					got, ok, err := tc.op(hl, tc.row, tc.col)
					if err != nil {
						t.Fatalf("error: %v", err)
					}
					if got != tc.want || ok != tc.wantOK {
						t.Errorf("(%d,%d) = (%v,%v), want (%v,%v)", tc.row, tc.col, got, ok, tc.want, tc.wantOK)
					}
				})
			}

			flagCases := []struct {
				name       string
				start, end int
				want       map[Pos]struct{}
			}{
				{"row 0", 0, 1, hitSet([]Pos{{0, 1}, {0, 3}})},
				{"rows 0-2", 0, 3, hitSet(hits)},
				{"empty range", 3, 5, nil},
			}
			for _, fc := range flagCases {
				t.Run("flags "+fc.name, func(t *testing.T) {
					got, err := hl.FlagsForRows(fc.start, fc.end)
					if err != nil {
						t.Fatalf("flagsForRows(%d,%d): %v", fc.start, fc.end, err)
					}
					if !reflect.DeepEqual(got, fc.want) {
						t.Errorf("flagsForRows(%d,%d) = %#v, want %#v", fc.start, fc.end, got, fc.want)
					}
				})
			}
		})
	}
}

func TestHitListCloseRejectsOperations(t *testing.T) {
	modes := []struct {
		name     string
		memLimit int
	}{
		{"memory", 1 << 20},
		{"spilled", 32},
	}
	for _, mode := range modes {
		t.Run(mode.name, func(t *testing.T) {
			hl := NewHitList(mode.memLimit)
			for _, p := range []Pos{{0, 1}, {0, 3}, {2, 0}} {
				if err := hl.Append(p); err != nil {
					t.Fatal(err)
				}
			}
			if err := hl.Close(); err != nil {
				t.Fatalf("first close = %v, want nil", err)
			}
			if err := hl.Close(); err != nil {
				t.Fatalf("second close = %v, want nil", err)
			}
			if err := hl.Append(Pos{4, 4}); err == nil {
				t.Error("append after close = nil error, want error")
			}
			if _, _, err := hl.FirstFrom(0, 0); err == nil {
				t.Error("firstFrom after close = nil error, want error")
			}
			if _, _, err := hl.NextFrom(0, 0); err == nil {
				t.Error("nextFrom after close = nil error, want error")
			}
			if _, _, err := hl.PrevFrom(0, 0); err == nil {
				t.Error("prevFrom after close = nil error, want error")
			}
			if _, err := hl.FlagsForRows(0, 5); err == nil {
				t.Error("flagsForRows after close = nil error, want error")
			}
		})
	}
}

func TestStoreSearchMatchesGridOracle(t *testing.T) {
	standard := "Name,Note\nAlice,hello\nBob,HELLO world\nCarol,Hello\nDave,help\n"
	unicodeCSV := "word,other\ncafé,Äpfel\nCAFÉ,äpfel\n"
	cases := []struct {
		name     string
		csv      string
		noHeader bool
		query    string
	}{
		{"lowercase query is case insensitive", standard, false, "hello"},
		{"query with uppercase is case sensitive", standard, false, "Hello"},
		{"all caps query is case sensitive", standard, false, "HELLO"},
		{"matches substring in first column", standard, false, "ali"},
		{"case sensitive first column", standard, false, "Ali"},
		{"no matches", standard, false, "zzz"},
		{"empty query", standard, false, ""},
		{"header is not searched", standard, false, "Name"},
		{"unicode case insensitive", unicodeCSV, false, "café"},
		{"unicode uppercase query is sensitive", unicodeCSV, false, "Äpfel"},
		{"unicode lowercase query matches both cases", unicodeCSV, false, "äpfel"},
		{"embedded newline is searchable", "a,b\n\"line1\nline2\",x\n", false, "line2"},
		{"empty grid", "", false, "x"},
		{"ragged rows padded to widest row", "a,b,c\nfoo\nbar,baz,qux,extra\n", false, "baz"},
		{"ragged rows search extra column", "a,b,c\nfoo\nbar,baz,qux,extra\n", false, "a"},
		{"no header searches first record", "x,b\nc,x\n", true, "x"},
		{"utf-8 bom stripped", "\xef\xbb\xbfname,note\nAlice,hello\n", false, "hello"},
	}
	modes := []struct {
		name     string
		memLimit int
	}{
		{"large memory", 1 << 20},
		{"tiny spill", 32},
	}
	for _, mode := range modes {
		for _, tc := range cases {
			t.Run(mode.name+"/"+tc.name, func(t *testing.T) {
				lim := DefaultLimits()
				lim.HitMemBytes = mode.memLimit
				st := mustOpenStore(t, tc.csv, tc.noHeader, lim)
				drainStore(t, st, lim)

				hl, err := st.Search(context.Background(), tc.query, lim.HitMemBytes)
				if err != nil {
					t.Fatalf("search(%q): %v", tc.query, err)
				}
				if hl == nil {
					t.Fatal("search returned nil hit list")
				}
				t.Cleanup(func() { hl.Close() })

				oracle, err := ParseCSV([]byte(tc.csv), ',', tc.noHeader)
				if err != nil {
					t.Fatalf("oracle ParseCSV: %v", err)
				}
				want := searchGrid(oracle, tc.query)
				if got := hl.Count(); got != len(want) {
					t.Errorf("count() = %d, want %d", got, len(want))
				}
				flags, err := hl.FlagsForRows(0, len(oracle.Rows)+1)
				if err != nil {
					t.Fatalf("flagsForRows: %v", err)
				}
				if wantSet := hitSet(want); !reflect.DeepEqual(flags, wantSet) {
					t.Errorf("flagsForRows = %#v, want %#v", flags, wantSet)
				}
			})
		}
	}
}

func TestStoreSearchExactCountWhileSpilled(t *testing.T) {
	var b strings.Builder
	b.WriteString("a,b\n")
	for i := 0; i < 10; i++ {
		b.WriteString("x,x\n")
	}
	lim := DefaultLimits()
	lim.HitMemBytes = 32
	st := mustOpenStore(t, b.String(), false, lim)
	drainStore(t, st, lim)

	hl, err := st.Search(context.Background(), "x", lim.HitMemBytes)
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	if hl == nil {
		t.Fatal("search returned nil hit list")
	}
	t.Cleanup(func() { hl.Close() })

	if got := hl.Count(); got != 20 {
		t.Errorf("count() = %d, want 20", got)
	}
	if hl.InMemory() {
		t.Error("inMemory() = true, want false for spilled list")
	}
	flags, err := hl.FlagsForRows(0, 10)
	if err != nil {
		t.Fatalf("flagsForRows(0,10): %v", err)
	}
	if len(flags) != 20 {
		t.Errorf("flagsForRows(0,10) has %d positions, want 20", len(flags))
	}
	for r := 0; r < 10; r++ {
		for c := 0; c < 2; c++ {
			if _, ok := flags[Pos{Row: r, Col: c}]; !ok {
				t.Errorf("flagsForRows missing (%d,%d)", r, c)
			}
		}
	}

	checks := []struct {
		name     string
		op       func(*HitList, int, int) (Pos, bool, error)
		row, col int
		want     Pos
	}{
		{"first from start", (*HitList).FirstFrom, 0, 0, Pos{0, 0}},
		{"first from last", (*HitList).FirstFrom, 9, 1, Pos{9, 1}},
		{"first wraps after last", (*HitList).FirstFrom, 10, 0, Pos{0, 0}},
		{"next advances", (*HitList).NextFrom, 0, 0, Pos{0, 1}},
		{"next wraps at end", (*HitList).NextFrom, 9, 1, Pos{0, 0}},
		{"prev moves back", (*HitList).PrevFrom, 9, 1, Pos{9, 0}},
		{"prev wraps at start", (*HitList).PrevFrom, 0, 0, Pos{9, 1}},
	}
	for _, ck := range checks {
		t.Run(ck.name, func(t *testing.T) {
			got, ok, err := ck.op(hl, ck.row, ck.col)
			if err != nil {
				t.Fatalf("error: %v", err)
			}
			if got != ck.want || !ok {
				t.Errorf("(%d,%d) = (%v,%v), want (%v,true)", ck.row, ck.col, got, ok, ck.want)
			}
		})
	}
}

func TestStoreSearchRegularFileSnapshot(t *testing.T) {
	const original = "a,b\nfirst,needle\nsecond,y\n"
	const originalSize = int64(len(original))
	newIndexedFileStore := func(t *testing.T) (*Store, string) {
		t.Helper()
		path := filepath.Join(t.TempDir(), "data.csv")
		if err := os.WriteFile(path, []byte(original), 0o600); err != nil {
			t.Fatal(err)
		}
		lim := DefaultLimits()
		st, err := Open(Options{File: path, Filename: "data.csv", Limits: lim})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { st.Close() })
		drainStore(t, st, lim)
		return st, path
	}

	t.Run("append is outside snapshot", func(t *testing.T) {
		st, path := newIndexedFileStore(t)
		f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(f, "third,needle\n"); err != nil {
			f.Close()
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}

		hits, err := st.Search(context.Background(), "needle", DefaultLimits().HitMemBytes)
		if err != nil {
			t.Fatalf("search after append: %v", err)
		}
		t.Cleanup(func() { hits.Close() })
		if hits.Count() != 1 {
			t.Fatalf("search after append count = %d, want 1 from size snapshot", hits.Count())
		}
		flags, err := hits.FlagsForRows(0, 3)
		if err != nil {
			t.Fatal(err)
		}
		want := map[Pos]struct{}{{Row: 0, Col: 1}: {}}
		if !reflect.DeepEqual(flags, want) {
			t.Fatalf("search after append flags = %#v, want %#v", flags, want)
		}
	})

	t.Run("record boundary truncation is an error", func(t *testing.T) {
		st, path := newIndexedFileStore(t)
		truncated := "a,b\nfirst,needle\n"
		if len(truncated) >= int(originalSize) {
			t.Fatal("invalid truncation fixture")
		}
		if err := os.Truncate(path, int64(len(truncated))); err != nil {
			t.Fatal(err)
		}

		hits, err := st.Search(context.Background(), "needle", DefaultLimits().HitMemBytes)
		if !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Fatalf("search after truncation error = %v, want io.ErrUnexpectedEOF", err)
		}
		if hits != nil {
			hits.Close()
			t.Fatal("search after truncation returned a hit list")
		}
	})
}

func TestStoreSearchCancelAndGate(t *testing.T) {
	t.Run("canceled context", func(t *testing.T) {
		lim := DefaultLimits()
		st := mustOpenStore(t, "a,b\nx,y\n", false, lim)
		drainStore(t, st, lim)

		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		hl, err := st.Search(ctx, "x", lim.HitMemBytes)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("search error = %v, want context.Canceled", err)
		}
		if hl != nil {
			t.Fatalf("search hit list = %v, want nil", hl)
		}
	})

	t.Run("incomplete index", func(t *testing.T) {
		lim := DefaultLimits()
		st := mustOpenStore(t, "a,b\nx,y\nx,x\nx,x\n", false, lim)
		res := st.Scan(1)
		if res.Err != nil {
			t.Fatalf("scan setup: %v", res.Err)
		}
		if res.Done {
			t.Fatal("scan(1) unexpectedly reached EOF")
		}

		hl, err := st.Search(context.Background(), "x", lim.HitMemBytes)
		if err == nil {
			t.Fatal("search before EOF = nil error, want error")
		}
		if hl != nil {
			t.Fatalf("search before EOF hit list = %v, want nil", hl)
		}

		drainStore(t, st, lim)
		hl, err = st.Search(context.Background(), "x", lim.HitMemBytes)
		if err != nil {
			t.Fatalf("search after EOF: %v", err)
		}
		if hl == nil {
			t.Fatal("search after EOF returned nil list")
		}
		t.Cleanup(func() { hl.Close() })
		if hl.Count() == 0 {
			t.Error("search after EOF count = 0, want matches")
		}
	})

	t.Run("empty query", func(t *testing.T) {
		lim := DefaultLimits()
		st := mustOpenStore(t, "a,b\nx,y\n", false, lim)
		hl, err := st.Search(context.Background(), "", 32)
		if err != nil {
			t.Fatalf("empty query search: %v", err)
		}
		if hl == nil {
			t.Fatal("empty query returned nil list")
		}
		t.Cleanup(func() { hl.Close() })
		if !hl.InMemory() {
			t.Error("empty query list inMemory() = false, want true")
		}
		if got := hl.Count(); got != 0 {
			t.Errorf("empty query count() = %d, want 0", got)
		}
	})

	t.Run("closed store", func(t *testing.T) {
		lim := DefaultLimits()
		st := mustOpenStore(t, "a,b\nx,y\n", false, lim)
		drainStore(t, st, lim)
		if err := st.Close(); err != nil {
			t.Fatal(err)
		}
		hl, err := st.Search(context.Background(), "x", lim.HitMemBytes)
		if err == nil {
			t.Fatal("search on closed store = nil error, want error")
		}
		if hl != nil {
			t.Fatalf("search on closed store hit list = %v, want nil", hl)
		}
	})
}
