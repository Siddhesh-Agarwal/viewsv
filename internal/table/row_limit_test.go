package table

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/parquet-go/parquet-go"
)

func searchPositions(t *testing.T, st *Store, query string, rows int) []Pos {
	t.Helper()
	hits, err := st.Search(context.Background(), query, 1<<20)
	if err != nil {
		t.Fatalf("search %q: %v", query, err)
	}
	defer hits.Close()
	flags, err := hits.FlagsForRows(0, rows)
	if err != nil {
		t.Fatalf("flags for %q: %v", query, err)
	}
	out := make([]Pos, 0, len(flags))
	for pos := range flags {
		out = append(out, pos)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].Row < out[j].Row || (out[i].Row == out[j].Row && out[i].Col < out[j].Col)
	})
	return out
}

func loadVisibleRows(t *testing.T, st *Store, rows, cols int) [][]string {
	t.Helper()
	var out [][]string
	for row := 0; row < rows; {
		blk, err := st.LoadBlock(row)
		if err != nil {
			t.Fatalf("load block at row %d: %v", row, err)
		}
		if blk.Ref.StartRow > row || row >= blk.Ref.StartRow+blk.Ref.Rows {
			t.Fatalf("block %+v does not cover row %d", blk.Ref, row)
		}
		if len(blk.Rows) != blk.Ref.Rows {
			t.Fatalf("block %+v has %d rows", blk.Ref, len(blk.Rows))
		}
		for _, rec := range blk.Rows[row-blk.Ref.StartRow:] {
			out = append(out, paddedRecord(rec, cols))
		}
		row = blk.Ref.StartRow + blk.Ref.Rows
	}
	return out
}

