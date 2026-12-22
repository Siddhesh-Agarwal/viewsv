package table

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

func openJSONLForTest(t *testing.T, input string, filename string, lim Limits, rowLimit RowLimit) *Store {
	t.Helper()
	st, err := Open(Options{
		Filename: filename,
		Stdin:    strings.NewReader(input),
		Limits:   lim,
		RowLimit: rowLimit,
	})
	if err != nil {
		t.Fatalf("open %s: %v", filename, err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

func scanToDone(t *testing.T, st *Store, lim Limits) ScanResult {
	t.Helper()
	var final ScanResult
	for {
		res := st.Scan(lim.ScanBatchRows)
		if res.Err != nil {
			t.Fatal(res.Err)
		}
		final = res
		if res.Done {
			return final
		}
	}
}

func TestJSONLDetectionAndFlags(t *testing.T) {
	lim := DefaultLimits()

	// .jsonl file path.
	dir := t.TempDir()
	path := filepath.Join(dir, "data.jsonl")
	if err := os.WriteFile(path, []byte("{\"a\":\"x\"}\n{\"a\":\"y\"}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	st, err := Open(Options{File: path, Filename: "data.jsonl", Limits: lim})
	if err != nil {
		t.Fatalf("open .jsonl file: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	res := scanToDone(t, st, lim)
	if res.Snapshot.Cols != 1 || res.Snapshot.Rows != 2 || res.Snapshot.Header[0] != "a" {
		t.Errorf("jsonl file snapshot = %+v, want 2 rows, header [a]", res.Snapshot)
	}

	// .ndjson stdin with BOM, whitespace and leading blank lines.
	sniffed := openJSONLForTest(t, "\xef\xbb\xbf\n  {\"a\":\"x\"}\n{\"a\":\"y\"}\n", "data.txt", lim, RowLimit{})
	sres := scanToDone(t, sniffed, lim)
	if got := sniffed.Info().Format; got != "JSONL" {
		t.Errorf("sniffed format = %q, want JSONL", got)
	}
	if sres.Snapshot.Rows != 2 || sres.Snapshot.Cols != 1 {
		t.Errorf("sniffed snapshot = %+v, want 2 rows 1 col", sres.Snapshot)
	}

	// A .csv filename stays CSV even when the content starts with '{'.
	asCSV := openJSONLForTest(t, "{\"a\":1}\n", "data.csv", lim, RowLimit{})
	cres := scanToDone(t, asCSV, lim)
	if got := asCSV.Info().Format; got != "CSV" {
		t.Errorf(".csv format = %q, want CSV", got)
	}
	if cres.Snapshot.Rows != 0 || cres.Snapshot.Cols != 1 || cres.Snapshot.Header[0] != `{"a":1}` {
		t.Errorf(".csv snapshot = %+v, want header literal and 0 rows", cres.Snapshot)
	}

	// An explicit --delimiter on an unrecognized extension stays CSV.
	explicitDelim, err := Open(Options{
		Filename:  "data.txt",
		Delimiter: ',',
		Stdin:     strings.NewReader("{\"a\":1}\n"),
		Limits:    lim,
	})
	if err != nil {
		t.Fatalf("open with explicit delimiter: %v", err)
	}
	t.Cleanup(func() { explicitDelim.Close() })
	if got := explicitDelim.Info().Format; got != "CSV" {
		t.Errorf("explicit delimiter format = %q, want CSV", got)
	}

	// Unsupported flags for JSONL.
	if _, err := Open(Options{Filename: "data.jsonl", Delimiter: ',', Stdin: strings.NewReader("{}"), Limits: lim}); err == nil || !strings.Contains(err.Error(), "--delimiter is not supported for JSONL files") {
		t.Errorf("--delimiter JSONL error = %v, want unsupported message", err)
	}
	if _, err := Open(Options{Filename: "data.jsonl", NoHeader: true, Stdin: strings.NewReader("{}"), Limits: lim}); err == nil || !strings.Contains(err.Error(), "--no-header is not supported for JSONL files") {
		t.Errorf("--no-header JSONL error = %v, want unsupported message", err)
	}

	if _, err := Open(Options{Filename: "data.jsonl", Stdin: strings.NewReader("{oops}\n"), Limits: lim}); err == nil || !strings.Contains(err.Error(), "parse JSONL line 1") {
		t.Errorf("malformed first line error = %v, want parse JSONL line 1", err)
	}
}

func TestJSONLValuesAndSchemaGrowth(t *testing.T) {
	lim := DefaultLimits()
	input := `{"b": 1, "a": "hi", "n": null, "ok": true, "obj": {"x": 1, "y": [1, 2]}}

{"a": "yo", "c": 3.50, "b": 2, "obj": "plain"}
{"d": {"z": 0}, "a": "dup", "a": "last"}`
	st := openJSONLForTest(t, input, "data.jsonl", lim, RowLimit{})
	res := scanToDone(t, st, lim)
	wantHeader := []string{"b", "a", "n", "ok", "obj", "c", "d"}
	if !reflect.DeepEqual(res.Snapshot.Header, wantHeader) {
		t.Errorf("header = %v, want %v", res.Snapshot.Header, wantHeader)
	}
	if res.Snapshot.Cols != 7 || res.Snapshot.Rows != 3 {
		t.Errorf("cols=%d rows=%d, want 7/3", res.Snapshot.Cols, res.Snapshot.Rows)
	}
	wantRows := [][]string{
		{"1", "hi", "", "true", `{"x":1,"y":[1,2]}`, "", ""},
		{"2", "yo", "", "", "plain", "3.50", ""},
		{"", "last", "", "", "", "", `{"z":0}`},
	}
	var gotRows [][]string
	if err := st.IterateRows(0, 3, func(_ int, record []string) error {
		row := make([]string, len(wantHeader))
		copy(row, record)
		gotRows = append(gotRows, row)
		return nil
	}); err != nil {
		t.Fatalf("IterateRows: %v", err)
	}
	if !reflect.DeepEqual(gotRows, wantRows) {
		t.Errorf("rows = %#v, want %#v", gotRows, wantRows)
	}
	info := st.Info()
	if info.Format != "JSONL" || len(info.Columns) != 7 || info.Columns[4].Name != "obj" {
		t.Errorf("info = %+v, want JSONL with 7 columns in order", info)
	}
}

func TestJSONLRowLimits(t *testing.T) {
	lim := DefaultLimits()
	lines := "{\"a\":1}\n{\"a\":2}\n{\"a\":3}\n{\"a\":4}\n"

	head2 := openJSONLForTest(t, lines, "data.jsonl", lim, RowLimit{Kind: RowLimitHead, N: 2})
	res := scanToDone(t, head2, lim)
	if res.Snapshot.Rows != 2 || res.Snapshot.Header[0] != "a" {
		t.Errorf("head 2 snapshot rows=%d header=%v, want 2 rows header a", res.Snapshot.Rows, res.Snapshot.Header)
	}
	var vals []string
	if err := head2.IterateRows(0, 2, func(_ int, rec []string) error {
		vals = append(vals, rec[0])
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(vals, []string{"1", "2"}) {
		t.Errorf("head 2 values = %v, want [1 2]", vals)
	}
	info := head2.Info()
	if info.Rows != 2 || info.TotalRows != -1 || info.Indexing {
		t.Errorf("head 2 info = %+v, want rows 2 total -1 not indexing", info)
	}

	head10 := openJSONLForTest(t, lines, "data.jsonl", lim, RowLimit{Kind: RowLimitHead, N: 10})
	res = scanToDone(t, head10, lim)
	if res.Snapshot.Rows != 4 {
		t.Errorf("head 10 rows = %d, want 4", res.Snapshot.Rows)
	}
	if info := head10.Info(); info.TotalRows != 4 {
		t.Errorf("head 10 TotalRows = %d, want 4", info.TotalRows)
	}

	head0 := openJSONLForTest(t, lines, "data.jsonl", lim, RowLimit{Kind: RowLimitHead, N: 0})
	res = scanToDone(t, head0, lim)
	if res.Snapshot.Rows != 0 || res.Snapshot.Cols != 1 || res.Snapshot.Header[0] != "a" {
		t.Errorf("head 0 snapshot = %+v, want 0 rows with seeded column a", res.Snapshot)
	}

	tail2 := openJSONLForTest(t, lines, "data.jsonl", lim, RowLimit{Kind: RowLimitTail, N: 2})
	res = scanToDone(t, tail2, lim)
	if res.Snapshot.Rows != 2 {
		t.Errorf("tail 2 rows = %d, want 2", res.Snapshot.Rows)
	}
	var tailVals []string
	if err := tail2.IterateRows(0, 2, func(_ int, rec []string) error {
		tailVals = append(tailVals, rec[0])
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(tailVals, []string{"3", "4"}) {
		t.Errorf("tail 2 values = %v, want [3 4]", tailVals)
	}
	if info := tail2.Info(); info.Rows != 2 || info.TotalRows != 4 {
		t.Errorf("tail 2 info rows=%d total=%d, want 2/4", info.Rows, info.TotalRows)
	}

	tail0 := openJSONLForTest(t, lines, "data.jsonl", lim, RowLimit{Kind: RowLimitTail, N: 0})
	res = scanToDone(t, tail0, lim)
	if res.Snapshot.Rows != 0 || res.Snapshot.Cols != 1 || res.Snapshot.Header[0] != "a" {
		t.Errorf("tail 0 snapshot = %+v, want 0 rows with known column a", res.Snapshot)
	}
}

func TestJSONLMalformedLineIsSticky(t *testing.T) {
	lim := DefaultLimits()
	input := "{\"a\":1}\n\n{\"a\":\n{\"a\":4}\n"
	st := openJSONLForTest(t, input, "data.jsonl", lim, RowLimit{})
	res := st.Scan(lim.ScanBatchRows)
	if res.Err == nil {
		t.Fatal("malformed line did not return an error")
	}
	if !strings.Contains(res.Err.Error(), "data.jsonl") || !strings.Contains(res.Err.Error(), "JSONL line 3") {
		t.Errorf("error = %q, want data.jsonl and JSONL line 3", res.Err.Error())
	}
	if res.Snapshot.Rows != 1 || res.Snapshot.Cols != 1 {
		t.Errorf("error snapshot = %+v, want 1 published row", res.Snapshot)
	}
	if res.Snapshot.Indexing {
		t.Error("error snapshot Indexing = true, want false")
	}
	var got string
	if err := st.IterateRows(0, 1, func(_ int, rec []string) error {
		got = rec[0]
		return nil
	}); err != nil {
		t.Fatalf("row before failure not loadable: %v", err)
	}
	if got != "1" {
		t.Errorf("published row value = %q, want 1", got)
	}

	res2 := st.Scan(lim.ScanBatchRows)
	if res2.Err == nil || !strings.Contains(res2.Err.Error(), "JSONL line 3") {
		t.Errorf("second scan error = %v, want sticky line 3 error", res2.Err)
	}
	if res2.Snapshot.Rows != 1 {
		t.Errorf("second scan snapshot rows = %d, want 1", res2.Snapshot.Rows)
	}

	if _, err := Open(Options{Filename: "data.jsonl", Stdin: strings.NewReader("[1,2]\n"), Limits: lim}); err == nil || !strings.Contains(err.Error(), "parse JSONL line 1") {
		t.Errorf("non-object first line error = %v, want parse JSONL line 1", err)
	}
}

func TestJSONLLazyBlocksAndSearch(t *testing.T) {
	lim := DefaultLimits()
	lim.BlockMaxRows = 50
	lim.ScanBatchRows = 60
	var b strings.Builder
	for i := 0; i < 300; i++ {
		b.WriteString(`{"id": `)
		b.WriteString(strconv.Itoa(i))
		b.WriteString(`, "name": "user`)
		if i < 100 {
			b.WriteByte('0')
		}
		if i < 10 {
			b.WriteByte('0')
		}
		b.WriteString(strconv.Itoa(i))
		b.WriteString("\"}\n")
	}

	st := openJSONLForTest(t, b.String(), "data.jsonl", lim, RowLimit{})
	res := st.Scan(60)
	if res.Err != nil {
		t.Fatal(res.Err)
	}
	if res.Done || !res.Snapshot.Indexing || res.Snapshot.Rows != 50 {
		t.Fatalf("first scan snapshot = %+v done=%v, want indexing with 50 rows", res.Snapshot, res.Done)
	}
	if info := st.Info(); !info.Indexing || info.TotalRows != -1 || info.Rows != 50 {
		t.Errorf("partial info = %+v, want indexing rows 50 total -1", info)
	}
	for {
		res = st.Scan(60)
		if res.Err != nil {
			t.Fatal(res.Err)
		}
		if res.Done {
			break
		}
	}

	block, err := st.LoadBlock(123)
	if err != nil {
		t.Fatalf("LoadBlock(123): %v", err)
	}
	if 123 < block.Ref.StartRow || 123 >= block.Ref.StartRow+block.Ref.Rows {
		t.Fatalf("block bounds = [%d,%d), want to contain 123", block.Ref.StartRow, block.Ref.StartRow+block.Ref.Rows)
	}
	rec := block.Rows[123-block.Ref.StartRow]
	if len(rec) < 2 || rec[0] != "123" || rec[1] != "user123" {
		t.Errorf("row 123 = %v, want [123 user123]", rec)
	}

	var iterated [][]string
	if err := st.IterateRows(120, 126, func(row int, rec []string) error {
		if row == 120 && (rec[0] != "120" || rec[1] != "user120") {
			t.Errorf("row 120 = %v, want [120 user120]", rec)
		}
		iterated = append(iterated, rec)
		return nil
	}); err != nil {
		t.Fatalf("IterateRows: %v", err)
	}
	if len(iterated) != 6 {
		t.Errorf("iterated %d rows, want 6", len(iterated))
	}

	ctx := context.Background()
	mem := lim.HitMemBytes
	hits, err := st.Search(ctx, "user123", mem)
	if err != nil {
		t.Fatalf("Search substring: %v", err)
	}
	if hits.Count() != 1 {
		t.Errorf("substring hits = %d, want 1", hits.Count())
	}
	pos, ok, err := hits.FirstFrom(0, 0)
	if err != nil || !ok || pos.Row != 123 || pos.Col != 1 {
		t.Errorf("first hit = (%+v,%v,%v), want row 123 col 1", pos, ok, err)
	}
	hits.Close()

	caseHits, err := st.Search(ctx, "USER123", mem)
	if err != nil {
		t.Fatal(err)
	}
	if caseHits.Count() != 0 {
		t.Errorf("case-sensitive hits = %d, want 0", caseHits.Count())
	}
	caseHits.Close()

	reHits, err := st.SearchRegex(ctx, `^user12\d$`, mem)
	if err != nil {
		t.Fatalf("SearchRegex: %v", err)
	}
	if reHits.Count() != 10 {
		t.Errorf("regex hits = %d, want 10", reHits.Count())
	}
	reHits.Close()

	if _, err := st.SearchRegex(ctx, "(", mem); err == nil {
		t.Error("invalid regex did not return an error")
	}

	colHits, err := st.SearchColumn(ctx, "user123", 1, mem)
	if err != nil {
		t.Fatal(err)
	}
	if colHits.Count() != 1 {
		t.Errorf("column 1 hits = %d, want 1", colHits.Count())
	}
	colHits.Close()
	colMiss, err := st.SearchColumn(ctx, "user123", 0, mem)
	if err != nil {
		t.Fatal(err)
	}
	if colMiss.Count() != 0 {
		t.Errorf("column 0 hits = %d, want 0", colMiss.Count())
	}
	colMiss.Close()

	formatted, err := st.FormatRow([]string{"1"}, 2)
	if err != nil {
		t.Fatal(err)
	}
	if formatted != "1\t\n" {
		t.Errorf("FormatRow short = %q, want %q", formatted, "1\t\n")
	}
	formatted, err = st.FormatRow([]string{"1", "x"}, 2)
	if err != nil {
		t.Fatal(err)
	}
	if formatted != "1\tx\n" {
		t.Errorf("FormatRow = %q, want %q", formatted, "1\tx\n")
	}
}

func TestJSONLInfo(t *testing.T) {
	lim := DefaultLimits()
	lim.BlockMaxRows = 2
	input := "{\"a\":1}\n{\"a\":2,\"b\":3}\n{\"c\":4}\n"
	st := openJSONLForTest(t, input, "data.jsonl", lim, RowLimit{})
	res := st.Scan(2)
	if res.Err != nil {
		t.Fatal(res.Err)
	}
	if res.Done || !res.Snapshot.Indexing {
		t.Fatalf("partial scan snapshot = %+v done=%v, want indexing", res.Snapshot, res.Done)
	}
	info := st.Info()
	if info.Format != "JSONL" || !info.Indexing || info.TotalRows != -1 || info.SizeBytes != -1 {
		t.Errorf("partial info = %+v, want JSONL indexing total -1 size -1", info)
	}
	if info.Rows != 2 || info.Cols != 2 {
		t.Errorf("partial info rows=%d cols=%d, want 2/2", info.Rows, info.Cols)
	}
	if len(info.Columns) != 2 || info.Columns[0].Name != "a" || info.Columns[1].Name != "b" {
		t.Errorf("partial columns = %+v, want a,b", info.Columns)
	}
	scanToDone(t, st, lim)
	info = st.Info()
	if info.Indexing || info.TotalRows != 3 || info.Rows != 3 {
		t.Errorf("final info = %+v, want rows 3 total 3 not indexing", info)
	}
	if len(info.Columns) != 3 || info.Columns[2].Name != "c" {
		t.Errorf("final columns = %+v, want a,b,c", info.Columns)
	}
}
