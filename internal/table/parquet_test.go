package table

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/parquet-go/parquet-go"
)

type parquetFlatRow struct {
	Name   string  `parquet:"name"`
	Age    *int32  `parquet:"age,optional"`
	Active bool    `parquet:"active"`
	Score  float64 `parquet:"score"`
}

func writeParquet[T any](t *testing.T, rows []T, options ...parquet.WriterOption) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := parquet.NewGenericWriter[T](&buf, options...)
	if _, err := w.Write(rows); err != nil {
		t.Fatalf("write parquet rows: %v", err)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("close parquet writer: %v", err)
	}
	return buf.Bytes()
}

func int32Ptr(v int32) *int32 { return &v }

func mustOpenParquet(t *testing.T, data []byte, lim Limits) *Store {
	t.Helper()
	st, err := Open(Options{
		Filename: "people.parquet",
		Limits:   lim,
		Stdin:    bytes.NewReader(data),
	})
	if err != nil {
		t.Fatalf("open parquet: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

func TestParquetStoreMetadataAndLazyBlocks(t *testing.T) {
	data := writeParquet(t, []parquetFlatRow{
		{Name: "Alice", Age: int32Ptr(30), Active: true, Score: 1.5},
		{Name: "Bob", Age: nil, Active: false, Score: 2.25},
		{Name: "Carol", Age: int32Ptr(41), Active: true, Score: -3},
		{Name: "Dave", Age: int32Ptr(19), Active: false, Score: 0},
		{Name: "Eve", Age: nil, Active: true, Score: 4.125},
	}, parquet.MaxRowsPerRowGroup(3))

	lim := DefaultLimits()
	lim.BlockMaxRows = 2
	st := mustOpenParquet(t, data, lim)

	res := st.Scan(lim.InitialScanRows)
	if res.Err != nil {
		t.Fatalf("scan: %v", res.Err)
	}
	if !res.Done {
		t.Fatal("parquet scan is not done after reading metadata")
	}
	snap := res.Snapshot
	if snap.Indexing {
		t.Fatal("parquet snapshot is indexing")
	}
	if snap.Rows != 5 || snap.Cols != 4 {
		t.Fatalf("snapshot rows/cols = %d/%d, want 5/4", snap.Rows, snap.Cols)
	}
	if want := []string{"name", "age", "active", "score"}; !reflect.DeepEqual(snap.Header, want) {
		t.Fatalf("header = %v, want %v", snap.Header, want)
	}
	if snap.TotalBytes != int64(len(data)) {
		t.Fatalf("total bytes = %d, want %d", snap.TotalBytes, len(data))
	}
	if len(snap.Widths) != snap.Cols {
		t.Fatalf("widths length = %d, want %d", len(snap.Widths), snap.Cols)
	}

	var rows [][]string
	for row := 0; row < snap.Rows; {
		blk, err := st.LoadBlock(row)
		if err != nil {
			t.Fatalf("load block at row %d: %v", row, err)
		}
		if blk.Ref.StartRow > row || row >= blk.Ref.StartRow+blk.Ref.Rows {
			t.Fatalf("block %+v does not cover row %d", blk.Ref, row)
		}
		rows = append(rows, blk.Rows...)
		row = blk.Ref.StartRow + blk.Ref.Rows
	}
	want := [][]string{
		{"Alice", "30", "true", "1.5"},
		{"Bob", "", "false", "2.25"},
		{"Carol", "41", "true", "-3"},
		{"Dave", "19", "false", "0"},
		{"Eve", "", "true", "4.125"},
	}
	if !reflect.DeepEqual(rows, want) {
		t.Fatalf("rows = %#v, want %#v", rows, want)
	}
}

func TestParquetStoreDetectsMagicBytesWithoutExtension(t *testing.T) {
	data := writeParquet(t, []parquetFlatRow{
		{Name: "Alice", Active: true, Score: 1},
	})
	st, err := Open(Options{
		Filename: "data.bin",
		Limits:   DefaultLimits(),
		Stdin:    bytes.NewReader(data),
	})
	if err != nil {
		t.Fatalf("open parquet by magic: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	res := st.Scan(DefaultLimits().InitialScanRows)
	if res.Err != nil {
		t.Fatal(res.Err)
	}
	if res.Snapshot.Cols != 4 || res.Snapshot.Rows != 1 {
		t.Fatalf("snapshot = %+v, want 1 row and 4 cols", res.Snapshot)
	}
}

type parquetNestedRow struct {
	User struct {
		Name string `parquet:"name"`
	} `parquet:"user"`
}

type parquetRepeatedRow struct {
	Tags []string `parquet:"tags,list"`
}

func TestParquetStoreRejectsNestedAndRepeatedSchemas(t *testing.T) {
	tests := []struct {
		name string
		open func() (*Store, error)
		want string
	}{
		{
			name: "nested",
			open: func() (*Store, error) {
				data := writeParquet(t, []parquetNestedRow{{}})
				return Open(Options{Filename: "nested.parquet", Limits: DefaultLimits(), Stdin: bytes.NewReader(data)})
			},
			want: "user",
		},
		{
			name: "repeated",
			open: func() (*Store, error) {
				data := writeParquet(t, []parquetRepeatedRow{{Tags: []string{"a"}}})
				return Open(Options{Filename: "repeated.parquet", Limits: DefaultLimits(), Stdin: bytes.NewReader(data)})
			},
			want: "tags",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			st, err := tc.open()
			if err == nil {
				st.Close()
				t.Fatal("expected unsupported schema error, got nil")
			}
			if !strings.Contains(err.Error(), tc.want) || !strings.Contains(strings.ToLower(err.Error()), "flat") {
				t.Fatalf("error = %q, want column name and flat-schema explanation", err)
			}
		})
	}
}

func collectHitPositions(t *testing.T, hits *HitList, rows int) []Pos {
	t.Helper()
	flags, err := hits.FlagsForRows(0, rows)
	if err != nil {
		t.Fatalf("flags for rows: %v", err)
	}
	positions := make([]Pos, 0, len(flags))
	for pos := range flags {
		positions = append(positions, pos)
	}
	return positions
}

func sortedPositions(positions []Pos) []Pos {
	out := append([]Pos(nil), positions...)
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && (out[j].Row < out[j-1].Row || (out[j].Row == out[j-1].Row && out[j].Col < out[j-1].Col)); j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}

func TestParquetStoreSearchAndFormatRow(t *testing.T) {
	data := writeParquet(t, []parquetFlatRow{
		{Name: "Alice", Age: int32Ptr(30), Active: true, Score: 1.5},
		{Name: "Bob", Age: nil, Active: false, Score: 2.25},
		{Name: "Alice", Age: int32Ptr(41), Active: true, Score: -3},
	}, parquet.MaxRowsPerRowGroup(2))
	st := mustOpenParquet(t, data, DefaultLimits())
	if res := st.Scan(DefaultLimits().InitialScanRows); res.Err != nil {
		t.Fatal(res.Err)
	}

	tests := []struct {
		name string
		run  func(context.Context, *Store) (*HitList, error)
		want []Pos
	}{
		{
			name: "smartcase all",
			run: func(ctx context.Context, st *Store) (*HitList, error) {
				return st.Search(ctx, "alice", DefaultLimits().HitMemBytes)
			},
			want: []Pos{{Row: 0, Col: 0}, {Row: 2, Col: 0}},
		},
		{
			name: "case sensitive all",
			run: func(ctx context.Context, st *Store) (*HitList, error) {
				return st.Search(ctx, "Alice", DefaultLimits().HitMemBytes)
			},
			want: []Pos{{Row: 0, Col: 0}, {Row: 2, Col: 0}},
		},
		{
			name: "column",
			run: func(ctx context.Context, st *Store) (*HitList, error) {
				return st.SearchColumn(ctx, "true", 2, DefaultLimits().HitMemBytes)
			},
			want: []Pos{{Row: 0, Col: 2}, {Row: 2, Col: 2}},
		},
		{
			name: "regex",
			run: func(ctx context.Context, st *Store) (*HitList, error) {
				return st.SearchRegex(ctx, "^[AB]", DefaultLimits().HitMemBytes)
			},
			want: []Pos{{Row: 0, Col: 0}, {Row: 1, Col: 0}, {Row: 2, Col: 0}},
		},
		{
			name: "column regex",
			run: func(ctx context.Context, st *Store) (*HitList, error) {
				return st.SearchColumnRegex(ctx, "^[tf]", 2, DefaultLimits().HitMemBytes)
			},
			want: []Pos{{Row: 0, Col: 2}, {Row: 1, Col: 2}, {Row: 2, Col: 2}},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			hits, err := tc.run(context.Background(), st)
			if err != nil {
				t.Fatalf("search: %v", err)
			}
			defer hits.Close()
			got := sortedPositions(collectHitPositions(t, hits, 3))
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("hits = %v, want %v", got, tc.want)
			}
		})
	}

	if _, err := st.SearchRegex(context.Background(), "[", DefaultLimits().HitMemBytes); err == nil || !strings.Contains(err.Error(), "invalid regex") {
		t.Fatalf("invalid regex error = %v", err)
	}
	row, err := st.FormatRow([]string{"one", "two"}, 3)
	if err != nil {
		t.Fatal(err)
	}
	if row != "one\ttwo\t\n" {
		t.Fatalf("formatted row = %q, want tab-separated padded row", row)
	}
}

func TestParquetStoreSearchEmptyFile(t *testing.T) {
	data := writeParquet(t, []parquetFlatRow{})
	st := mustOpenParquet(t, data, DefaultLimits())
	res := st.Scan(DefaultLimits().InitialScanRows)
	if res.Err != nil {
		t.Fatal(res.Err)
	}
	if res.Snapshot.Rows != 0 {
		t.Fatalf("rows = %d, want 0", res.Snapshot.Rows)
	}
	hits, err := st.Search(context.Background(), "anything", DefaultLimits().HitMemBytes)
	if err != nil {
		t.Fatalf("empty search: %v", err)
	}
	defer hits.Close()
	if hits.Count() != 0 {
		t.Fatalf("hits = %d, want 0", hits.Count())
	}
	if _, err := st.LoadBlock(0); err == nil {
		t.Fatal("LoadBlock on empty file returned nil error")
	}
}

func writeSchemaParquet(t *testing.T, schema *parquet.Schema, rows []any, options ...parquet.WriterOption) []byte {
	t.Helper()
	var buf bytes.Buffer
	allOptions := append([]parquet.WriterOption{schema}, options...)
	w := parquet.NewGenericWriter[any](&buf, allOptions...)
	if _, err := w.Write(rows); err != nil {
		t.Fatalf("write schema parquet rows: %v", err)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("close schema parquet writer: %v", err)
	}
	return buf.Bytes()
}

func TestParquetStoreFormatsLogicalTypesAndBinary(t *testing.T) {
	schema := parquet.NewSchema("logical", parquet.Group{
		"day":         parquet.Date(),
		"time_millis": parquet.Time(parquet.Millisecond),
		"time_micros": parquet.Time(parquet.Microsecond),
		"time_nanos":  parquet.Time(parquet.Nanosecond),
		"ts_ms":       parquet.Timestamp(parquet.Millisecond),
		"ts_local_us": parquet.TimestampAdjusted(parquet.Microsecond, false),
		"dec32":       parquet.Decimal(2, 5, parquet.Int32Type),
		"dec64":       parquet.Decimal(2, 10, parquet.Int64Type),
		"dec_bytes":   parquet.Decimal(2, 10, parquet.ByteArrayType),
		"uuid":        parquet.UUID(),
		"text":        parquet.String(),
		"binary":      parquet.Leaf(parquet.ByteArrayType),
		"json_value":  parquet.JSON(),
	})
	data := writeSchemaParquet(t, schema, []any{
		map[string]any{
			"day":         int32(1),
			"time_millis": int32(3723004),
			"time_micros": int64(3723004005),
			"time_nanos":  int64(3723004005006),
			"ts_ms":       int64(1700000000123),
			"ts_local_us": int64(1700000000123456),
			"dec32":       int32(12345),
			"dec64":       int64(-1234),
			"dec_bytes":   []byte{0xcf, 0xc7},
			"uuid":        []byte{0x12, 0x34, 0x56, 0x78, 0x9a, 0xbc, 0xde, 0xf0, 0x01, 0x23, 0x45, 0x67, 0x89, 0xab, 0xcd, 0xef},
			"text":        "hello",
			"binary":      []byte{0xff, 0x00},
			"json_value":  []byte(`{"a":1}`),
		},
	})
	st := mustOpenParquet(t, data, DefaultLimits())
	res := st.Scan(DefaultLimits().InitialScanRows)
	if res.Err != nil {
		t.Fatal(res.Err)
	}
	blk, err := st.LoadBlock(0)
	if err != nil {
		t.Fatalf("load block: %v", err)
	}
	if len(blk.Rows) != 1 {
		t.Fatalf("rows = %d, want 1", len(blk.Rows))
	}
	headerIndex := func(name string) int {
		for i, h := range res.Snapshot.Header {
			if h == name {
				return i
			}
		}
		t.Fatalf("header %q not found in %v", name, res.Snapshot.Header)
		return -1
	}
	want := map[string]string{
		"day":         "1970-01-02",
		"time_millis": "01:02:03.004",
		"time_micros": "01:02:03.004005",
		"time_nanos":  "01:02:03.004005006",
		"ts_ms":       "2023-11-14T22:13:20.123Z",
		"ts_local_us": "2023-11-14T22:13:20.123456",
		"dec32":       "123.45",
		"dec64":       "-12.34",
		"dec_bytes":   "-123.45",
		"uuid":        "12345678-9abc-def0-0123-456789abcdef",
		"text":        "hello",
		"binary":      "0xff00",
		"json_value":  `{"a":1}`,
	}
	for name, wantValue := range want {
		if got := blk.Rows[0][headerIndex(name)]; got != wantValue {
			t.Errorf("%s = %q, want %q", name, got, wantValue)
		}
	}
}

type parquetIntegerRow struct {
	U8  uint8  `parquet:"u8"`
	U16 uint16 `parquet:"u16"`
	U32 uint32 `parquet:"u32"`
	U64 uint64 `parquet:"u64"`
	I8  int8   `parquet:"i8"`
	I64 int64  `parquet:"i64"`
}

func TestParquetStoreFormatsIntegerLogicalTypes(t *testing.T) {
	data := writeParquet(t, []parquetIntegerRow{{
		U8: 255, U16: 65535, U32: 4294967295, U64: 18446744073709551615,
		I8: -128, I64: -9223372036854775808,
	}})
	st := mustOpenParquet(t, data, DefaultLimits())
	res := st.Scan(DefaultLimits().InitialScanRows)
	if res.Err != nil {
		t.Fatal(res.Err)
	}
	blk, err := st.LoadBlock(0)
	if err != nil {
		t.Fatalf("load block: %v", err)
	}
	want := []string{"255", "65535", "4294967295", "18446744073709551615", "-128", "-9223372036854775808"}
	if !reflect.DeepEqual(blk.Rows[0], want) {
		t.Fatalf("row = %v, want %v", blk.Rows[0], want)
	}
}

func TestParquetStoreOpensFromFilePath(t *testing.T) {
	data := writeParquet(t, []parquetFlatRow{{Name: "File", Active: true, Score: 2}})
	path := filepath.Join(t.TempDir(), "data.parquet")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	st, err := Open(Options{File: path, Limits: DefaultLimits()})
	if err != nil {
		t.Fatalf("open parquet file: %v", err)
	}
	defer st.Close()
	res := st.Scan(DefaultLimits().InitialScanRows)
	if res.Err != nil || res.Snapshot.Rows != 1 || res.Snapshot.Header[0] != "name" {
		t.Fatalf("scan = %+v", res)
	}
}

func TestParquetStoreRejectsCorruptFile(t *testing.T) {
	st, err := Open(Options{Filename: "broken.parquet", Limits: DefaultLimits(), Stdin: strings.NewReader("not parquet data")})
	if err == nil {
		st.Close()
		t.Fatal("expected corrupt parquet error, got nil")
	}
	if !strings.Contains(err.Error(), "Parquet") {
		t.Fatalf("error = %q, want Parquet context", err)
	}
}

func TestParquetStoreRejectsCSVOptions(t *testing.T) {
	data := writeParquet(t, []parquetFlatRow{{Name: "Alice", Active: true}})
	tests := []struct {
		name string
		opts Options
	}{
		{
			name: "delimiter",
			opts: Options{Filename: "people.parquet", Delimiter: ',', Limits: DefaultLimits(), Stdin: bytes.NewReader(data)},
		},
		{
			name: "no header",
			opts: Options{Filename: "people.parquet", NoHeader: true, Limits: DefaultLimits(), Stdin: bytes.NewReader(data)},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			st, err := Open(tc.opts)
			if err == nil {
				st.Close()
				t.Fatal("expected error for CSV-only option on parquet file")
			}
		})
	}
}
