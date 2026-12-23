package table

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/parquet-go/parquet-go"
)

func TestCSVStoreInfo(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "data.csv")
	content := "a,b\n1,2\n3,4\n"
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	lim := DefaultLimits()
	st, err := Open(Options{File: path, Filename: "data.csv", Limits: lim})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	for {
		res := st.Scan(lim.ScanBatchRows)
		if res.Err != nil {
			t.Fatal(res.Err)
		}
		if res.Done {
			break
		}
	}
	info := st.Info()
	if info.Name != "data.csv" {
		t.Errorf("Name = %q, want data.csv", info.Name)
	}
	if info.Format != "CSV" {
		t.Errorf("Format = %q, want CSV", info.Format)
	}
	if info.Delimiter != ',' {
		t.Errorf("Delimiter = %q, want ','", info.Delimiter)
	}
	if info.SizeBytes != int64(len(content)) {
		t.Errorf("SizeBytes = %d, want %d", info.SizeBytes, len(content))
	}
	if info.Rows != 2 || info.TotalRows != 2 || info.Cols != 2 || info.Indexing {
		t.Errorf("info = %+v, want rows=2 total=2 cols=2 indexing=false", info)
	}
	if len(info.Columns) != 2 || info.Columns[0].Name != "a" || info.Columns[1].Name != "b" {
		t.Errorf("Columns = %+v, want a,b", info.Columns)
	}

	headStore, err := Open(Options{
		Filename: "t.csv",
		RowLimit: RowLimit{Kind: RowLimitHead, N: 1},
		Stdin:    strings.NewReader("a,b\n1,2\n3,4\n5,6\n"),
		Limits:   lim,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { headStore.Close() })
	for {
		res := headStore.Scan(lim.ScanBatchRows)
		if res.Err != nil {
			t.Fatal(res.Err)
		}
		if res.Done {
			break
		}
	}
	headInfo := headStore.Info()
	if headInfo.Rows != 1 {
		t.Errorf("head Rows = %d, want 1", headInfo.Rows)
	}
	if headInfo.TotalRows != -1 {
		t.Errorf("head TotalRows = %d, want -1 (unknown due to --head)", headInfo.TotalRows)
	}

	partLim := DefaultLimits()
	partLim.BlockMaxRows = 1
	partStore, err := Open(Options{
		Filename: "t.csv",
		Stdin:    strings.NewReader("a,b\n1,2\n3,4\n5,6\n"),
		Limits:   partLim,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { partStore.Close() })
	if res := partStore.Scan(1); res.Err != nil || res.Done {
		t.Fatalf("partial scan = %+v, want Done=false no error", res)
	}
	partInfo := partStore.Info()
	if !partInfo.Indexing {
		t.Error("partial scan Indexing = false, want true")
	}
	if partInfo.TotalRows != -1 {
		t.Errorf("partial scan TotalRows = %d, want -1", partInfo.TotalRows)
	}
	if partInfo.Rows != 1 {
		t.Errorf("partial scan Rows = %d, want 1", partInfo.Rows)
	}

	tailStore, err := Open(Options{
		Filename: "t.csv",
		RowLimit: RowLimit{Kind: RowLimitTail, N: 2},
		Stdin:    strings.NewReader("a,b\n1,2\n3,4\n5,6\n7,8\n"),
		Limits:   lim,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { tailStore.Close() })
	for {
		res := tailStore.Scan(lim.ScanBatchRows)
		if res.Err != nil {
			t.Fatal(res.Err)
		}
		if res.Done {
			break
		}
	}
	tailInfo := tailStore.Info()
	if tailInfo.Rows != 2 || tailInfo.TotalRows != 4 {
		t.Errorf("tail info rows=%d total=%d, want rows=2 total=4", tailInfo.Rows, tailInfo.TotalRows)
	}

	noHeader, err := Open(Options{
		Filename: "t.csv",
		NoHeader: true,
		Stdin:    strings.NewReader("1,2\n3,4\n"),
		Limits:   lim,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { noHeader.Close() })
	for {
		res := noHeader.Scan(lim.ScanBatchRows)
		if res.Err != nil {
			t.Fatal(res.Err)
		}
		if res.Done {
			break
		}
	}
	nhInfo := noHeader.Info()
	if len(nhInfo.Columns) != 2 || nhInfo.Columns[0].Name != "A" || nhInfo.Columns[1].Name != "B" {
		t.Errorf("no-header Columns = %+v, want A,B", nhInfo.Columns)
	}
}

func TestParquetStoreInfo(t *testing.T) {
	data := writeParquet(t, []parquetFlatRow{
		{Name: "Alice", Age: int32Ptr(30), Active: true, Score: 1.5},
		{Name: "Bob", Age: nil, Active: false, Score: 2.25},
		{Name: "Carol", Age: int32Ptr(41), Active: true, Score: -3},
		{Name: "Dave", Age: int32Ptr(19), Active: false, Score: 0},
		{Name: "Eve", Age: nil, Active: true, Score: 4.125},
	}, parquet.MaxRowsPerRowGroup(2), parquet.Compression(&parquet.Snappy),
		parquet.CreatedBy("testapp", "1.0", "abc"),
		parquet.KeyValueMetadata("owner", "data"))

	st := mustOpenParquet(t, data, DefaultLimits())
	if res := st.Scan(100); res.Err != nil {
		t.Fatal(res.Err)
	}
	info := st.Info()
	if info.Format != "Parquet" {
		t.Errorf("Format = %q, want Parquet", info.Format)
	}
	if info.Rows != 5 || info.TotalRows != 5 || info.Cols != 4 {
		t.Errorf("rows=%d total=%d cols=%d, want 5/5/4", info.Rows, info.TotalRows, info.Cols)
	}
	if len(info.Columns) != 4 {
		t.Fatalf("Columns len = %d, want 4", len(info.Columns))
	}
	nameCol := info.Columns[0]
	if nameCol.Name != "name" || nameCol.PhysicalType != "BYTE_ARRAY" || nameCol.LogicalType == "" || nameCol.Optional {
		t.Errorf("name column = %+v, want BYTE_ARRAY with logical type, required", nameCol)
	}
	ageCol := info.Columns[1]
	if ageCol.Name != "age" || ageCol.PhysicalType != "INT32" || !ageCol.Optional {
		t.Errorf("age column = %+v, want INT32 optional", ageCol)
	}
	if ageCol.LogicalType == "" {
		t.Errorf("age logical type = %q, want integer logical annotation", ageCol.LogicalType)
	}
	for _, c := range info.Columns {
		if c.Compression != "SNAPPY" {
			t.Errorf("column %q compression = %q, want SNAPPY", c.Name, c.Compression)
		}
	}
	if len(info.RowGroups) != 3 {
		t.Fatalf("RowGroups len = %d, want 3", len(info.RowGroups))
	}
	wantRows := []int{2, 2, 1}
	for i, rg := range info.RowGroups {
		if rg.Rows != wantRows[i] {
			t.Errorf("row group %d rows = %d, want %d", i, rg.Rows, wantRows[i])
		}
		if rg.CompressedBytes <= 0 {
			t.Errorf("row group %d compressed = %d, want > 0", i, rg.CompressedBytes)
		}
		if rg.UncompressedBytes <= 0 {
			t.Errorf("row group %d uncompressed = %d, want > 0", i, rg.UncompressedBytes)
		}
	}
	if !strings.Contains(info.CreatedBy, "testapp") {
		t.Errorf("CreatedBy = %q, want to contain testapp", info.CreatedBy)
	}
	if len(info.Metadata) != 1 || info.Metadata[0].Key != "owner" || info.Metadata[0].Value != "data" {
		t.Errorf("Metadata = %+v, want owner=data", info.Metadata)
	}
}
