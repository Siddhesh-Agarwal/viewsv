package ui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/siddhesh-agarwal/viewsv/internal/table"
)

func TestSelectionCopyTSV(t *testing.T) {
	m := newLoadedModel(t, "a,b,c\n1,\"x\ty\",3\n4,5,\"6\n7\"\n", ',', false, 60, 12, table.DefaultLimits())
	m.moveTo(0, 0)
	m.handleKey(keyMsg("v"))
	if !m.selecting {
		t.Fatal("v did not start selection")
	}
	m.handleKey(keyMsg("right"))
	m.handleKey(keyMsg("down"))
	r0, r1, c0, c1, ok := m.selectionRect()
	if !ok || r0 != 0 || r1 != 1 || c0 != 0 || c1 != 1 {
		t.Fatalf("selectionRect = (%d,%d,%d,%d,%v), want (0,1,0,1,true)", r0, r1, c0, c1, ok)
	}

	var got string
	m.writeClipboard = func(s string) error {
		got = s
		return nil
	}
	cmd := m.handleKey(keyMsg("y"))
	if cmd == nil {
		t.Fatal("y with selection returned no command")
	}
	if m.selecting {
		t.Error("y did not leave selection mode")
	}
	if got != "" {
		t.Fatal("selection copy wrote synchronously on the UI goroutine")
	}
	m.Update(cmd())
	if want := "1\t\"x\ty\"\n4\t5\n"; got != want {
		t.Errorf("copied %q, want %q", got, want)
	}
	if !strings.Contains(m.statusText(), "copied 2×2") {
		t.Errorf("status = %q, want copied 2×2", m.statusText())
	}
}

func TestSelectionCopyUsesStoreWhenBlocksEvicted(t *testing.T) {
	lim := table.DefaultLimits()
	lim.BlockMaxRows = 2
	lim.ScanBatchRows = 8
	m := newLoadedModel(t, "r\n0\n1\n2\n3\n4\n", ',', false, 60, 12, lim)
	m.moveTo(0, 0)
	m.handleKey(keyMsg("v"))
	for i := 0; i < 4; i++ {
		m.handleKey(keyMsg("down"))
	}
	r0, r1, c0, c1, ok := m.selectionRect()
	if !ok || r0 != 0 || r1 != 4 || c0 != 0 || c1 != 0 {
		t.Fatalf("selectionRect = (%d,%d,%d,%d,%v), want rows 0-4", r0, r1, c0, c1, ok)
	}
	m.cache.Clear()

	var got string
	m.writeClipboard = func(s string) error {
		got = s
		return nil
	}
	cmd := m.handleKey(keyMsg("y"))
	if cmd == nil {
		t.Fatal("y with selection returned no command")
	}
	m.Update(cmd())
	if want := "0\n1\n2\n3\n4\n"; got != want {
		t.Errorf("copied %q, want %q", got, want)
	}
}

func TestSelectionKeysAndCancelRules(t *testing.T) {
	m := makeNavModel(t, 5, 3, 40, 12)
	m.moveTo(2, 1)
	m.handleKey(keyMsg("v"))
	if !m.selecting {
		t.Fatal("v did not start selection")
	}
	m.handleKey(keyMsg("down"))
	if _, r1, _, _, _ := m.selectionRect(); r1 != 3 {
		t.Errorf("down did not extend selection: r1=%d, want 3", r1)
	}
	m.handleKey(keyMsg("v"))
	if m.selecting {
		t.Error("second v did not cancel selection")
	}

	// Esc cancels selection before clearing the active search.
	m.query = "x"
	m.handleKey(keyMsg("v"))
	m.handleKey(keyMsg("down"))
	m.handleKey(keyMsg("esc"))
	if m.selecting {
		t.Error("esc did not cancel selection")
	}
	if m.query != "x" {
		t.Errorf("first esc cleared search query %q, want preserved", m.query)
	}
	m.handleKey(keyMsg("esc"))
	if m.query != "" {
		t.Errorf("second esc query = %q, want cleared", m.query)
	}

	// : keeps the selection for commands, while a goto submission cancels it.
	m.moveTo(0, 0)
	m.handleKey(keyMsg("v"))
	m.handleKey(keyMsg("right"))
	m.handleKey(keyMsg(":"))
	if !m.gotoing || !m.selecting {
		t.Fatalf(": prompt gotoing=%v selecting=%v, want both true", m.gotoing, m.selecting)
	}
	m.handleKey(keyMsg("3"))
	m.handleKey(keyMsg("enter"))
	if m.selecting {
		t.Error("goto submission did not cancel selection")
	}
	if m.row != 2 {
		t.Errorf("goto row = %d, want 2", m.row)
	}

	cancelKeys := []string{"?", "enter", "/", "Y"}
	for _, key := range cancelKeys {
		m := makeNavModel(t, 5, 3, 40, 12)
		m.moveTo(0, 0)
		m.handleKey(keyMsg("v"))
		m.handleKey(keyMsg("right"))
		m.handleKey(keyMsg(key))
		if m.selecting {
			t.Errorf("%q did not cancel selection", key)
		}
	}

	// $ extends selection to the last column while selecting.
	m = makeNavModel(t, 5, 3, 40, 12)
	m.moveTo(1, 0)
	m.handleKey(keyMsg("v"))
	m.handleKey(keyMsg("right"))
	m.handleKey(keyMsg("$"))
	if !m.selecting || m.col != 2 {
		t.Fatalf("$ while selecting: selecting=%v col=%d, want true/2", m.selecting, m.col)
	}
	if _, _, c0, c1, ok := m.selectionRect(); !ok || c0 != 0 || c1 != 2 {
		t.Errorf("$ selection cols = (%d,%d,%v), want (0,2,true)", c0, c1, ok)
	}

	// Without selection, $ still opens the goto-column prompt.
	m = makeNavModel(t, 5, 3, 40, 12)
	m.handleKey(keyMsg("$"))
	if !m.gotoing || m.input.Prompt != "$" {
		t.Errorf("$ without selection: gotoing=%v prompt=%q, want true/$", m.gotoing, m.input.Prompt)
	}
	m.handleKey(keyMsg("esc"))
}

