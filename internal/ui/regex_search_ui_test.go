package ui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/siddhesh-agarwal/viewsv/internal/table"
)

func ctrlRKey() tea.KeyMsg {
	return tea.KeyMsg{Type: tea.KeyCtrlR}
}

func TestRegexSearchToggleAndStickyMode(t *testing.T) {
	csv := "name,note\nAlice,ALPHA\nbob,alpha\ncarol,beta42\n"
	m := newLoadedModel(t, csv, ',', false, 60, 12, table.DefaultLimits())

	// Ctrl+R outside the search prompt does nothing.
	m.handleKey(ctrlRKey())
	if m.regexMode {
		t.Fatal("ctrl+r outside search prompt toggled regex mode")
	}

	m.handleKey(keyMsg("/"))
	if !m.searching || m.input.Prompt != "/" {
		t.Fatalf("search input: searching=%v prompt=%q", m.searching, m.input.Prompt)
	}
	m.handleKey(keyMsg("alpha"))
	m.handleKey(ctrlRKey())
	if !m.regexMode || m.input.Prompt != "re/" {
		t.Fatalf("after ctrl+r: regexMode=%v prompt=%q, want true re/", m.regexMode, m.input.Prompt)
	}
	if got := m.input.Value(); got != "alpha" {
		t.Fatalf("ctrl+r changed input value to %q", got)
	}

	cmd := m.handleKey(keyMsg("enter"))
	if m.searching || !m.searchRunning || !m.queryRegex {
		t.Fatalf("after enter: searching=%v running=%v queryRegex=%v", m.searching, m.searchRunning, m.queryRegex)
	}
	if cmd == nil {
		t.Fatal("regex search returned nil command")
	}
	if status := m.statusText(); !strings.Contains(status, "re/alpha") || !strings.Contains(status, "searching") {
		t.Fatalf("status while regex searching = %q, want re/alpha and searching", status)
	}
	m.Update(cmd())
	if m.hits == nil || m.hits.Count() != 1 {
		t.Fatalf("regex hits = %v, want 1 case-sensitive match", m.hits)
	}
	if !m.isMatch(table.Pos{Row: 1, Col: 1}) {
		t.Error("lowercase alpha in row 1 not highlighted")
	}
	if m.isMatch(table.Pos{Row: 0, Col: 1}) {
		t.Error("uppercase ALPHA matched a case-sensitive regex")
	}
	status := m.statusText()
	for _, want := range []string{"re/alpha", "1 match"} {
		if !strings.Contains(status, want) {
			t.Errorf("status = %q, want %q", status, want)
		}
	}

	if cleanup := m.handleKey(keyMsg("esc")); cleanup != nil {
		cleanup()
	}
	// Sticky mode survives clearing: the next search starts in regex mode.
	m.handleKey(keyMsg("/"))
	if !m.searching || m.input.Prompt != "re/" || !m.regexMode {
		t.Fatalf("next search: searching=%v prompt=%q regexMode=%v, want re/ sticky",
			m.searching, m.input.Prompt, m.regexMode)
	}
	m.handleKey(keyMsg("(?i)alpha"))
	m.Update(m.handleKey(keyMsg("enter"))())
	if m.hits == nil || m.hits.Count() != 2 {
		t.Fatalf("(?i)alpha hits = %v, want 2", m.hits)
	}
	if !m.queryRegex {
		t.Error("queryRegex not set for sticky regex search")
	}
	m.handleKey(keyMsg("esc"))

	// Toggling back restores literal smartcase search.
	m.handleKey(keyMsg("/"))
	m.handleKey(ctrlRKey())
	if m.regexMode || m.input.Prompt != "/" {
		t.Fatalf("toggle back: regexMode=%v prompt=%q, want false /", m.regexMode, m.input.Prompt)
	}
	m.handleKey(keyMsg("alpha"))
	m.Update(m.handleKey(keyMsg("enter"))())
	if m.queryRegex {
		t.Error("literal search marked as regex")
	}
	if m.hits == nil || m.hits.Count() != 2 {
		t.Fatalf("literal alpha hits = %v, want 2 smartcase matches", m.hits)
	}
	if strings.Contains(m.statusText(), "re/") {
		t.Errorf("literal search status = %q, should not show regex prefix", m.statusText())
	}
}