func TestHeadLimitCSVStopsEarlyAndExposesOnlyPrefix(t *testing.T) {
	const fixture = "name,age\nAlice,30\nBob,25\nCarol,41\nDave,19\n"
	lim := DefaultLimits()
	lim.BlockMaxRows = 2
	lim.ScanBatchRows = 1
	src := &errAfterReader{data: fixture, err: errors.New("read past head limit")}

	st, err := Open(Options{
		Filename: "t.csv", Delimiter: ',',
		RowLimit: RowLimit{Kind: RowLimitHead, N: 2},
		Limits:   lim, Stdin: src,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	blocks, final := drainStore(t, st, lim)
	if final.Indexing || final.Rows != 2 || final.Cols != 2 {
		t.Fatalf("final = %+v, want 2 non-indexing rows and 2 cols", final)
	}
	if !reflect.DeepEqual(final.Header, []string{"name", "age"}) {
		t.Fatalf("Header = %#v", final.Header)
	}
	want := [][]string{{"Alice", "30"}, {"Bob", "25"}}
	if got := reconstructedRows(blocks, final.Cols); !reflect.DeepEqual(got, want) {
		t.Fatalf("scanned rows = %#v, want %#v", got, want)
	}
	if got := loadVisibleRows(t, st, final.Rows, final.Cols); !reflect.DeepEqual(got, want) {
		t.Fatalf("loaded rows = %#v, want %#v", got, want)
	}
	if final.IndexedBytes >= int64(len(fixture)) {
		t.Fatalf("IndexedBytes = %d, want less than input size %d", final.IndexedBytes, len(fixture))
	}
	if _, err := st.LoadBlock(2); err == nil {
		t.Fatal("LoadBlock(2) succeeded beyond head limit")
	}
	if got := searchPositions(t, st, "Carol", final.Rows); len(got) != 0 {
		t.Fatalf("search Carol = %v, want no hidden-row hits", got)
	}
	if got, want := searchPositions(t, st, "Bob", final.Rows), []Pos{{1, 0}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("search Bob = %v, want %v", got, want)
	}
}

func TestTailLimitCSVShowsIndexingThenLastRows(t *testing.T) {
	const fixture = "\xef\xbb\xbfid,note\r\n1,\"hello\r\nworld\"\r\n2,plain\r\n3,last\r\n"
	lim := DefaultLimits()
	lim.BlockMaxRows = 2
	lim.ScanBatchRows = 1

	st, err := Open(Options{
		Filename: "t.csv", Delimiter: ',',
		RowLimit: RowLimit{Kind: RowLimitTail, N: 2},
		Limits:   lim, Stdin: strings.NewReader(fixture),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	res := st.Scan(1)
	if res.Err != nil {
		t.Fatal(res.Err)
	}
	if res.Done || !res.Snapshot.Indexing || res.Snapshot.Rows != 0 ||
		res.Snapshot.Cols != 2 || !reflect.DeepEqual(res.Snapshot.Header, []string{"id", "note"}) {
		t.Fatalf("first tail scan = done:%v snapshot:%+v, want indexing progress with header and zero rows", res.Done, res.Snapshot)
	}

	_, final := drainStore(t, st, lim)
	if final.Indexing || final.Rows != 2 || final.Cols != 2 {
		t.Fatalf("final = %+v, want 2 non-indexing rows and 2 cols", final)
	}
	if !reflect.DeepEqual(final.Header, []string{"id", "note"}) {
		t.Fatalf("Header = %#v", final.Header)
	}
	want := [][]string{{"2", "plain"}, {"3", "last"}}
	if got := loadVisibleRows(t, st, final.Rows, final.Cols); !reflect.DeepEqual(got, want) {
		t.Fatalf("loaded rows = %#v, want %#v", got, want)
	}

	first, err := st.LoadBlock(0)
	if err != nil {
		t.Fatalf("LoadBlock(0): %v", err)
	}
	if first.Ref.StartRow != 0 || first.Ref.Rows != 1 || first.Ref.Offset <= 3 {
		t.Fatalf("first tail block ref = %+v, want display row 0 with absolute offset after BOM", first.Ref)
	}
	if _, err := st.LoadBlock(-1); err == nil {
		t.Fatal("LoadBlock(-1) succeeded")
	}
	if _, err := st.LoadBlock(2); err == nil {
		t.Fatal("LoadBlock(2) succeeded beyond tail limit")
	}

	if got := searchPositions(t, st, "hello", final.Rows); len(got) != 0 {
		t.Fatalf("search hello = %v, want no hidden-row hits", got)
	}
	if got, want := searchPositions(t, st, "plain", final.Rows), []Pos{{0, 1}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("search plain = %v, want %v", got, want)
	}
	if got, want := searchPositions(t, st, "last", final.Rows), []Pos{{1, 1}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("search last = %v, want %v", got, want)
	}
}

func TestTailLimitCSVFromFile(t *testing.T) {
	const fixture = "id,val\n1,a\n2,b\n3,c\n4,d\n"
	path := filepath.Join(t.TempDir(), "data.csv")
	if err := os.WriteFile(path, []byte(fixture), 0o600); err != nil {
		t.Fatal(err)
	}
	lim := DefaultLimits()
	lim.BlockMaxRows = 2
	lim.ScanBatchRows = 2

	st, err := Open(Options{
		File: path, Filename: "data.csv",
		RowLimit: RowLimit{Kind: RowLimitTail, N: 2},
		Limits:   lim,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	_, final := drainStore(t, st, lim)
	if final.Indexing || final.Rows != 2 || final.TotalBytes != int64(len(fixture)) {
		t.Fatalf("final = %+v", final)
	}
	want := [][]string{{"3", "c"}, {"4", "d"}}
	if got := loadVisibleRows(t, st, final.Rows, final.Cols); !reflect.DeepEqual(got, want) {
		t.Fatalf("loaded rows = %#v, want %#v", got, want)
	}
	if got := searchPositions(t, st, "b", final.Rows); len(got) != 0 {
		t.Fatalf("search b = %v, want no hidden-row hits", got)
	}
	if got, want := searchPositions(t, st, "d", final.Rows), []Pos{{1, 1}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("search d = %v, want %v", got, want)
	}
}

func TestRowLimitLargerThanTableKeepsAllRows(t *testing.T) {
	const fixture = "n\n1\n2\n3\n"
	tests := []struct {
		name string
		lim  RowLimit
	}{
		{name: "head larger", lim: RowLimit{Kind: RowLimitHead, N: 10}},
		{name: "tail larger", lim: RowLimit{Kind: RowLimitTail, N: 10}},
		{name: "head exact", lim: RowLimit{Kind: RowLimitHead, N: 3}},
		{name: "tail exact", lim: RowLimit{Kind: RowLimitTail, N: 3}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			lim := DefaultLimits()
			st, err := Open(Options{
				Filename: "t.csv", Delimiter: ',', RowLimit: tc.lim,
				Limits: lim, Stdin: strings.NewReader(fixture),
			})
			if err != nil {
				t.Fatal(err)
			}
			defer st.Close()
			_, final := drainStore(t, st, lim)
			if final.Rows != 3 || final.Indexing {
				t.Fatalf("final = %+v, want 3 rows", final)
			}
			want := [][]string{{"1"}, {"2"}, {"3"}}
			if got := loadVisibleRows(t, st, final.Rows, final.Cols); !reflect.DeepEqual(got, want) {
				t.Fatalf("rows = %#v, want %#v", got, want)
			}
		})
	}
}

func TestZeroRowLimitKeepsHeader(t *testing.T) {
	t.Run("header present both limits skip data scan", func(t *testing.T) {
		for _, kind := range []RowLimitKind{RowLimitHead, RowLimitTail} {
			name := "head"
			if kind == RowLimitTail {
				name = "tail"
			}
			t.Run(name, func(t *testing.T) {
				src := &errAfterReader{data: "a,b\n1,2\n3,4\n", err: errors.New("scanned data for zero limit")}
				st, err := Open(Options{
					Filename: "t.csv", Delimiter: ',',
					RowLimit: RowLimit{Kind: kind, N: 0},
					Limits:   DefaultLimits(), Stdin: src,
				})
				if err != nil {
					t.Fatal(err)
				}
				defer st.Close()
				_, final := drainStore(t, st, DefaultLimits())
				if final.Indexing || final.Rows != 0 || final.Cols != 2 {
					t.Fatalf("final = %+v, want zero non-indexing rows and 2 cols", final)
				}
				if !reflect.DeepEqual(final.Header, []string{"a", "b"}) {
					t.Fatalf("Header = %#v", final.Header)
				}
				if _, err := st.LoadBlock(0); err == nil {
					t.Fatal("LoadBlock(0) succeeded with zero rows")
				}
				if got := searchPositions(t, st, "1", final.Rows); len(got) != 0 {
					t.Fatalf("search = %v, want no hits", got)
				}
			})
		}
	})

	t.Run("no header probes first row for columns", func(t *testing.T) {
		for _, kind := range []RowLimitKind{RowLimitHead, RowLimitTail} {
			name := "head"
			if kind == RowLimitTail {
				name = "tail"
			}
			t.Run(name, func(t *testing.T) {
				src := &errAfterReader{data: "1,2\n3,4\n", err: errors.New("scanned beyond schema probe")}
				st, err := Open(Options{
					Filename: "t.csv", Delimiter: ',', NoHeader: true,
					RowLimit: RowLimit{Kind: kind, N: 0},
					Limits:   DefaultLimits(), Stdin: src,
				})
				if err != nil {
					t.Fatal(err)
				}
				defer st.Close()
				_, final := drainStore(t, st, DefaultLimits())
				if final.Indexing || final.Rows != 0 || final.Cols != 2 {
					t.Fatalf("final = %+v, want zero non-indexing rows and 2 cols", final)
				}
				if !reflect.DeepEqual(final.Header, []string{"A", "B"}) {
					t.Fatalf("Header = %#v, want generated labels", final.Header)
				}
				if _, err := st.LoadBlock(0); err == nil {
					t.Fatal("LoadBlock(0) succeeded with zero rows")
				}
			})
		}
	})
}

func TestNegativeRowLimitRejected(t *testing.T) {
	for _, kind := range []RowLimitKind{RowLimitHead, RowLimitTail} {
		_, err := Open(Options{
			Filename: "t.csv", Delimiter: ',',
			RowLimit: RowLimit{Kind: kind, N: -1},
			Limits:   DefaultLimits(), Stdin: strings.NewReader("a\n1\n"),
		})
		if err == nil || !strings.Contains(err.Error(), ">= 0") {
			t.Fatalf("Open kind %d with N=-1 error = %v, want non-negative limit error", kind, err)
		}
	}
}

func TestParquetHeadAndTailLimits(t *testing.T) {
	data := writeParquet(t, []parquetFlatRow{
		{Name: "Alice", Age: int32Ptr(30), Active: true, Score: 1.5},
		{Name: "Bob", Age: nil, Active: false, Score: 2.25},
		{Name: "Carol", Age: int32Ptr(41), Active: true, Score: -3},
		{Name: "Dave", Age: int32Ptr(19), Active: false, Score: 0},
		{Name: "Eve", Age: nil, Active: true, Score: 4.125},
	}, parquet.MaxRowsPerRowGroup(3))

	tests := []struct {
		name     string
		limit    RowLimit
		wantRows [][]string
		wantHits map[string][]Pos
	}{
		{
			name:  "head",
			limit: RowLimit{Kind: RowLimitHead, N: 3},
			wantRows: [][]string{
				{"Alice", "30", "true", "1.5"},
				{"Bob", "", "false", "2.25"},
				{"Carol", "41", "true", "-3"},
			},
			wantHits: map[string][]Pos{
				"Alice": {{0, 0}},
				"Dave":  {},
			},
		},
		{
			name:  "tail",
			limit: RowLimit{Kind: RowLimitTail, N: 3},
			wantRows: [][]string{
				{"Carol", "41", "true", "-3"},
				{"Dave", "19", "false", "0"},
				{"Eve", "", "true", "4.125"},
			},
			wantHits: map[string][]Pos{
				"Alice": {},
				"Carol": {{0, 0}},
				"Eve":   {{2, 0}},
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			lim := DefaultLimits()
			lim.BlockMaxRows = 2
			st, err := Open(Options{
				Filename: "people.parquet", Limits: lim,
				RowLimit: tc.limit, Stdin: bytes.NewReader(data),
			})
			if err != nil {
				t.Fatal(err)
			}
			defer st.Close()

			res := st.Scan(lim.InitialScanRows)
			if res.Err != nil {
				t.Fatal(res.Err)
			}
			if !res.Done || res.Snapshot.Indexing || res.Snapshot.Rows != len(tc.wantRows) {
				t.Fatalf("scan = done:%v snapshot:%+v, want %d non-indexing rows", res.Done, res.Snapshot, len(tc.wantRows))
			}
			if res.Snapshot.Cols != 4 || !reflect.DeepEqual(res.Snapshot.Header, []string{"name", "age", "active", "score"}) {
				t.Fatalf("snapshot header/cols = %d/%v", res.Snapshot.Cols, res.Snapshot.Header)
			}
			if got := loadVisibleRows(t, st, res.Snapshot.Rows, res.Snapshot.Cols); !reflect.DeepEqual(got, tc.wantRows) {
				t.Fatalf("rows = %#v, want %#v", got, tc.wantRows)
			}
			if _, err := st.LoadBlock(res.Snapshot.Rows); err == nil {
				t.Fatal("LoadBlock beyond limit succeeded")
			}
			for query, want := range tc.wantHits {
				if got := searchPositions(t, st, query, res.Snapshot.Rows); !reflect.DeepEqual(got, want) {
					t.Errorf("search %q = %v, want %v", query, got, want)
				}
			}
		})
	}
}

func TestParquetZeroRowLimitKeepsHeader(t *testing.T) {
	data := writeParquet(t, []parquetFlatRow{
		{Name: "Alice", Active: true, Score: 1},
	})
	for _, kind := range []RowLimitKind{RowLimitHead, RowLimitTail} {
		name := "head"
		if kind == RowLimitTail {
			name = "tail"
		}
		t.Run(name, func(t *testing.T) {
			st, err := Open(Options{
				Filename: "people.parquet", Limits: DefaultLimits(),
				RowLimit: RowLimit{Kind: kind, N: 0}, Stdin: bytes.NewReader(data),
			})
			if err != nil {
				t.Fatal(err)
			}
			defer st.Close()
			res := st.Scan(DefaultLimits().InitialScanRows)
			if res.Err != nil {
				t.Fatal(res.Err)
			}
			if !res.Done || res.Snapshot.Indexing || res.Snapshot.Rows != 0 || res.Snapshot.Cols != 4 {
				t.Fatalf("scan = done:%v snapshot:%+v", res.Done, res.Snapshot)
			}
			if !reflect.DeepEqual(res.Snapshot.Header, []string{"name", "age", "active", "score"}) {
				t.Fatalf("Header = %#v", res.Snapshot.Header)
			}
			if _, err := st.LoadBlock(0); err == nil {
				t.Fatal("LoadBlock(0) succeeded with zero rows")
			}
			if got := searchPositions(t, st, "Alice", res.Snapshot.Rows); len(got) != 0 {
				t.Fatalf("search = %v, want no hits", got)
			}
		})
	}
}