func TestCopyColumnWithHeaderAndIndexingGuard(t *testing.T) {
	m := newLoadedModel(t, "a,b\n1,2\n3,4\n", ',', false, 60, 12, table.DefaultLimits())
	m.moveTo(0, 1)
	var got string
	m.writeClipboard = func(s string) error {
		got = s
		return nil
	}
	cmd := m.handleKey(keyMsg("Y"))
	if cmd == nil {
		t.Fatal("Y returned no copy command")
	}
	if got != "" {
		t.Fatal("Y copied synchronously on the UI goroutine")
	}
	m.Update(cmd())
	if want := "b\n2\n4\n"; got != want {
		t.Errorf("copied column %q, want %q", got, want)
	}
	if !strings.Contains(m.statusText(), "copied column") {
		t.Errorf("status = %q, want copied column", m.statusText())
	}

	m.meta.Indexing = true
	if cmd := m.handleKey(keyMsg("Y")); cmd != nil {
		t.Error("Y while indexing returned a copy command")
	}
	if !strings.Contains(m.statusText(), "still indexing") {
		t.Errorf("status = %q, want still indexing notice", m.statusText())
	}
}

func TestSelectionStatusAndHighlight(t *testing.T) {
	m := makeNavModel(t, 5, 3, 40, 12)
	m.moveTo(0, 0)
	m.handleKey(keyMsg("v"))
	m.moveTo(1, 2)
	if !strings.Contains(m.statusText(), "sel 2×3") {
		t.Errorf("status = %q, want sel 2×3", m.statusText())
	}
	viewSel := m.View()
	m.clearSelection()
	viewNoSel := m.View()
	if viewSel == viewNoSel {
		t.Error("selection did not change rendered styling")
	}
	selLines := strings.Split(ansi.Strip(viewSel), "\n")
	plainLines := strings.Split(ansi.Strip(viewNoSel), "\n")
	if len(selLines) > 0 && len(plainLines) > 0 {
		if strings.Join(selLines[:len(selLines)-1], "\n") != strings.Join(plainLines[:len(plainLines)-1], "\n") {
			t.Error("selection changed rendered plain table text")
		}
	}
}

func TestSelectionClampsOnRescan(t *testing.T) {
	m := makeNavModel(t, 5, 3, 40, 12)
	m.moveTo(3, 2)
	m.handleKey(keyMsg("v"))
	m.moveTo(4, 2)
	m.applyScan(table.ScanResult{Snapshot: table.Snapshot{
		Header: []string{"h0", "h1", "h2"},
		Cols:   3,
		Widths: []int{1, 1, 1},
		Rows:   2,
	}})
	_, r1, _, _, ok := m.selectionRect()
	if ok && r1 > 1 {
		t.Errorf("selection not clamped after rescan: r1=%d", r1)
	}
	m.applyScan(table.ScanResult{Snapshot: table.Snapshot{}})
	if m.selecting {
		t.Error("selection not cleared when rows/cols became zero")
	}
}
