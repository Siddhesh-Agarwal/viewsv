package ui

import (
	"fmt"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/siddhesh-agarwal/viewsv/internal/table"
)

func makeNavModel(t *testing.T, rows, cols, w, h int) *Model {
	t.Helper()
	if cols == 0 {
		return newLoadedModel(t, "", ',', false, w, h, table.DefaultLimits())
	}
	var b strings.Builder
	for c := 0; c < cols; c++ {
		if c > 0 {
			b.WriteByte(',')
		}
		fmt.Fprintf(&b, "h%d", c)
	}
	b.WriteByte('\n')
	for r := 0; r < rows; r++ {
		for c := 0; c < cols; c++ {
			if c > 0 {
				b.WriteByte(',')
			}
			b.WriteByte('x')
		}
		b.WriteByte('\n')
	}
	return newLoadedModel(t, b.String(), ',', false, w, h, table.DefaultLimits())
}

func keyMsg(s string) tea.KeyMsg {
	switch s {
	case "up":
		return tea.KeyMsg{Type: tea.KeyUp}
	case "down":
		return tea.KeyMsg{Type: tea.KeyDown}
	case "left":
		return tea.KeyMsg{Type: tea.KeyLeft}
	case "right":
		return tea.KeyMsg{Type: tea.KeyRight}
	case "pgup":
		return tea.KeyMsg{Type: tea.KeyPgUp}
	case "pgdown":
		return tea.KeyMsg{Type: tea.KeyPgDown}
	case "esc":
		return tea.KeyMsg{Type: tea.KeyEsc}
	case "enter":
		return tea.KeyMsg{Type: tea.KeyEnter}
	}
	return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)}
}

func TestMoveClamps(t *testing.T) {
	tests := []struct {
		name               string
		startRow, startCol int
		dr, dc             int
		wantRow, wantCol   int
	}{
		{"up-left at origin", 0, 0, -1, -1, 0, 0},
		{"down-right at bottom-right", 4, 3, 1, 1, 4, 3},
		{"down clamps at last row", 3, 0, 5, 0, 4, 0},
		{"left moves within row", 2, 2, 0, -1, 2, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := makeNavModel(t, 5, 4, 40, 12)
			m.moveTo(tt.startRow, tt.startCol)
			m.moveBy(tt.dr, tt.dc)
			if m.row != tt.wantRow || m.col != tt.wantCol {
				t.Errorf("cursor = (%d,%d), want (%d,%d)", m.row, m.col, tt.wantRow, tt.wantCol)
			}
		})
	}
}

func TestMoveScrollsViewport(t *testing.T) {
	m := makeNavModel(t, 20, 8, 20, 8) // 5 visible data rows, 3 visible columns
	for i := 0; i < 5; i++ {
		m.moveBy(1, 0)
	}
	if m.row != 5 || m.topRow != 1 {
		t.Errorf("after 5 downs: row=%d topRow=%d, want row=5 topRow=1", m.row, m.topRow)
	}
	for i := 0; i < 5; i++ {
		m.moveBy(-1, 0)
	}
	if m.row != 0 || m.topRow != 0 {
		t.Errorf("after 5 ups: row=%d topRow=%d, want row=0 topRow=0", m.row, m.topRow)
	}
	for i := 0; i < 3; i++ {
		m.moveBy(0, 1)
	}
	if m.col != 3 || m.leftCol != 1 {
		t.Errorf("after 3 rights: col=%d leftCol=%d, want col=3 leftCol=1", m.col, m.leftCol)
	}
	m.moveTo(19, 7)
	if m.row != 19 || m.topRow != 15 {
		t.Errorf("moveTo bottom: row=%d topRow=%d, want row=19 topRow=15", m.row, m.topRow)
	}
	if m.col != 7 || m.leftCol != 5 {
		t.Errorf("moveTo last col: col=%d leftCol=%d, want col=7 leftCol=5", m.col, m.leftCol)
	}
	m.moveTo(0, 0)
	if m.row != 0 || m.topRow != 0 || m.col != 0 || m.leftCol != 0 {
		t.Errorf("moveTo origin: row=%d topRow=%d col=%d leftCol=%d, want all 0", m.row, m.topRow, m.col, m.leftCol)
	}
}

