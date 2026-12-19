package ui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/siddhesh-agarwal/viewsv/internal/table"
)

func runColumnSearch(t *testing.T, m *Model, query string) tea.Cmd {
	t.Helper()
	m.handleKey(keyMsg("$"))
	if !m.gotoing {
		t.Fatal("$ did not open goto prompt")
	}
	m.handleKey(keyMsg("/"))
	if !m.searching || m.gotoing {
		t.Fatalf("column search input: searching=%v gotoing=%v", m.searching, m.gotoing)
	}
	if m.input.Prompt != "$/" {
		t.Fatalf("column search prompt = %q, want $/", m.input.Prompt)
	}
	if query != "" {
		m.handleKey(keyMsg(query))
	}
	cmd := m.handleKey(keyMsg("enter"))
	if m.searching {
		t.Fatal("column search input still active after enter")
	}
	return cmd
}

func TestColumnSearchOnlyMatchesCurrentColumn(t *testing.T) {
	csv := "h1,h2,h3\nfoo,bar,foo\nbaz,foo,FOO\nfoo,foo,baz\n"
	m := newLoadedModel(t, csv, ',', false, 60, 12, table.DefaultLimits())
	m.moveTo(0, 1)

	cmd := runColumnSearch(t, m, "foo")
	if m.query != "foo" || m.queryCol != 1 {
		t.Fatalf("query=%q queryCol=%d, want foo / 1", m.query, m.queryCol)
	}
	if !m.searchRunning {
		t.Fatal("column search not marked running")
	}
	if status := m.statusText(); !strings.Contains(status, "search col 2") || !strings.Contains(status, "searching") {
		t.Fatalf("status while searching = %q, want column scope and searching", status)
	}

	m.Update(cmd())
	if m.hits == nil || m.hits.Count() != 2 {
		t.Fatalf("hits count = %v, want 2", m.hits)
	}
	if m.row != 1 || m.col != 1 {
		t.Errorf("cursor after search = (%d,%d), want (1,1)", m.row, m.col)
	}
	for _, pos := range []table.Pos{{Row: 1, Col: 1}, {Row: 2, Col: 1}} {
		if !m.isMatch(pos) {
			t.Errorf("expected match at %v", pos)
		}
	}
	for _, pos := range []table.Pos{{Row: 0, Col: 0}, {Row: 0, Col: 2}, {Row: 1, Col: 2}, {Row: 2, Col: 0}} {
		if m.isMatch(pos) {
			t.Errorf("match leaked outside searched column at %v", pos)
		}
	}
	status := m.statusText()
	for _, want := range []string{"search col 2", "/foo", "2 matches"} {
		if !strings.Contains(status, want) {
			t.Errorf("status = %q, want %q", status, want)
		}
	}

	m.handleKey(keyMsg("n"))
	if m.row != 2 || m.col != 1 {
		t.Errorf("n moved to (%d,%d), want (2,1)", m.row, m.col)
	}
	m.handleKey(keyMsg("n"))
	if m.row != 1 || m.col != 1 {
		t.Errorf("n did not wrap to (%d,%d), want (1,1)", m.row, m.col)
	}
	m.handleKey(keyMsg("N"))
	if m.row != 2 || m.col != 1 {
		t.Errorf("N moved to (%d,%d), want (2,1)", m.row, m.col)
	}

	if cleanup := m.handleKey(keyMsg("esc")); cleanup != nil {
		cleanup()
	}
	if m.query != "" || m.queryCol != -1 || m.hits != nil {
		t.Errorf("after clear: query=%q queryCol=%d hits=%v", m.query, m.queryCol, m.hits)
	}

	m.Update(runSearch(t, m, "foo")())
	if m.queryCol != -1 || m.hits == nil || m.hits.Count() != 6 {
		t.Errorf("plain search: queryCol=%d hits=%v, want -1 and 6 hits", m.queryCol, m.hits)
	}
	if strings.Contains(m.statusText(), "search col") {
		t.Errorf("plain search status = %q, should not have column scope", m.statusText())
	}
}

func TestColumnSearchInputCancelKeepsPreviousSearch(t *testing.T) {
	csv := "a,b,c\nfoo,foo,bar\nbaz,qux,foo\n"
	m := newLoadedModel(t, csv, ',', false, 60, 12, table.DefaultLimits())
	m.Update(runSearch(t, m, "foo")())
	if m.hits == nil || m.hits.Count() != 3 || m.queryCol != -1 {
		t.Fatalf("setup hits=%v queryCol=%d, want 3 / -1", m.hits, m.queryCol)
	}
	oldHits := m.hits

	m.moveTo(0, 2)
	m.handleKey(keyMsg("$"))
	m.handleKey(keyMsg("/"))
	if !m.searching || m.input.Prompt != "$/" {
		t.Fatalf("scoped input not active: searching=%v prompt=%q", m.searching, m.input.Prompt)
	}
	m.handleKey(keyMsg("bar"))
	m.handleKey(keyMsg("esc"))
	if m.searching {
		t.Fatal("esc did not close scoped input")
	}
	if m.query != "foo" || m.queryCol != -1 || m.hits != oldHits || m.hitCount != 3 {
		t.Errorf("esc changed previous search: query=%q queryCol=%d hits=%v count=%d",
			m.query, m.queryCol, m.hits, m.hitCount)
	}

	m.Update(runColumnSearch(t, m, "foo")())
	if m.queryCol != 2 || m.hits == nil || m.hits.Count() != 1 {
		t.Fatalf("scoped search: queryCol=%d hits=%v, want 2 / 1 hit", m.queryCol, m.hits)
	}
	if !strings.Contains(m.statusText(), "search col 3") {
		t.Errorf("status = %q, want search col 3", m.statusText())
	}
}

func TestColumnSearchZeroMatchesAndShortRows(t *testing.T) {
	csv := "a,b,c\nx,y,z\nx\n"
	m := newLoadedModel(t, csv, ',', false, 60, 12, table.DefaultLimits())
	m.moveTo(1, 2)

	m.Update(runColumnSearch(t, m, "x")())
	if m.hits == nil || m.hits.Count() != 0 {
		t.Fatalf("hits = %v, want empty hit list", m.hits)
	}
	if m.row != 1 || m.col != 2 {
		t.Errorf("zero-match search moved cursor to (%d,%d)", m.row, m.col)
	}
	status := m.statusText()
	if !strings.Contains(status, "search col 3") || !strings.Contains(status, "0 matches") {
		t.Errorf("status = %q, want search col 3 and 0 matches", status)
	}
}

func TestDollarDigitsThenSlashStaysGoto(t *testing.T) {
	m := newLoadedModel(t, "a,b,c\n1,2,3\n", ',', false, 60, 12, table.DefaultLimits())
	m.handleKey(keyMsg("$"))
	m.handleKey(keyMsg("2"))
	m.handleKey(keyMsg("/"))
	if m.searching || !m.gotoing {
		t.Fatalf("$/ after digits: searching=%v gotoing=%v", m.searching, m.gotoing)
	}
	if got := m.input.Value(); got != "2" {
		t.Errorf("goto value = %q, want 2", got)
	}
	m.handleKey(keyMsg("esc"))
}
