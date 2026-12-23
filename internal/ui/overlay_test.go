package ui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/siddhesh-agarwal/viewsv/internal/table"
	"github.com/siddhesh-agarwal/viewsv/internal/text"
)

func TestCellPopupShowsFullValueAndScrolls(t *testing.T) {
	longVal := "start-" + strings.Repeat("middle ", 20) + "ENDMARK"
	g, err := table.ParseCSV([]byte("a,b\nx,\""+longVal+"\"\n"), ',', false)
	if err != nil {
		t.Fatal(err)
	}
	m := makeSearchModel(t, g, 30, 8)
	m.moveTo(0, 1)

	m.handleKey(keyMsg("enter"))
	if !m.showCell {
		t.Fatal("enter did not open cell popup")
	}
	out := m.View()
	lines := assertScreen(t, out, 30, 8)
	plain := ansi.Strip(strings.Join(lines, "\n"))
	if !strings.Contains(plain, "start-") {
		t.Errorf("popup does not show the start of the value:\n%s", plain)
	}
	if strings.Contains(plain, "ENDMARK") {
		t.Errorf("popup unexpectedly shows the end before scrolling:\n%s", plain)
	}
	if !strings.Contains(plain, "Row 1, Col 2") {
		t.Errorf("popup missing title:\n%s", plain)
	}
	if !strings.Contains(plain, "1-2/7") || !strings.Contains(plain, "Enter/Esc close") {
		t.Errorf("popup missing scroll footer:\n%s", plain)
	}

	// j scrolls the popup, not the table cursor.
	m.handleKey(keyMsg("j"))
	if m.row != 0 || m.col != 1 {
		t.Errorf("popup scroll moved table cursor to (%d,%d)", m.row, m.col)
	}
	if m.cellScroll != 1 {
		t.Errorf("cellScroll = %d, want 1", m.cellScroll)
	}
	m.handleKey(keyMsg("G"))
	if m.cellScroll != m.popupMaxScroll() {
		t.Errorf("G set cellScroll = %d, want %d", m.cellScroll, m.popupMaxScroll())
	}
	plain = ansi.Strip(m.View())
	if !strings.Contains(plain, "ENDMARK") || !strings.Contains(plain, "6-7/7") {
		t.Errorf("end of value not visible after G:\n%s", plain)
	}
	m.handleKey(keyMsg("g"))
	if m.cellScroll != 0 {
		t.Errorf("g set cellScroll = %d, want 0", m.cellScroll)
	}
	m.handleKey(keyMsg("pgdown"))
	if m.cellScroll == 0 {
		t.Errorf("pgdown did not scroll the popup")
	}
	m.handleKey(keyMsg("pgup"))
	m.handleKey(keyMsg("pgup"))
	if m.cellScroll != 0 {
		t.Errorf("pgup did not scroll back to top, got %d", m.cellScroll)
	}

	// Enter closes; reopening then Esc closes.
	m.handleKey(keyMsg("enter"))
	if m.showCell {
		t.Error("enter did not close popup")
	}
	m.handleKey(keyMsg("enter"))
	m.handleKey(keyMsg("esc"))
	if m.showCell {
		t.Error("esc did not close popup")
	}
	if m.showHelp {
		t.Error("help should not be open")
	}
}

func TestCellPopupOnEmptyAndHeaderOnlyGrids(t *testing.T) {
	empty := newLoadedModel(t, "", ',', false, 40, 10, table.DefaultLimits())
	empty.handleKey(keyMsg("enter"))
	if empty.showCell {
		t.Error("popup opened on empty file")
	}
	headerOnly := newLoadedModel(t, "a,b\n", ',', false, 40, 10, table.DefaultLimits())
	headerOnly.handleKey(keyMsg("enter"))
	if headerOnly.showCell {
		t.Error("popup opened with no data rows")
	}
}