func TestRegexColumnSearch(t *testing.T) {
	csv := "a,b,c\nfoo1,bar,baz\nvalue,foo2,foo3\n"
	m := newLoadedModel(t, csv, ',', false, 60, 12, table.DefaultLimits())
	m.moveTo(0, 1)

	m.handleKey(keyMsg("$"))
	m.handleKey(keyMsg("/"))
	if !m.searching || m.input.Prompt != "$/" {
		t.Fatalf("column search input: searching=%v prompt=%q", m.searching, m.input.Prompt)
	}
	m.handleKey(keyMsg(`^foo\d+$`))
	m.handleKey(ctrlRKey())
	if !m.regexMode || m.input.Prompt != "re$/" {
		t.Fatalf("column regex toggle: regexMode=%v prompt=%q, want true re$/", m.regexMode, m.input.Prompt)
	}
	cmd := m.handleKey(keyMsg("enter"))
	if cmd == nil {
		t.Fatal("column regex search returned nil command")
	}
	m.Update(cmd())
	if m.queryCol != 1 || !m.queryRegex {
		t.Fatalf("queryCol=%d queryRegex=%v, want 1 true", m.queryCol, m.queryRegex)
	}
	if m.hits == nil || m.hits.Count() != 1 {
		t.Fatalf("regex hits = %v, want 1", m.hits)
	}
	if !m.isMatch(table.Pos{Row: 1, Col: 1}) {
		t.Error("expected match at row 1 col 1")
	}
	if m.isMatch(table.Pos{Row: 0, Col: 0}) || m.isMatch(table.Pos{Row: 1, Col: 2}) {
		t.Error("regex match leaked outside searched column")
	}
	status := m.statusText()
	for _, want := range []string{"search col 2: re/", "1 match"} {
		if !strings.Contains(status, want) {
			t.Errorf("status = %q, want %q", status, want)
		}
	}
}

func TestRegexEscPreservesPreviousSearch(t *testing.T) {
	csv := "name,note\nAlice,ALPHA\nbob,alpha\ncarol,beta42\n"
	m := newLoadedModel(t, csv, ',', false, 60, 12, table.DefaultLimits())
	m.Update(runSearch(t, m, "alpha")())
	if m.hits == nil || m.hits.Count() != 2 || m.queryRegex || m.queryCol != -1 {
		t.Fatalf("setup query=%q hits=%v regex=%v col=%d", m.query, m.hits, m.queryRegex, m.queryCol)
	}
	oldHits := m.hits

	m.handleKey(keyMsg("/"))
	m.handleKey(ctrlRKey())
	m.handleKey(keyMsg("alpha"))
	m.handleKey(keyMsg("esc"))
	if m.searching {
		t.Fatal("esc did not close regex input")
	}
	if !m.regexMode {
		t.Error("esc reverted sticky regex mode")
	}
	if m.query != "alpha" || m.queryRegex || m.queryCol != -1 || m.hits != oldHits || m.hitCount != 2 {
		t.Errorf("esc changed previous search: query=%q regex=%v col=%d hits=%v count=%d",
			m.query, m.queryRegex, m.queryCol, m.hits, m.hitCount)
	}
	status := m.statusText()
	if !strings.Contains(status, "/alpha") || strings.Contains(status, "re/alpha") {
		t.Errorf("status after cancel = %q, want previous literal search", status)
	}

	// Reopening uses the sticky regex mode even though Esc kept the old query.
	m.handleKey(keyMsg("/"))
	if m.input.Prompt != "re/" {
		t.Errorf("reopened prompt = %q, want re/", m.input.Prompt)
	}
	m.handleKey(keyMsg("esc"))
}

func TestRegexInvalidPatternShowsError(t *testing.T) {
	m := newLoadedModel(t, "a,b\nx,y\n", ',', false, 60, 12, table.DefaultLimits())
	m.handleKey(keyMsg("/"))
	m.handleKey(ctrlRKey())
	m.handleKey(keyMsg("["))
	cmd := m.handleKey(keyMsg("enter"))
	if cmd == nil {
		t.Fatal("invalid regex returned no search command")
	}
	m.Update(cmd())
	if m.hits != nil || m.searchRunning {
		t.Fatalf("invalid regex: hits=%v running=%v", m.hits, m.searchRunning)
	}
	status := m.statusText()
	for _, want := range []string{"re/[", "search failed", "invalid regex"} {
		if !strings.Contains(status, want) {
			t.Errorf("status = %q, want %q", status, want)
		}
	}
	if cleanup := m.handleKey(keyMsg("esc")); cleanup != nil {
		cleanup()
	}
	if m.query != "" || m.searchErr != "" {
		t.Errorf("after clear: query=%q searchErr=%q", m.query, m.searchErr)
	}
}
