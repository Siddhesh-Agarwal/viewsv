package ui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/siddhesh-agarwal/viewsv/internal/table"
)

func submitGoto(t *testing.T, m *Model, prefix, input string) {
	t.Helper()
	m.handleKey(keyMsg(prefix))
	if !m.input.Focused() {
		t.Fatalf("%q did not open goto input", prefix)
	}
	if input != "" {
		m.handleKey(keyMsg(input))
	}
	m.handleKey(keyMsg("enter"))
}

func TestGotoRowColumnAndBoth(t *testing.T) {
	m := makeNavModel(t, 20, 8, 20, 8)
	m.moveTo(2, 2)

	m.handleKey(keyMsg(":"))
	if !m.input.Focused() || m.input.Prompt != ":" {
		t.Fatalf(": opened prompt %q focused=%v, want : focused", m.input.Prompt, m.input.Focused())
	}
	if plain := ansi.Strip(m.bottomLine(40)); !strings.Contains(plain, ":") {
		t.Errorf("bottom line while entering goto = %q, want prompt", plain)
	}
	m.handleKey(keyMsg("15"))
	m.handleKey(keyMsg("enter"))
	if m.input.Focused() {
		t.Error("goto input still focused after enter")
	}
	if m.row != 14 || m.col != 2 {
		t.Errorf(":15 moved cursor to (%d,%d), want (14,2)", m.row, m.col)
	}

	m.handleKey(keyMsg("$"))
	if !m.input.Focused() || m.input.Prompt != "$" {
		t.Fatalf("$ opened prompt %q focused=%v, want $ focused", m.input.Prompt, m.input.Focused())
	}
	m.handleKey(keyMsg("4"))
	m.handleKey(keyMsg("enter"))
	if m.row != 14 || m.col != 3 {
		t.Errorf("$4 moved cursor to (%d,%d), want (14,3)", m.row, m.col)
	}

	submitGoto(t, m, ":", "7$6")
	if m.row != 6 || m.col != 5 {
		t.Errorf(":7$6 moved cursor to (%d,%d), want (6,5)", m.row, m.col)
	}

	submitGoto(t, m, ":", "999$99")
	if m.row != 19 || m.col != 7 {
		t.Errorf("out-of-range goto moved cursor to (%d,%d), want (19,7)", m.row, m.col)
	}

	m.moveTo(5, 2)
	submitGoto(t, m, "$", "")
	if m.row != 5 || m.col != 7 {
		t.Errorf("empty $ moved cursor to (%d,%d), want (5,7)", m.row, m.col)
	}
}

func TestGotoCancelFilteringAndPromptReset(t *testing.T) {
	m := makeNavModel(t, 20, 8, 40, 10)
	m.moveTo(2, 2)

	m.handleKey(keyMsg(":"))
	m.handleKey(keyMsg("12x$3q$"))
	if got := m.input.Value(); got != "12$3" {
		t.Errorf("goto input value = %q, want %q", got, "12$3")
	}
	if cmd := m.handleKey(keyMsg("q")); cmd != nil {
		t.Error("q while entering goto returned a command")
	}
	m.handleKey(keyMsg("esc"))
	if m.input.Focused() {
		t.Error("goto input still focused after esc")
	}
	if m.row != 2 || m.col != 2 {
		t.Errorf("canceled goto moved cursor to (%d,%d), want (2,2)", m.row, m.col)
	}

	m.handleKey(keyMsg(":"))
	m.handleKey(keyMsg("esc"))
	m.handleKey(keyMsg("/"))
	if !m.searching || m.input.Prompt != "/" {
		t.Errorf("search after goto: searching=%v prompt=%q, want true /", m.searching, m.input.Prompt)
	}
	m.handleKey(keyMsg("esc"))

	m.Update(tea.WindowSizeMsg{Width: 30, Height: 10})
	m.handleKey(keyMsg("$"))
	m.Update(tea.WindowSizeMsg{Width: 24, Height: 10})
	if m.input.Width != 20 {
		t.Errorf("goto input width after resize = %d, want 20", m.input.Width)
	}
	m.handleKey(keyMsg("esc"))
}

func TestGotoEmptyAndColumnlessGrids(t *testing.T) {
	empty := makeNavModel(t, 0, 0, 40, 10)
	empty.handleKey(keyMsg(":"))
	empty.handleKey(keyMsg("$"))
	if empty.input.Focused() {
		t.Error("goto input opened on empty grid")
	}

	headerOnly := makeNavModel(t, 0, 3, 40, 10)
	headerOnly.handleKey(keyMsg(":"))
	if headerOnly.input.Focused() {
		t.Error("row goto opened with no data rows")
	}
	headerOnly.handleKey(keyMsg("$"))
	if !headerOnly.input.Focused() {
		t.Fatal("column goto did not open on header-only grid")
	}
	headerOnly.handleKey(keyMsg("esc"))
}

func TestGotoBlockedWhileIndexing(t *testing.T) {
	lim := table.DefaultLimits()
	lim.InitialScanRows = 1
	lim.ScanBatchRows = 1
	m := newModelWithLimits("", "t.csv", ',', false, lim)
	t.Cleanup(m.Close)
	m.stdin = strings.NewReader("a,b\n1,2\n3,4\n")
	m.termW, m.termH = 40, 10
	opened, ok := m.Init()().(openedMsg)
	if !ok {
		t.Fatal("Init did not return openedMsg")
	}
	if _, next := m.Update(opened); next == nil {
		t.Fatal("expected background scan command")
	}
	if !m.meta.Indexing {
		t.Fatal("expected indexing to be in progress")
	}
	m.handleKey(keyMsg(":"))
	if m.input.Focused() {
		t.Error("row goto opened during indexing")
	}
	m.handleKey(keyMsg("$"))
	if !m.input.Focused() {
		t.Error("column goto blocked during indexing")
	}
	m.handleKey(keyMsg("/"))
	if m.searching {
		t.Error("column search opened during indexing")
	}
}