func TestCellPopupSizesAndResize(t *testing.T) {
	longVal := strings.Repeat("word ", 200)
	g, err := table.ParseCSV([]byte("a,b\nx,\""+longVal+"\"\n"), ',', false)
	if err != nil {
		t.Fatal(err)
	}
	sizes := [][2]int{{20, 5}, {20, 6}, {20, 7}, {20, 24}, {30, 8}, {60, 12}, {100, 30}}
	for _, sz := range sizes {
		m := makeSearchModel(t, g, sz[0], sz[1])
		m.moveTo(0, 1)
		m.handleKey(keyMsg("enter"))
		if !m.showCell {
			t.Fatalf("%dx%d: popup did not open", sz[0], sz[1])
		}
		assertScreen(t, m.View(), sz[0], sz[1])
		m.handleKey(keyMsg("G"))
		if m.cellScroll != m.popupMaxScroll() {
			t.Errorf("%dx%d: G scroll = %d, want %d", sz[0], sz[1], m.cellScroll, m.popupMaxScroll())
		}
		assertScreen(t, m.View(), sz[0], sz[1])
	}

	// Shrinking while scrolled clamps the scroll offset.
	m := makeSearchModel(t, g, 60, 12)
	m.moveTo(0, 1)
	m.handleKey(keyMsg("enter"))
	m.handleKey(keyMsg("G"))
	before := m.cellScroll
	m.Update(tea.WindowSizeMsg{Width: 30, Height: 8})
	if m.cellScroll > m.popupMaxScroll() {
		t.Errorf("resize did not clamp cellScroll: %d > %d (was %d)", m.cellScroll, m.popupMaxScroll(), before)
	}
	assertScreen(t, m.View(), 30, 8)
}

func TestHelpOverlay(t *testing.T) {
	m := newLoadedModel(t, "a,b\n1,2\n3,4\n", ',', false, 60, 26, table.DefaultLimits())
	m.handleKey(keyMsg("?"))
	if !m.showHelp {
		t.Fatal("? did not open help")
	}
	plain := ansi.Strip(m.View())
	for _, want := range []string{"viewsv", "move up / down", "search all cells", "$/", "Ctrl+R", "toggle regex search", ":N", "$M", "yy", "copy cell / row", "quit", "close"} {
		if !strings.Contains(plain, want) {
			t.Errorf("help missing %q:\n%s", want, plain)
		}
	}

	// Keys that normally navigate are ignored while help is open.
	m.handleKey(keyMsg("j"))
	m.handleKey(keyMsg("$"))
	if m.row != 0 || m.col != 0 || !m.showHelp {
		t.Errorf("help let navigation through: row=%d col=%d help=%v", m.row, m.col, m.showHelp)
	}

	// q quits even with help open.
	if cmd := m.handleKey(keyMsg("q")); cmd == nil {
		t.Error("q did not return quit command")
	} else if _, ok := cmd().(tea.QuitMsg); !ok {
		t.Errorf("q returned %T, want tea.QuitMsg", cmd())
	}

	// ? closes help.
	m.handleKey(keyMsg("?"))
	if m.showHelp {
		t.Error("? did not close help")
	}
	// Esc closes help.
	m.handleKey(keyMsg("?"))
	m.handleKey(keyMsg("esc"))
	if m.showHelp {
		t.Error("esc did not close help")
	}
	if m.query != "" {
		t.Errorf("esc while help open affected search: query=%q", m.query)
	}
}

