package table

import (
	"strconv"
	"strings"
	"testing"
)

func TestConcurrentScanAndReadCSV(t *testing.T) {
	lim := DefaultLimits()
	lim.BlockMaxRows = 2
	lim.ScanBatchRows = 4
	var b strings.Builder
	b.WriteString("r\n")
	for i := 0; i < 2000; i++ {
		b.WriteString(strconv.Itoa(i))
		b.WriteByte('\n')
	}
	st, err := Open(Options{Filename: "t.csv", Stdin: strings.NewReader(b.String()), Limits: lim})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	first := st.Scan(4)
	if first.Err != nil || first.Done || first.Snapshot.Rows == 0 {
		t.Fatalf("initial scan = %+v, want published rows", first)
	}

	done := make(chan error, 1)
	go func() {
		for {
			res := st.Scan(4)
			if res.Err != nil {
				done <- res.Err
				return
			}
			if res.Done {
				done <- nil
				return
			}
		}
	}()

	for i := 0; i < 200; i++ {
		if _, err := st.LoadBlock(0); err != nil {
			t.Fatal(err)
		}
		var buf strings.Builder
		if _, err := st.WriteExport(&buf, ExportCSV, 0, 2, []int{0}, []string{"r"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestConcurrentScanAndReadJSONL(t *testing.T) {
	lim := DefaultLimits()
	lim.BlockMaxRows = 2
	lim.ScanBatchRows = 4
	input := strings.Repeat("{\"a\":1}\n", 2000)
	st, err := Open(Options{Filename: "t.jsonl", Stdin: strings.NewReader(input), Limits: lim})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	first := st.Scan(4)
	if first.Err != nil || first.Done || first.Snapshot.Rows == 0 {
		t.Fatalf("initial scan = %+v, want published rows", first)
	}

	done := make(chan error, 1)
	go func() {
		for {
			res := st.Scan(4)
			if res.Err != nil {
				done <- res.Err
				return
			}
			if res.Done {
				done <- nil
				return
			}
		}
	}()

	for i := 0; i < 200; i++ {
		if _, err := st.LoadBlock(0); err != nil {
			t.Fatal(err)
		}
		var buf strings.Builder
		if _, err := st.WriteExport(&buf, ExportCSV, 0, 2, []int{0}, []string{"a"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
