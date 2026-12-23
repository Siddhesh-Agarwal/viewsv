package table

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

func openScannedStore(t *testing.T, input string, lim Limits) *Store {
	t.Helper()
	st, err := Open(Options{
		Filename: "t.csv",
		Stdin:    strings.NewReader(input),
		Limits:   lim,
	})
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
			return st
		}
	}
}

func TestIterateRowsLoadsBlocks(t *testing.T) {
	lim := DefaultLimits()
	lim.BlockMaxRows = 2
	var b strings.Builder
	b.WriteString("r\n")
	for i := 0; i < 6; i++ {
		b.WriteString(strconv.Itoa(i) + "\n")
	}
	st := openScannedStore(t, b.String(), lim)

	var gotRows []int
	var gotVals []string
	err := st.IterateRows(1, 5, func(row int, record []string) error {
		gotRows = append(gotRows, row)
		gotVals = append(gotVals, record[0])
		return nil
	})
	if err != nil {
		t.Fatalf("IterateRows: %v", err)
	}
	if !reflect.DeepEqual(gotRows, []int{1, 2, 3, 4}) {
		t.Errorf("rows = %v, want [1 2 3 4]", gotRows)
	}
	if !reflect.DeepEqual(gotVals, []string{"1", "2", "3", "4"}) {
		t.Errorf("values = %v, want [1 2 3 4]", gotVals)
	}

	stop := errors.New("stop")
	var seen []int
	err = st.IterateRows(0, 5, func(row int, record []string) error {
		seen = append(seen, row)
		if row == 2 {
			return stop
		}
		return nil
	})
	if !errors.Is(err, stop) {
		t.Errorf("callback error = %v, want stop", err)
	}
	if !reflect.DeepEqual(seen, []int{0, 1, 2}) {
		t.Errorf("seen = %v, want [0 1 2]", seen)
	}

	if err := st.IterateRows(4, 2, func(int, []string) error { return nil }); err == nil {
		t.Error("start > end did not return an error")
	}
	if err := st.IterateRows(0, 10, func(int, []string) error { return nil }); err == nil {
		t.Error("end past known rows did not return an error")
	}
}

func TestExportFormatForPath(t *testing.T) {
	cases := []struct {
		path string
		want ExportFormat
		ok   bool
	}{
		{"out.csv", ExportCSV, true},
		{"OUT.CSV", ExportCSV, true},
		{"out.tsv", ExportTSV, true},
		{"out.tab", ExportTSV, true},
		{"out.json", ExportJSON, true},
		{"out.jsonl", ExportJSONL, true},
		{"out.ndjson", ExportJSONL, true},
		{"out.txt", 0, false},
		{"out", 0, false},
	}
	for _, tt := range cases {
		got, ok := ExportFormatForPath(tt.path)
		if ok != tt.ok || (ok && got != tt.want) {
			t.Errorf("ExportFormatForPath(%q) = (%v, %v), want (%v, %v)", tt.path, got, ok, tt.want, tt.ok)
		}
	}
}

func TestWriteExportCSVAndTSV(t *testing.T) {
	lim := DefaultLimits()
	st := openScannedStore(t, "a,b,c\n1,\"x,y\",3\n4,5\n", lim)

	var buf bytes.Buffer
	n, err := st.WriteExport(&buf, ExportCSV, 0, 2, []int{0, 1, 2}, []string{"a", "b", "c"})
	if err != nil {
		t.Fatalf("WriteExport CSV: %v", err)
	}
	if n != 2 {
		t.Errorf("rows written = %d, want 2", n)
	}
	if got, want := buf.String(), "a,b,c\n1,\"x,y\",3\n4,5,\n"; got != want {
		t.Errorf("CSV output = %q, want %q", got, want)
	}

	buf.Reset()
	n, err = st.WriteExport(&buf, ExportTSV, 0, 2, []int{1}, nil)
	if err != nil {
		t.Fatalf("WriteExport TSV: %v", err)
	}
	if n != 2 {
		t.Errorf("rows written = %d, want 2", n)
	}
	if got, want := buf.String(), "x,y\n5\n"; got != want {
		t.Errorf("TSV output = %q, want %q", got, want)
	}

	st2 := openScannedStore(t, "a,b\n\"x\ty\",z\n", lim)
	buf.Reset()
	if _, err := st2.WriteExport(&buf, ExportTSV, 0, 1, []int{0, 1}, []string{"a", "b"}); err != nil {
		t.Fatalf("WriteExport TSV quoted: %v", err)
	}
	if got, want := buf.String(), "a\tb\n\"x\ty\"\tz\n"; got != want {
		t.Errorf("TSV quoted output = %q, want %q", got, want)
	}
}

