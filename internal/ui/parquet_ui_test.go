package ui

import (
	"bytes"
	"strings"
	"testing"

	"github.com/parquet-go/parquet-go"

	"github.com/siddhesh-agarwal/viewsv/internal/table"
)

type parquetUIRow struct {
	Name string `parquet:"name"`
	Note string `parquet:"note"`
}

func parquetUIFixture(t *testing.T, rows []parquetUIRow, options ...parquet.WriterOption) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := parquet.NewGenericWriter[parquetUIRow](&buf, options...)
	if _, err := w.Write(rows); err != nil {
		t.Fatalf("write parquet rows: %v", err)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("close parquet writer: %v", err)
	}
	return buf.Bytes()
}

func TestParquetModelLoadsWidensColumnsAndCopiesTabSeparatedRow(t *testing.T) {
	data := parquetUIFixture(t, []parquetUIRow{
		{Name: "Al", Note: "short"},
		{Name: "Beatrice", Note: "a much longer note that widens the column"},
	}, parquet.MaxRowsPerRowGroup(2))
	lim := table.DefaultLimits()
	lim.BlockMaxRows = 2
	m := newModelWithLimits("", "people.parquet", 0, false, lim)
	m.stdin = bytes.NewReader(data)
	m.termW, m.termH = 60, 10
	t.Cleanup(m.Close)

	msg := m.Init()()
	opened, ok := msg.(openedMsg)
	if !ok {
		t.Fatalf("Init msg = %T, want openedMsg", msg)
	}
	if opened.err != nil {
		t.Fatalf("open parquet: %v", opened.err)
	}
	_, next := m.Update(opened)
	drainCommands(t, m, next)

	if !m.loaded || m.loadErr != nil {
		t.Fatalf("loaded=%v loadErr=%v", m.loaded, m.loadErr)
	}
	if m.meta.Rows != 2 || m.meta.Cols != 2 {
		t.Fatalf("meta rows/cols = %d/%d, want 2/2", m.meta.Rows, m.meta.Cols)
	}
	if got := m.meta.Widths[0]; got < len("Beatrice") {
		t.Fatalf("name width = %d, want at least %d after block load", got, len("Beatrice"))
	}
	view := m.View()
	if !strings.Contains(view, "Beatrice") {
		t.Fatalf("view does not include loaded parquet row:\n%s", view)
	}

	m.moveTo(1, 0)
	var got string
	m.writeClipboard = func(s string) error {
		got = s
		return nil
	}
	cmd := m.copyCurrentRow()
	if cmd == nil {
		t.Fatal("copyCurrentRow returned nil")
	}
	m.Update(cmd())
	if want := "Beatrice\ta much longer note that widens the column\n"; got != want {
		t.Fatalf("copied row = %q, want %q", got, want)
	}
}
