package ui

import (
	"fmt"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/siddhesh-agarwal/viewsv/internal/table"
)

func limitedCSVFixture(rows int) string {
	var b strings.Builder
	b.WriteString("id,label\n")
	for i := 1; i <= rows; i++ {
		fmt.Fprintf(&b, "%d,row-%04d\n", i, i)
	}
	return b.String()
}

func TestHeadLimitModelShowsOnlyFirstRows(t *testing.T) {
	m := NewModelWithRowLimit("", "t.csv", ',', false, table.RowLimit{Kind: table.RowLimitHead, N: 2})
	t.Cleanup(m.Close)
	m.stdin = strings.NewReader(limitedCSVFixture(3))
	m.termW, m.termH = 80, 10

	msg := m.Init()()
	opened, ok := msg.(openedMsg)
	if !ok {
		t.Fatalf("Init msg = %T, want openedMsg", msg)
	}
	if opened.err != nil {
		t.Fatal(opened.err)
	}
	_, next := m.Update(opened)
	drainCommands(t, m, next)

	if m.meta.Rows != 2 || m.meta.Indexing {
		t.Fatalf("meta = %+v, want 2 non-indexing rows", m.meta)
	}
	plain := ansi.Strip(m.View())
	for _, want := range []string{"id", "label", "row-0001", "row-0002"} {
		if !strings.Contains(plain, want) {
			t.Fatalf("view missing %q:\n%s", want, plain)
		}
	}
	if strings.Contains(plain, "row-0003") {
		t.Fatalf("view leaked row beyond head limit:\n%s", plain)
	}
}

func TestTailLimitModelShowsHeaderWhileIndexingThenLastRows(t *testing.T) {
	m := NewModelWithRowLimit("", "t.csv", ',', false, table.RowLimit{Kind: table.RowLimitTail, N: 2})
	t.Cleanup(m.Close)
	m.stdin = strings.NewReader(limitedCSVFixture(200))
	m.termW, m.termH = 80, 10

	msg := m.Init()()
	opened, ok := msg.(openedMsg)
	if !ok {
		t.Fatalf("Init msg = %T, want openedMsg", msg)
	}
	if opened.err != nil {
		t.Fatal(opened.err)
	}
	_, next := m.Update(opened)

	if !m.loaded || !m.meta.Indexing || m.meta.Rows != 0 || m.meta.Cols != 2 {
		t.Fatalf("initial tail state: loaded=%v meta=%+v", m.loaded, m.meta)
	}
	if !strings.Contains(m.statusText(), "indexing") {
		t.Fatalf("status = %q, want indexing progress", m.statusText())
	}
	plain := ansi.Strip(m.View())
	for _, want := range []string{"id", "label", "(indexing…)"} {
		if !strings.Contains(plain, want) {
			t.Fatalf("initial tail view missing %q:\n%s", want, plain)
		}
	}

	drainCommands(t, m, next)
	if m.meta.Indexing || m.meta.Rows != 2 {
		t.Fatalf("final meta = %+v, want 2 non-indexing rows", m.meta)
	}
	plain = ansi.Strip(m.View())
	for _, want := range []string{"id", "label", "row-0199", "row-0200"} {
		if !strings.Contains(plain, want) {
			t.Fatalf("final tail view missing %q:\n%s", want, plain)
		}
	}
	for _, hidden := range []string{"row-0001", "row-0198"} {
		if strings.Contains(plain, hidden) {
			t.Fatalf("final tail view leaked %q:\n%s", hidden, plain)
		}
	}
	if !strings.Contains(m.statusText(), "row 1/2") {
		t.Fatalf("final status = %q, want row 1/2", m.statusText())
	}
}

func TestZeroLimitModelShowsHeaderAndNoDataRows(t *testing.T) {
	for _, kind := range []table.RowLimitKind{table.RowLimitHead, table.RowLimitTail} {
		name := "head"
		if kind == table.RowLimitTail {
			name = "tail"
		}
		t.Run(name, func(t *testing.T) {
			m := NewModelWithRowLimit("", "t.csv", ',', false, table.RowLimit{Kind: kind, N: 0})
			t.Cleanup(m.Close)
			m.stdin = strings.NewReader(limitedCSVFixture(1))
			m.termW, m.termH = 80, 10

			msg := m.Init()()
			opened, ok := msg.(openedMsg)
			if !ok {
				t.Fatalf("Init msg = %T, want openedMsg", msg)
			}
			if opened.err != nil {
				t.Fatal(opened.err)
			}
			_, next := m.Update(opened)
			drainCommands(t, m, next)

			if m.meta.Rows != 0 || m.meta.Cols != 2 || m.meta.Indexing {
				t.Fatalf("meta = %+v, want 0 rows and 2 cols", m.meta)
			}
			plain := ansi.Strip(m.View())
			for _, want := range []string{"id", "label", "(no data rows)"} {
				if !strings.Contains(plain, want) {
					t.Fatalf("view missing %q:\n%s", want, plain)
				}
			}
			if strings.Contains(plain, "row-0001") {
				t.Fatalf("zero limit view leaked row:\n%s", plain)
			}
			if !strings.Contains(m.statusText(), "0 rows") {
				t.Fatalf("status = %q, want 0 rows", m.statusText())
			}
		})
	}
}