func TestWriteExportJSONAndJSONL(t *testing.T) {
	lim := DefaultLimits()
	st := openScannedStore(t, "a,b\n1,x\n2,y\n", lim)

	var buf bytes.Buffer
	n, err := st.WriteExport(&buf, ExportJSON, 0, 2, []int{0, 1}, []string{"a", "b"})
	if err != nil {
		t.Fatalf("WriteExport JSON: %v", err)
	}
	if n != 2 {
		t.Errorf("rows written = %d, want 2", n)
	}
	wantJSON := "[\n  {\n    \"a\": \"1\",\n    \"b\": \"x\"\n  },\n  {\n    \"a\": \"2\",\n    \"b\": \"y\"\n  }\n]\n"
	if got := buf.String(); got != wantJSON {
		t.Errorf("JSON output = %q, want %q", got, wantJSON)
	}

	buf.Reset()
	n, err = st.WriteExport(&buf, ExportJSONL, 0, 2, []int{0, 1}, []string{"a", "b"})
	if err != nil {
		t.Fatalf("WriteExport JSONL: %v", err)
	}
	if n != 2 {
		t.Errorf("rows written = %d, want 2", n)
	}
	wantJSONL := "{\"a\":\"1\",\"b\":\"x\"}\n{\"a\":\"2\",\"b\":\"y\"}\n"
	if got := buf.String(); got != wantJSONL {
		t.Errorf("JSONL output = %q, want %q", got, wantJSONL)
	}

	buf.Reset()
	if _, err := st.WriteExport(&buf, ExportJSON, 2, 2, []int{0, 1}, []string{"a", "b"}); err != nil {
		t.Fatalf("WriteExport empty JSON: %v", err)
	}
	if got, want := buf.String(), "[]\n"; got != want {
		t.Errorf("empty JSON output = %q, want %q", got, want)
	}

	buf.Reset()
	if _, err := st.WriteExport(&buf, ExportJSONL, 2, 2, []int{0, 1}, []string{"a", "b"}); err != nil {
		t.Fatalf("WriteExport empty JSONL: %v", err)
	}
	if buf.Len() != 0 {
		t.Errorf("empty JSONL output = %q, want empty", buf.String())
	}

	st2 := openScannedStore(t, "a,a,,a_2\n1,2,3,4\n", lim)
	buf.Reset()
	if _, err := st2.WriteExport(&buf, ExportJSON, 0, 1, []int{0, 1, 2, 3}, []string{"a", "a", "", "a_2"}); err != nil {
		t.Fatalf("WriteExport duplicate headers: %v", err)
	}
	var decoded []map[string]string
	if err := json.Unmarshal(buf.Bytes(), &decoded); err != nil {
		t.Fatalf("duplicate-header JSON invalid: %v\n%s", err, buf.String())
	}
	if len(decoded) != 1 {
		t.Fatalf("decoded rows = %d, want 1", len(decoded))
	}
	want := map[string]string{"a": "1", "a_2": "2", "column_3": "3", "a_2_2": "4"}
	if !reflect.DeepEqual(decoded[0], want) {
		t.Errorf("decoded = %v, want %v\n%s", decoded[0], want, buf.String())
	}
}

func TestExportFileAtomicAndErrors(t *testing.T) {
	lim := DefaultLimits()
	st := openScannedStore(t, "a,b\n1,2\n3,4\n", lim)
	dir := t.TempDir()
	target := filepath.Join(dir, "out.csv")

	n, err := st.ExportFile(target, ExportCSV, 0, 2, []int{0, 1}, []string{"a", "b"})
	if err != nil {
		t.Fatalf("ExportFile: %v", err)
	}
	if n != 2 {
		t.Errorf("rows = %d, want 2", n)
	}
	got, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if want := "a,b\n1,2\n3,4\n"; string(got) != want {
		t.Errorf("file = %q, want %q", got, want)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "out.csv" {
		t.Errorf("dir entries = %v, want only out.csv", entries)
	}

	// Failing export leaves an existing target untouched and removes its temp.
	if err := os.WriteFile(target, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := st.ExportFile(target, ExportCSV, 0, 10, []int{0, 1}, []string{"a", "b"}); err == nil {
		t.Fatal("out-of-range export did not return an error")
	}
	got, err = os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "old" {
		t.Errorf("target after failed export = %q, want %q", got, "old")
	}
	entries, err = os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Errorf("dir entries after failed export = %v, want only out.csv", entries)
	}

	if _, err := st.ExportFile(filepath.Join(dir, "missing", "out.csv"), ExportCSV, 0, 2, []int{0, 1}, []string{"a", "b"}); err == nil {
		t.Error("export into missing directory did not return an error")
	}
}