func TestNavigationKeys(t *testing.T) {
	m := makeNavModel(t, 20, 8, 20, 8)
	steps := []struct {
		key                  string
		wantRow, wantTopRow  int
		wantCol, wantLeftCol int
	}{
		{"down", 1, 0, 0, 0},
		{"j", 2, 0, 0, 0},
		{"up", 1, 0, 0, 0},
		{"k", 0, 0, 0, 0},
		{"pgdown", 5, 5, 0, 0},
		{"pgdown", 10, 10, 0, 0},
		{"pgup", 5, 5, 0, 0},
		{"G", 19, 15, 0, 0},
		{"g", 0, 0, 0, 0},
		{"right", 0, 0, 1, 0},
		{"l", 0, 0, 2, 0},
		{"l", 0, 0, 3, 1},
		{"h", 0, 0, 2, 1},
		{"left", 0, 0, 1, 1},
		{"left", 0, 0, 0, 0},
	}
	for i, st := range steps {
		m.handleKey(keyMsg(st.key))
		if m.row != st.wantRow || m.topRow != st.wantTopRow || m.col != st.wantCol || m.leftCol != st.wantLeftCol {
			t.Fatalf("step %d key %q: row=%d topRow=%d col=%d leftCol=%d, want row=%d topRow=%d col=%d leftCol=%d",
				i, st.key, m.row, m.topRow, m.col, m.leftCol, st.wantRow, st.wantTopRow, st.wantCol, st.wantLeftCol)
		}
	}
	submitGoto(t, m, "$", "")
	if m.col != 7 || m.leftCol != 5 {
		t.Errorf("goto last column: col=%d leftCol=%d, want 7,5", m.col, m.leftCol)
	}
	m.handleKey(keyMsg("0"))
	if m.col != 0 || m.leftCol != 0 {
		t.Errorf("0: col=%d leftCol=%d, want 0,0", m.col, m.leftCol)
	}
}

func TestNavigationOnEmptyAndHeaderOnlyGrids(t *testing.T) {
	empty := makeNavModel(t, 0, 0, 40, 12)
	empty.moveBy(1, 1)
	empty.handleKey(keyMsg("pgdown"))
	empty.handleKey(keyMsg("G"))
	empty.handleKey(keyMsg("$"))
	if empty.row != 0 || empty.col != 0 || empty.topRow != 0 || empty.leftCol != 0 {
		t.Errorf("empty grid moved to row=%d col=%d top=%d left=%d", empty.row, empty.col, empty.topRow, empty.leftCol)
	}

	headerOnly := makeNavModel(t, 0, 3, 40, 12)
	headerOnly.moveBy(1, 0)
	if headerOnly.row != 0 || headerOnly.col != 0 || headerOnly.leftCol != 0 {
		t.Errorf("header-only grid moved to row=%d col=%d left=%d", headerOnly.row, headerOnly.col, headerOnly.leftCol)
	}
}

func TestPageKeysOnSmallGrid(t *testing.T) {
	m := makeNavModel(t, 3, 2, 40, 8)
	m.handleKey(keyMsg("pgdown"))
	if m.row != 2 || m.topRow != 0 {
		t.Errorf("pgdown on 3 rows: row=%d topRow=%d, want row=2 topRow=0", m.row, m.topRow)
	}
	m.handleKey(keyMsg("pgup"))
	if m.row != 0 || m.topRow != 0 {
		t.Errorf("pgup on 3 rows: row=%d topRow=%d, want 0,0", m.row, m.topRow)
	}
}

func TestSyncViewportAfterResize(t *testing.T) {
	m := makeNavModel(t, 20, 8, 40, 12)
	m.moveTo(15, 6)
	if m.row != 15 || m.col != 6 || m.leftCol != 0 {
		t.Fatalf("setup: row=%d topRow=%d col=%d leftCol=%d", m.row, m.topRow, m.col, m.leftCol)
	}

	m.termW, m.termH = 14, 6
	m.syncViewport()
	if m.row != 15 || m.topRow != 13 || m.col != 6 || m.leftCol != 5 {
		t.Errorf("after shrink: row=%d topRow=%d col=%d leftCol=%d, want 15,13,6,5", m.row, m.topRow, m.col, m.leftCol)
	}

	m.termW, m.termH = 80, 24
	m.syncViewport()
	if m.row != 15 || m.topRow != 0 || m.col != 6 {
		t.Errorf("after grow: row=%d topRow=%d col=%d, want row=15 topRow=0 col=6", m.row, m.topRow, m.col)
	}
}