func TestHelpEntriesAlignDescriptions(t *testing.T) {
	expected := []struct{ key, desc string }{
		{"↑/k ↓/j", "move up / down"},
		{"←/h →/l", "move left / right"},
		{"PgUp PgDn", "page up / down"},
		{"g / G", "first / last row"},
		{":N / :N$M", "go to row N / row N col M"},
		{"0 / $M", "first col / goto col M (empty=last)"},
		{":export <path>", "export selection or all rows"},
		{"Enter", "full cell value"},
		{"p", "toggle pretty/raw JSON in cell popup"},
		{"y / yy", "copy cell / row"},
		{"v", "select cells (y copies as TSV)"},
		{"Y", "copy column"},
		{"/ / $/", "search all cells / column"},
		{"Ctrl+R", "toggle regex search"},
		{"n / N", "next / previous match"},
		{"Esc", "clear search / close overlay"},
		{"i", "file info and schema"},
		{"?", "help"},
		{"q / Ctrl+C", "quit"},
	}
	lines := helpBodyLines(maxHelpWidth)
	if len(lines) != len(expected) {
		t.Fatalf("got %d help lines at width %d, want %d", len(lines), maxHelpWidth, len(expected))
	}
	maxKeyW := 0
	for _, e := range expected {
		if w := text.DisplayWidth(e.key); w > maxKeyW {
			maxKeyW = w
		}
	}
	wantCol := maxKeyW + 2
	for i, e := range expected {
		line := lines[i]
		if !strings.HasPrefix(line, e.key) || !strings.HasSuffix(line, e.desc) {
			t.Errorf("line %d = %q, want key %q and description %q", i, line, e.key, e.desc)
			continue
		}
		prefix := strings.TrimSuffix(line, e.desc)
		if col := text.DisplayWidth(prefix); col != wantCol {
			t.Errorf("line %d description starts at column %d, want %d: %q", i, col, wantCol, line)
		}
	}
}

func TestHelpDescriptionsWrapWithHangingIndent(t *testing.T) {
	const width = 40
	lines := helpBodyLines(width)
	descCol := -1
	for _, line := range lines {
		if strings.HasSuffix(line, "move up / down") {
			descCol = text.DisplayWidth(strings.TrimSuffix(line, "move up / down"))
		}
		if w := text.DisplayWidth(line); w > width {
			t.Errorf("help line width %d exceeds %d: %q", w, width, line)
		}
	}
	if descCol < 0 {
		t.Fatalf("help body missing first entry: %q", lines)
	}
	foundFirst, foundContinuation := false, false
	for i, line := range lines {
		if !strings.HasPrefix(line, "p ") || !strings.HasSuffix(strings.TrimRight(line, " "), "toggle pretty/raw JSON") {
			continue
		}
		foundFirst = true
		if i+1 >= len(lines) {
			t.Errorf("wrapped description missing continuation line: %q", lines)
			break
		}
		next := lines[i+1]
		if strings.HasPrefix(next, strings.Repeat(" ", descCol)) && strings.HasSuffix(next, "in cell popup") {
			foundContinuation = true
		} else {
			t.Errorf("continuation line = %q, want %d-space indent and remaining words", next, descCol)
		}
	}
	if !foundFirst {
		t.Errorf("wrapped description first line not found: %q", lines)
	}
	if !foundContinuation {
		t.Errorf("wrapped description continuation not found: %q", lines)
	}
}

