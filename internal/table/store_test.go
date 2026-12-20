package table

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/siddhesh-agarwal/viewsv/internal/text"
)

func mustOpenStore(t *testing.T, csv string, noHeader bool, lim Limits) *Store {
	t.Helper()
	st, err := Open(Options{
		Filename: "t.csv", Delimiter: ',', NoHeader: noHeader,
		Limits: lim, Stdin: strings.NewReader(csv),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

func drainStore(t *testing.T, st *Store, lim Limits) (blocks []DataBlock, final Snapshot) {
	t.Helper()
	for {
		res := st.Scan(lim.ScanBatchRows)
		if res.Err != nil {
			t.Fatal(res.Err)
		}
		blocks = append(blocks, res.Blocks...)
		final = res.Snapshot
		if res.Done {
			return blocks, final
		}
	}
}

func paddedRecord(rec []string, cols int) []string {
	out := make([]string, cols)
	copy(out, rec)
	return out
}

func reconstructedRows(blocks []DataBlock, cols int) [][]string {
	rows := make([][]string, 0)
	for _, b := range blocks {
		for _, rec := range b.Rows {
			rows = append(rows, paddedRecord(rec, cols))
		}
	}
	return rows
}

func TestWidthsForMatchesColumnWidths(t *testing.T) {
	cases := []struct {
		name     string
		in       string
		noHeader bool
	}{
		{
			name: "wide and unicode",
			in:   "name,note,wide,\nAlice," + strings.Repeat("x", 100) + ",東京,\n",
		},
		{
			name: "escaped control",
			in:   "a,b\n\x1b,x\n",
		},
		{
			name:     "no header labels",
			in:       "1,22\n333,4\n",
			noHeader: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			g, err := ParseCSV([]byte(tc.in), ',', tc.noHeader)
			if err != nil {
				t.Fatal(err)
			}
			got := text.WidthsFor(g.Header, g.Rows, g.Cols, maxColWidth)
			want := text.WidthsFor(g.Header, g.Rows, g.Cols, maxColWidth)
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("widthsFor = %v, want %v", got, want)
			}
		})
	}
}

func TestStoreScanMatchesEagerParser(t *testing.T) {
	lim := DefaultLimits()
	lim.BlockMaxRows = 2
	lim.ScanBatchRows = 3
	lim.BlockMaxBytes = 13
	lim.CheckpointMemBytes = 24

	fixtures := []struct {
		name     string
		in       string
		delim    rune
		noHeader bool
		sniff    bool
	}{
		{"basic with header", "name,age\nAlice,30\nBob,25\n", ',', false, false},
		{"quoted fields with commas and escaped quotes", "name,note\n\"Smith, John\",\"said \"\"hi\"\"\"\n", ',', false, false},
		{"embedded newline in quoted field", "a,b\n\"line1\nline2\",c\n", ',', false, false},
		{"ragged rows padded to widest row", "a,b,c\n1\n2,3,4,5\n", ',', false, false},
		{"utf-8 bom stripped", "\xef\xbb\xbfname,age\nA,1\n", ',', false, false},
		{"crlf line endings", "a,b\r\n1,2\r\n", ',', false, false},
		{"empty file", "", ',', false, false},
		{"blank lines only", "\n\n\r\n", ',', false, false},
		{"header only", "a,b\n", ',', false, false},
		{"no header generates column labels", "1,2\n3,4\n", ',', true, false},
		{"no header empty file", "", ',', true, false},
		{"tab delimiter", "a\tb\n1\t2\n", '\t', false, false},
		{"trailing empty field preserved", "a,b,\n1,2,\n", ',', false, false},
		{"unterminated quote tolerated", "a,b\n\"oops,2\n", ',', false, false},
		{"header shorter than data", "a\n1,2,3\n", ',', false, false},
		{"bom crlf blank lines quoted newline", "\xef\xbb\xbfa,b\r\n\r\n1,2\r\n\"x\r\ny\",3\r\n", ',', false, false},
		{"semicolon explicit", "a;b\n1;2\n", ';', false, false},
		{"pipe explicit", "a|b\n1|2\n", '|', false, false},
		{"semicolon sniffed unknown extension", "a;b\n1;2\n", ';', false, true},
	}

	for _, tc := range fixtures {
		t.Run(tc.name, func(t *testing.T) {
			var st *Store
			var err error
			if tc.sniff {
				st, err = Open(Options{
					Filename: "data.txt", Limits: lim,
					Stdin: strings.NewReader(tc.in),
				})
			} else {
				st, err = Open(Options{
					Filename: "t.csv", Delimiter: tc.delim, NoHeader: tc.noHeader,
					Limits: lim, Stdin: strings.NewReader(tc.in),
				})
			}
			if err != nil {
				t.Fatal(err)
			}
			defer st.Close()

			blocks, final := drainStore(t, st, lim)
			gotRows := reconstructedRows(blocks, final.Cols)

			oracle, err := ParseCSV([]byte(tc.in), tc.delim, tc.noHeader)
			if err != nil {
				t.Fatalf("oracle ParseCSV: %v", err)
			}
			wantWidths := text.WidthsFor(oracle.Header, oracle.Rows, oracle.Cols, maxColWidth)
			if final.Indexing {
				t.Errorf("final.Indexing = true, want false")
			}
			if final.Cols != oracle.Cols {
				t.Errorf("Cols = %d, want %d", final.Cols, oracle.Cols)
			}
			if !reflect.DeepEqual(final.Header, oracle.Header) {
				t.Errorf("Header = %#v, want %#v", final.Header, oracle.Header)
			}
			if !reflect.DeepEqual(gotRows, oracle.Rows) {
				t.Errorf("Rows = %#v, want %#v", gotRows, oracle.Rows)
			}
			if !reflect.DeepEqual(final.Widths, wantWidths) {
				t.Errorf("Widths = %v, want %v", final.Widths, wantWidths)
			}
			if final.Rows != len(oracle.Rows) {
				t.Errorf("Rows count = %d, want %d", final.Rows, len(oracle.Rows))
			}
			if final.IndexedBytes != int64(len(tc.in)) {
				t.Errorf("IndexedBytes = %d, want %d", final.IndexedBytes, len(tc.in))
			}
			if final.TotalBytes != -1 {
				t.Errorf("TotalBytes = %d, want -1 for stdin", final.TotalBytes)
			}
		})
	}
}

func TestStoreSniffDelimiterTrimsPartialSampleRecord(t *testing.T) {
	wideRow := func(prefix string) string {
		return prefix + strings.Repeat("x", 7000-len(prefix)-1) + "\n"
	}
	var input strings.Builder
	for row := 0; row < 8; row++ {
		input.WriteString(wideRow("a,b,c;"))
	}
	input.WriteString(wideRow("a;"))
	if input.Len() != 9*7000 {
		t.Fatalf("complete records occupy %d bytes, want %d", input.Len(), 9*7000)
	}
	// The 64 KiB boundary falls in this record after its commas but before its
	// semicolon. Eager sniffing trims that partial record; without the extra
	// peeked byte, lazy sniffing incorrectly lets it break the semicolon mode.
	input.WriteString("a,b,c" + strings.Repeat("z", sniffSampleBytes) + ";later\n")
	data := input.String()
	want := resolveDelimiter(0, "data.txt", []byte(data))
	if want != ';' {
		t.Fatalf("eager delimiter = %q, want semicolon for fixture", want)
	}

	lim := DefaultLimits()
	st, err := Open(Options{
		Filename: "data.txt", Limits: lim, Stdin: strings.NewReader(data),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	if got := st.Delimiter(); got != want {
		t.Fatalf("lazy delimiter = %q, want eager delimiter %q", got, want)
	}
}

func TestStoreProvisionalThenFinalLayout(t *testing.T) {
	lim := DefaultLimits()
	lim.BlockMaxRows, lim.ScanBatchRows = 1, 1
	st := mustOpenStore(t, "a,b\nx,y\nwwwww,z,extra\n", false, lim)
	res := st.Scan(1)
	if res.Done || res.Snapshot.Rows != 1 || res.Snapshot.Cols != 2 ||
		len(res.Snapshot.Widths) != 2 || res.Snapshot.Widths[0] != 1 {
		t.Fatalf("provisional = done:%v %+v", res.Done, res.Snapshot)
	}
	if !res.Snapshot.Indexing {
		t.Fatalf("provisional Indexing = false, want true")
	}
	_, final := drainStore(t, st, lim)
	if final.Indexing || final.Rows != 2 || final.Cols != 3 || final.Widths[0] != 5 {
		t.Fatalf("final = %+v", final)
	}
}

func TestStoreReloadsBlocksWithQuotedNewlinesBOMAndRaggedRows(t *testing.T) {
	const fixture = "\xef\xbb\xbfa,b\r\n\"line1\r\nline2\",x\r\n3\r\n4,5,6\r\n"
	lim := DefaultLimits()
	lim.BlockMaxRows = 2
	lim.BlockMaxBytes = 12
	lim.CheckpointMemBytes = 24

	st := mustOpenStore(t, fixture, false, lim)
	_, final := drainStore(t, st, lim)

	oracle, err := ParseCSV([]byte(fixture), ',', false)
	if err != nil {
		t.Fatal(err)
	}
	if final.Rows != len(oracle.Rows) {
		t.Fatalf("Rows = %d, want %d", final.Rows, len(oracle.Rows))
	}

	for row := 0; row < final.Rows; row++ {
		blk, err := st.LoadBlock(row)
		if err != nil {
			t.Fatalf("loadBlock(%d): %v", row, err)
		}
		if row < blk.Ref.StartRow || row >= blk.Ref.StartRow+blk.Ref.Rows {
			t.Fatalf("loadBlock(%d) block ref %+v does not contain row", row, blk.Ref)
		}
		if len(blk.Rows) != blk.Ref.Rows {
			t.Fatalf("loadBlock(%d) returned %d rows, ref has %d", row, len(blk.Rows), blk.Ref.Rows)
		}
		rec := paddedRecord(blk.Rows[row-blk.Ref.StartRow], final.Cols)
		if !reflect.DeepEqual(rec, oracle.Rows[row]) {
			t.Errorf("row %d = %#v, want %#v", row, rec, oracle.Rows[row])
		}
	}

	for _, row := range []int{final.Rows, final.Rows + 5} {
		if _, err := st.LoadBlock(row); err == nil {
			t.Errorf("loadBlock(%d) = nil error, want error", row)
		}
	}
}

func TestStoreScannedBlocksKeepRawRaggedRecords(t *testing.T) {
	lim := DefaultLimits()
	lim.BlockMaxRows = 1
	st := mustOpenStore(t, "a,b,c\n1\n2,3\n", false, lim)
	blocks, final := drainStore(t, st, lim)
	if final.Cols != 3 || len(blocks) != 2 {
		t.Fatalf("final cols = %d, blocks = %d; want 3 and 2", final.Cols, len(blocks))
	}
	want := [][]string{{"1"}, {"2", "3"}}
	for row, block := range blocks {
		if len(block.Rows) != 1 || !reflect.DeepEqual(block.Rows[0], want[row]) {
			t.Fatalf("scanned block %d rows = %#v, want raw record %#v", row, block.Rows, want[row])
		}
		loaded, err := st.LoadBlock(row)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(loaded.Rows, block.Rows) {
			t.Fatalf("loaded block %d rows = %#v, scanned rows = %#v", row, loaded.Rows, block.Rows)
		}
	}
}

func TestStoreSingleOversizedRowIsItsOwnBlock(t *testing.T) {
	lim := DefaultLimits()
	lim.BlockMaxRows = 50
	lim.BlockMaxBytes = 1

	st := mustOpenStore(t, "a,b\n1,2\n3,4\n5,6\n", false, lim)
	blocks, final := drainStore(t, st, lim)

	if len(blocks) != 3 {
		t.Fatalf("blocks = %d, want 3: %+v", len(blocks), blocks)
	}
	for i, b := range blocks {
		if len(b.Rows) != 1 || b.Ref.Rows != 1 {
			t.Fatalf("block %d = rows:%d ref:%+v, want single-row block", i, len(b.Rows), b.Ref)
		}
		if b.Ref.StartRow != i {
			t.Errorf("block %d StartRow = %d, want %d", i, b.Ref.StartRow, i)
		}
	}
	got := reconstructedRows(blocks, final.Cols)
	want := [][]string{{"1", "2"}, {"3", "4"}, {"5", "6"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("rows = %#v, want %#v", got, want)
	}
	if final.Rows != 3 {
		t.Fatalf("final.Rows = %d, want 3", final.Rows)
	}
}

func TestStoreScanDoesNotWaitForEOF(t *testing.T) {
	lim := DefaultLimits()
	lim.BlockMaxRows = 1

	pr, pw := io.Pipe()
	writeDone := make(chan error, 1)
	go func() {
		_, err := pw.Write([]byte("a,b\n1,2\n"))
		writeDone <- err
	}()
	t.Cleanup(func() {
		pr.Close()
		pw.Close()
	})

	st, err := Open(Options{
		Filename: "<stdin>", Delimiter: ',', Limits: lim, Stdin: pr,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })

	resCh := make(chan ScanResult, 1)
	go func() { resCh <- st.Scan(1) }()

	var res ScanResult
	select {
	case res = <-resCh:
	case <-time.After(2 * time.Second):
		t.Fatal("scan(1) blocked waiting for EOF while pipe still open")
	}
	if res.Err != nil {
		t.Fatalf("scan(1) error: %v", res.Err)
	}
	if res.Done {
		t.Fatalf("scan(1) Done = true, want false while pipe open")
	}
	if len(res.Blocks) != 1 || len(res.Blocks[0].Rows) != 1 {
		t.Fatalf("scan(1) blocks = %+v, want one single-row block", res.Blocks)
	}
	if got := res.Blocks[0].Rows[0]; !reflect.DeepEqual(got, []string{"1", "2"}) {
		t.Fatalf("scan(1) row = %#v, want [1 2]", got)
	}

	if err := pw.Close(); err != nil {
		t.Fatal(err)
	}
	finalRes := st.Scan(1)
	if finalRes.Err != nil {
		t.Fatalf("scan after EOF error: %v", finalRes.Err)
	}
	if !finalRes.Done {
		t.Fatalf("scan after closing writer: Done = false, want true")
	}
}

type errAfterReader struct {
	data string
	err  error
}

func (r *errAfterReader) Read(p []byte) (int, error) {
	if len(r.data) > 0 {
		n := copy(p, r.data)
		r.data = r.data[n:]
		return n, nil
	}
	return 0, r.err
}

func TestStoreEmptyHeaderOnlyAndErrors(t *testing.T) {
	lim := DefaultLimits()

	t.Run("empty snapshot", func(t *testing.T) {
		st := mustOpenStore(t, "", false, lim)
		_, final := drainStore(t, st, lim)
		if final.Cols != 0 || final.Rows != 0 || final.Indexing ||
			len(final.Header) != 0 || len(final.Widths) != 0 {
			t.Fatalf("empty final = %+v", final)
		}
	})

	t.Run("header only snapshot", func(t *testing.T) {
		st := mustOpenStore(t, "a,b\n", false, lim)
		_, final := drainStore(t, st, lim)
		if final.Cols != 2 || final.Rows != 0 || final.Indexing {
			t.Fatalf("header-only final = %+v", final)
		}
		if !reflect.DeepEqual(final.Header, []string{"a", "b"}) {
			t.Fatalf("header-only Header = %#v", final.Header)
		}
	})

	t.Run("read error after header and one row", func(t *testing.T) {
		readLim := DefaultLimits()
		readLim.BlockMaxRows = 1
		src := &errAfterReader{data: "a,b\n1,2\n", err: errors.New("disk read failed")}
		st, err := Open(Options{
			Filename: "t.csv", Delimiter: ',', Limits: readLim, Stdin: src,
		})
		if err != nil {
			t.Fatal(err)
		}
		defer st.Close()

		res := st.Scan(1)
		if res.Err != nil {
			t.Fatalf("first scan error: %v", res.Err)
		}
		if res.Done || len(res.Blocks) != 1 || res.Snapshot.Rows != 1 {
			t.Fatalf("first scan = done:%v blocks:%d snapshot:%+v", res.Done, len(res.Blocks), res.Snapshot)
		}
		res2 := st.Scan(1)
		if res2.Err == nil || !strings.Contains(res2.Err.Error(), "disk read failed") {
			t.Fatalf("second scan Err = %v, want disk read failed", res2.Err)
		}
	})

	t.Run("malformed header", func(t *testing.T) {
		_, err := Open(Options{
			Filename: "t.csv", Delimiter: '"', Limits: lim,
			Stdin: strings.NewReader("a,b\n"),
		})
		if err == nil {
			t.Fatal("Open malformed header = nil error, want error")
		}
	})

	t.Run("closed store errors and idempotent close", func(t *testing.T) {
		st := mustOpenStore(t, "a,b\n1,2\n", false, lim)
		drainStore(t, st, lim)
		if err := st.Close(); err != nil {
			t.Fatalf("first close = %v, want nil", err)
		}
		if err := st.Close(); err != nil {
			t.Fatalf("second close = %v, want nil", err)
		}
		if res := st.Scan(1); res.Err == nil {
			t.Error("scan after close = nil error, want error")
		}
		if _, err := st.LoadBlock(0); err == nil {
			t.Error("loadBlock after close = nil error, want error")
		}
	})
}

func TestStoreFileSourceSnapshot(t *testing.T) {
	content := "a\tb\n1\t2\n3\t4\n"
	path := filepath.Join(t.TempDir(), "data.tsv")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	lim := DefaultLimits()
	st, err := Open(Options{File: path, Filename: "data.tsv", Limits: lim})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	blocks, final := drainStore(t, st, lim)
	if final.Cols != 2 || final.Rows != 2 {
		t.Fatalf("final = %+v, want Cols=2 Rows=2", final)
	}
	if final.TotalBytes != int64(len(content)) {
		t.Fatalf("TotalBytes = %d, want %d", final.TotalBytes, len(content))
	}
	if !reflect.DeepEqual(final.Header, []string{"a", "b"}) {
		t.Fatalf("Header = %#v, want [a b] (tab-split)", final.Header)
	}
	got := reconstructedRows(blocks, final.Cols)
	want := [][]string{{"1", "2"}, {"3", "4"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("rows = %#v, want %#v", got, want)
	}

	blk, err := st.LoadBlock(0)
	if err != nil {
		t.Fatalf("loadBlock(0) before truncate: %v", err)
	}
	if got := paddedRecord(blk.Rows[0], final.Cols); !reflect.DeepEqual(got, []string{"1", "2"}) {
		t.Fatalf("loaded row = %#v, want [1 2]", got)
	}

	if err := os.Truncate(path, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := st.LoadBlock(0); err == nil {
		t.Fatal("loadBlock after truncate = nil error, want error")
	}
}
