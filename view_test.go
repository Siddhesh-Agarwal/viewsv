package main

import (
	"bytes"
	"encoding/csv"
	"errors"
	"fmt"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

func viewModelFromCSV(t *testing.T, csv string, w, h int) *Model {
	t.Helper()
	g, err := parseCSV([]byte(csv), ',', false)
	if err != nil {
		t.Fatalf("parseCSV: %v", err)
	}
	return makeSearchModel(g, w, h)
}

func assertScreen(t *testing.T, out string, w, h int) []string {
	t.Helper()
	lines := strings.Split(out, "\n")
	if len(lines) != h {
		t.Errorf("view has %d lines, want %d", len(lines), h)
	}
	for i, line := range lines {
		if lw := lipgloss.Width(line); lw != w {
			t.Errorf("line %d width = %d, want %d: %q", i, lw, w, ansi.Strip(line))
		}
	}
	return lines
}

func TestColumnWidths(t *testing.T) {
	g, err := parseCSV([]byte("name,note,wide,\nAlice,"+strings.Repeat("x", 100)+",東京,\n"), ',', false)
	if err != nil {
		t.Fatal(err)
	}
	got := columnWidths(g, maxColWidth)
	want := []int{5, maxColWidth, 4, 1}
	if len(got) != len(want) {
		t.Fatalf("columnWidths = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("width[%d] = %d, want %d", i, got[i], want[i])
		}
	}

	// Escaped control characters count toward display width.
	g2, err := parseCSV([]byte("a,b\n\x1b,x\n"), ',', false)
	if err != nil {
		t.Fatal(err)
	}
	got2 := columnWidths(g2, maxColWidth)
	if got2[0] != 2 { // "^[" is two cells
		t.Errorf("escaped control width = %d, want 2", got2[0])
	}
}

func TestTableViewInvariantsAndEscaping(t *testing.T) {
	long := strings.Repeat("abcdefghij", 8)
	csv := "name,note,big\n" +
		"Alice,\"hello, world\"," + long + "\n" +
		"Bob,東京,\"line1\nline2\"\n" +
		"Carol,ctrl\x01esc\x1b,ok\n"
	m := viewModelFromCSV(t, csv, 100, 10)

	out := m.View()
	lines := assertScreen(t, out, 100, 10)
	plain := ansi.Strip(out)

	if strings.Contains(plain, "\x1b") || strings.Contains(plain, "\x01") {
		t.Errorf("raw control characters leaked into output")
	}
	for _, want := range []string{
		"name", "note", "big",
		"Alice", "hello, world",
		"東京",
		`line1\nline2`,
		"ctrl^Aesc^[",
		"…",
		"t.csv", "row 1/3", "col 1/3",
	} {
		if !strings.Contains(plain, want) {
			t.Errorf("view missing %q:\n%s", want, ansi.Strip(strings.Join(lines, "\n")))
		}
	}
	if len(lines) != 10 {
		t.Fatalf("line count = %d", len(lines))
	}

	// Header stays on the first line after scrolling to the bottom.
	m.moveTo(2, 2)
	scrolled := ansi.Strip(m.View())
	firstLine := strings.Split(scrolled, "\n")[0]
	if !strings.Contains(firstLine, "name") || !strings.Contains(firstLine, "big") {
		t.Errorf("header not sticky after scroll: %q", firstLine)
	}
	plainBottom := ansi.Strip(m.View())
	if !strings.Contains(plainBottom, "row 3/3") || !strings.Contains(plainBottom, "col 3/3") {
		t.Errorf("status missing bottom position: %q", plainBottom)
	}
}

func TestViewRendersOnlyVisibleWindow(t *testing.T) {
	var b strings.Builder
	b.WriteString("col1,col2,col3,col4,col5,col6,col7,col8,col9,col10\n")
	for r := 1; r <= 100; r++ {
		for c := 1; c <= 10; c++ {
			if c > 1 {
				b.WriteByte(',')
			}
			fmt.Fprintf(&b, "r%dc%d", r, c)
		}
		b.WriteByte('\n')
	}
	m := viewModelFromCSV(t, b.String(), 40, 8)

	plain := ansi.Strip(m.View())
	if !strings.Contains(plain, "r1c1") || !strings.Contains(plain, "col1") {
		t.Fatalf("expected first row and column visible:\n%s", plain)
	}
	if strings.Contains(plain, "r100c10") || strings.Contains(plain, "col10") {
		t.Errorf("top view rendered offscreen rows/columns:\n%s", plain)
	}
	lines := assertScreen(t, m.View(), 40, 8)
	if strings.Contains(plain, "r6c1") {
		t.Errorf("row 6 should be offscreen:\n%s", plain)
	}
	if strings.Contains(plain, "col4") {
		t.Errorf("col4 should be offscreen horizontally:\n%s", plain)
	}

	m.moveTo(99, 9)
	out := m.View()
	lines = assertScreen(t, out, 40, 8)
	plain = ansi.Strip(strings.Join(lines, "\n"))
	if !strings.Contains(plain, "r100c10") {
		t.Errorf("bottom-right cell not visible:\n%s", plain)
	}
	if !strings.Contains(ansi.Strip(lines[0]), "col10") {
		t.Errorf("header does not follow horizontal scroll: %q", ansi.Strip(lines[0]))
	}
	if !strings.Contains(plain, "row 100/100") {
		t.Errorf("status does not show bottom row: %q", plain)
	}
}

func TestEmptyAndHeaderOnlyViews(t *testing.T) {
	empty := viewModelFromCSV(t, "", 50, 8)
	out := empty.View()
	lines := assertScreen(t, out, 50, 8)
	plain := ansi.Strip(out)
	if !strings.Contains(plain, "(empty file)") {
		t.Errorf("empty view missing message:\n%s", plain)
	}
	if !strings.Contains(ansi.Strip(lines[len(lines)-1]), "0 rows") {
		t.Errorf("empty status = %q", ansi.Strip(lines[len(lines)-1]))
	}

	headerOnly := viewModelFromCSV(t, "a,b\n", 50, 8)
	out = headerOnly.View()
	lines = assertScreen(t, out, 50, 8)
	plain = ansi.Strip(out)
	if !strings.Contains(plain, "(no data rows)") || !strings.Contains(plain, "0 rows") {
		t.Errorf("header-only view:\n%s", plain)
	}

	noHeader := viewModelFromCSV(t, "1,2\n3,4\n", 50, 8)
	noHeader.grid.HasHeader = false
	noHeader.grid.Header = columnLabels(noHeader.grid.Cols)
	plain = ansi.Strip(noHeader.View())
	if !strings.Contains(ansi.Strip(strings.Split(plain, "\n")[0]), "A") ||
		!strings.Contains(ansi.Strip(strings.Split(plain, "\n")[0]), "B") {
		t.Errorf("no-header view should show generated labels:\n%s", plain)
	}
}

func TestLoadingAndErrorViews(t *testing.T) {
	loading := newModel("", "data.csv", ',', false)
	loading.termW, loading.termH = 40, 10
	out := loading.View()
	assertScreen(t, out, 40, 10)
	if !strings.Contains(ansi.Strip(out), "Loading data.csv") {
		t.Errorf("loading view = %q", ansi.Strip(out))
	}

	m := makeSearchModel(&Grid{Header: []string{}, Rows: [][]string{}, Cols: 0}, 40, 10)
	m.loadErr = errors.New("open missing.csv: no such file or directory")
	out = m.View()
	assertScreen(t, out, 40, 10)
	plain := ansi.Strip(out)
	flat := strings.Join(strings.Fields(plain), " ")
	for _, want := range []string{"Error", "open missing.csv: no such file or directory", "Press q to quit"} {
		if !strings.Contains(flat, want) {
			t.Errorf("error view missing %q:\n%s", want, plain)
		}
	}
}

func TestSmallAndNarrowTerminals(t *testing.T) {
	m := viewModelFromCSV(t, "name,note\nAlice,"+strings.Repeat("x", 100)+"\n", 10, 4)
	out := m.View()
	if strings.Contains(out, "\n") {
		t.Errorf("too-small terminal should render a single line, got %q", out)
	}
	if lipgloss.Width(out) > 10 {
		t.Errorf("too-small message width = %d, want <= 10", lipgloss.Width(out))
	}

	m.termW, m.termH = 20, 5
	out = m.View()
	lines := assertScreen(t, out, 20, 5)
	if len(lines) != 5 {
		t.Fatalf("line count = %d", len(lines))
	}

	m.termW, m.termH = 20, 6
	m.syncViewport()
	assertScreen(t, m.View(), 20, 6)
}

func TestViewInvariantsAcrossSizesPositionsAndOverlays(t *testing.T) {
	var buf bytes.Buffer
	cw := csv.NewWriter(&buf)
	cw.Write([]string{"c1", "c2", "c3", "c4", "c5", "c6", "c7", "c8", "c9", "c10", "c11", "c12"})
	for r := 1; r <= 120; r++ {
		cells := make([]string, 12)
		for c := range cells {
			cells[c] = fmt.Sprintf("r%dc%d", r, c+1)
		}
		cells[0] = "東京" + strings.Repeat("あ", 30)
		cells[1] = "\x1b[31mred\x07"
		if r == 60 {
			cells[2] = "line1\nline2 " + strings.Repeat("x", 60)
		}
		if r%17 == 0 {
			cells[11] = ""
		}
		cw.Write(cells)
	}
	cw.Flush()
	if err := cw.Error(); err != nil {
		t.Fatal(err)
	}
	g, err := parseCSV(buf.Bytes(), ',', false)
	if err != nil {
		t.Fatal(err)
	}

	sizes := [][2]int{{20, 5}, {20, 6}, {20, 7}, {20, 24}, {21, 9}, {33, 10}, {41, 13}, {60, 20}, {100, 30}, {160, 50}}
	positions := [][2]int{{0, 0}, {59, 2}, {60, 2}, {119, 11}, {60, 11}, {119, 0}, {0, 11}}
	for _, sz := range sizes {
		m := makeSearchModel(g, sz[0], sz[1])
		for _, p := range positions {
			m.moveTo(p[0], p[1])
			assertScreen(t, m.View(), sz[0], sz[1])
		}
		m.moveTo(59, 2)
		m.handleKey(keyMsg("enter"))
		if !m.showCell {
			t.Fatalf("%dx%d: popup did not open", sz[0], sz[1])
		}
		assertScreen(t, m.View(), sz[0], sz[1])
		m.handleKey(keyMsg("esc"))
		m.handleKey(keyMsg("?"))
		if !m.showHelp {
			t.Fatalf("%dx%d: help did not open", sz[0], sz[1])
		}
		assertScreen(t, m.View(), sz[0], sz[1])
		m.handleKey(keyMsg("esc"))

		cmd := runSearch(t, m, "r60c")
		if cmd != nil {
			m.Update(cmd())
		}
		assertScreen(t, m.View(), sz[0], sz[1])
		m.handleKey(keyMsg("esc"))
	}
}

func TestWindowSizeMsgUpdatesViewport(t *testing.T) {
	m := viewModelFromCSV(t, "a,b,c,d,e,f\n1,2,3,4,5,6\n7,8,9,10,11,12\n", 80, 24)
	m.moveTo(1, 5)
	m.Update(tea.WindowSizeMsg{Width: 20, Height: 6})
	if m.termW != 20 || m.termH != 6 {
		t.Fatalf("size = %dx%d, want 20x6", m.termW, m.termH)
	}
	if m.row != 1 || m.col != 5 {
		t.Errorf("cursor changed on resize: (%d,%d)", m.row, m.col)
	}
	lines := assertScreen(t, m.View(), 20, 6)
	plain := ansi.Strip(strings.Join(lines, "\n"))
	if !strings.Contains(plain, "row 2/2") || !strings.Contains(plain, "f") || !strings.Contains(plain, "12") {
		t.Errorf("cursor cell not kept visible after shrink: %q", plain)
	}
}