func TestHelpStacksOnNarrowWidth(t *testing.T) {
	const width = 14
	lines := helpBodyLines(width)
	for _, line := range lines {
		if w := text.DisplayWidth(line); w > width {
			t.Errorf("help line width %d exceeds %d: %q", w, width, line)
		}
	}
	for _, word := range []string{"selection", "schema", "pretty/raw"} {
		found := false
		for _, line := range lines {
			if strings.Contains(" "+line+" ", " "+word+" ") {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("word %q was split across lines: %q", word, lines)
		}
	}
}

func TestHelpScrollsOnSmallTerminal(t *testing.T) {
	m := newLoadedModel(t, "a,b\n1,2\n", ',', false, 60, 12, table.DefaultLimits())
	m.handleKey(keyMsg("?"))
	if !m.showHelp {
		t.Fatal("help did not open")
	}
	plain := ansi.Strip(m.View())
	if !strings.Contains(plain, "viewsv — keys (1-6/19)") {
		t.Errorf("help title missing scroll position:\n%s", plain)
	}
	if strings.Contains(plain, "quit") {
		t.Errorf("bottom help entries unexpectedly visible:\n%s", plain)
	}
	if !strings.Contains(plain, "↑/↓") || !strings.Contains(plain, "Esc close") {
		t.Errorf("help footer missing scroll hint:\n%s", plain)
	}

	m.handleKey(keyMsg("j"))
	if m.helpScroll != 1 || m.row != 0 || m.col != 0 {
		t.Errorf("j scrolling help: scroll=%d row=%d col=%d", m.helpScroll, m.row, m.col)
	}
	m.handleKey(keyMsg("G"))
	if m.helpScroll != m.helpMaxScroll() {
		t.Errorf("G helpScroll = %d, want %d", m.helpScroll, m.helpMaxScroll())
	}
	plain = ansi.Strip(m.View())
	if !strings.Contains(plain, "quit") || !strings.Contains(plain, "14-19/19") {
		t.Errorf("scrolled help should show last entries:\n%s", plain)
	}
	m.handleKey(keyMsg("g"))
	if m.helpScroll != 0 {
		t.Errorf("g helpScroll = %d, want 0", m.helpScroll)
	}

	// Growing the terminal so everything fits clamps the scroll and hides
	// the scroll indicator.
	m.handleKey(keyMsg("G"))
	m.Update(tea.WindowSizeMsg{Width: 60, Height: 30})
	if m.helpScroll != 0 {
		t.Errorf("resize left helpScroll at %d, want 0", m.helpScroll)
	}
	plain = ansi.Strip(m.View())
	if !strings.Contains(plain, "viewsv — keys") || strings.Contains(plain, "/19)") {
		t.Errorf("full help title should not show scroll position:\n%s", plain)
	}
	if !strings.Contains(plain, "quit") {
		t.Errorf("full help missing last entry:\n%s", plain)
	}
	m.handleKey(keyMsg("esc"))
	if m.showHelp {
		t.Error("esc did not close help")
	}
}

func TestHelpOverlaySizes(t *testing.T) {
	m := newLoadedModel(t, "a,b\n1,2\n", ',', false, 60, 20, table.DefaultLimits())
	m.handleKey(keyMsg("?"))
	sizes := [][2]int{{20, 5}, {20, 6}, {20, 7}, {20, 12}, {20, 24}, {40, 10}, {80, 24}, {120, 40}}
	for _, sz := range sizes {
		m.termW, m.termH = sz[0], sz[1]
		assertScreen(t, m.View(), sz[0], sz[1])
	}
}

func TestHelpKeepsSearchState(t *testing.T) {
	m := newLoadedModel(t, "a,b\nfoo,bar\n", ',', false, 60, 12, table.DefaultLimits())
	cmd := runSearch(t, m, "foo")
	m.Update(cmd())
	if m.hits == nil || m.hits.Count() != 1 {
		t.Fatalf("setup hits = %v", m.hits)
	}
	m.handleKey(keyMsg("?"))
	if !m.showHelp {
		t.Fatal("help did not open over search")
	}
	m.handleKey(keyMsg("esc"))
	if m.showHelp {
		t.Error("help still open")
	}
	if m.query != "foo" || m.hits == nil || m.hits.Count() != 1 {
		t.Errorf("closing help cleared search: query=%q hits=%v", m.query, m.hits)
	}
	if !strings.Contains(m.statusText(), "1 match") || strings.Contains(m.statusText(), "1 matches") {
		t.Errorf("status = %q, want singular match label", m.statusText())
	}
}

func TestQuitWhilePopupOpen(t *testing.T) {
	m := newLoadedModel(t, "a,b\n1,2\n", ',', false, 40, 10, table.DefaultLimits())
	m.handleKey(keyMsg("enter"))
	if !m.showCell {
		t.Fatal("popup did not open")
	}
	cmd := m.handleKey(keyMsg("q"))
	if cmd == nil {
		t.Fatal("q did not return quit command")
	}
	if _, ok := cmd().(tea.QuitMsg); !ok {
		t.Errorf("q returned %T, want tea.QuitMsg", cmd())
	}
}
