package main

import (
	"fmt"
	"io"
	"os"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
)

type loadedMsg struct {
	grid   *Grid
	widths []int
	err    error
}

type searchedMsg struct {
	seq   int
	query string
	hits  []Pos
}

// searchCmd scans the grid off the UI goroutine.
func searchCmd(seq int, g *Grid, query string) tea.Cmd {
	return func() (msg tea.Msg) {
		defer func() {
			if r := recover(); r != nil {
				msg = searchedMsg{seq: seq, query: query}
			}
		}()
		return searchedMsg{seq: seq, query: query, hits: searchGrid(g, query)}
	}
}

// Model is the Bubble Tea model for the viewer.
type Model struct {
	// Input source.
	file      string // path to read; empty means stdin
	filename  string // display name
	delimiter rune   // delimiter override; 0 means auto
	noHeader  bool

	// Loaded data.
	grid    *Grid
	widths  []int
	loaded  bool
	loadErr error

	// Terminal size.
	termW, termH int

	// Viewport.
	row, col int // cursor position in data rows/columns
	topRow   int
	leftCol  int

	// Search.
	input         textinput.Model
	searching     bool // user is typing a query
	query         string
	searchRunning bool // async scan in flight
	searchSeq     int  // invalidates stale results
	matches       []Pos
	matchSet      map[Pos]struct{}

	// Overlays.
	showHelp   bool
	helpScroll int
	showCell   bool
	cellScroll int
}

func newModel(file, filename string, delimiter rune, noHeader bool) *Model {
	ti := textinput.New()
	ti.Prompt = "/"
	ti.Placeholder = "search"
	ti.PromptStyle = styleTitle
	ti.PlaceholderStyle = styleDim
	return &Model{
		file:      file,
		filename:  filename,
		delimiter: delimiter,
		noHeader:  noHeader,
		input:     ti,
	}
}

func (m *Model) Init() tea.Cmd {
	return loadCmd(m.file, m.filename, m.delimiter, m.noHeader)
}

// loadCmd reads and parses the input off the UI goroutine. It reports all
// failures as loadedMsg.err and never panics.
func loadCmd(file, name string, override rune, noHeader bool) tea.Cmd {
	return func() (msg tea.Msg) {
		defer func() {
			if r := recover(); r != nil {
				msg = loadedMsg{err: fmt.Errorf("loading %s: %v", name, r)}
			}
		}()
		var (
			data []byte
			err  error
		)
		if file != "" {
			data, err = os.ReadFile(file)
		} else {
			data, err = io.ReadAll(os.Stdin)
			if err != nil {
				err = fmt.Errorf("reading stdin: %w", err)
			}
		}
		if err != nil {
			return loadedMsg{err: err}
		}
		delim := resolveDelimiter(override, file, data)
		grid, err := parseCSV(data, delim, noHeader)
		if err != nil {
			return loadedMsg{err: fmt.Errorf("%s: %w", name, err)}
		}
		return loadedMsg{
			grid:   grid,
			widths: columnWidths(grid, maxColWidth),
		}
	}
}

func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.termW, m.termH = msg.Width, msg.Height
		if m.searching {
			m.input.Width = max(1, msg.Width-4)
		}
		if m.showCell {
			m.clampCellScroll()
		}
		if m.showHelp {
			m.clampHelpScroll()
		}
		if m.loaded && m.loadErr == nil {
			m.syncViewport()
		}
		return m, nil

	case loadedMsg:
		m.loaded = true
		if msg.err != nil {
			m.loadErr = msg.err
			return m, nil
		}
		m.grid = msg.grid
		m.widths = msg.widths
		m.row, m.col = 0, 0
		m.topRow, m.leftCol = 0, 0
		m.syncViewport()
		return m, nil

	case searchedMsg:
		if msg.seq != m.searchSeq || msg.query != m.query {
			return m, nil // stale result
		}
		m.searchRunning = false
		m.matches = msg.hits
		m.matchSet = make(map[Pos]struct{}, len(msg.hits))
		for _, p := range msg.hits {
			m.matchSet[p] = struct{}{}
		}
		if p, ok := firstMatchFrom(m.matches, m.row, m.col); ok && !m.showCell && !m.showHelp && !m.searching {
			m.moveTo(p.Row, p.Col)
		}
		return m, nil

	case tea.KeyMsg:
		return m, m.handleKey(msg)
	}
	return m, nil
}

func clamp(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// rowsHeight is the number of data rows that fit between the sticky header and
// the status bar.
func (m *Model) rowsHeight() int {
	_, h := m.size()
	return max(1, h-3)
}

func (m *Model) clampCursor() {
	if m.grid == nil {
		m.row, m.col, m.topRow, m.leftCol = 0, 0, 0, 0
		return
	}
	if len(m.grid.Rows) == 0 {
		m.row = 0
	} else {
		m.row = clamp(m.row, 0, len(m.grid.Rows)-1)
	}
	if m.grid.Cols == 0 {
		m.col = 0
	} else {
		m.col = clamp(m.col, 0, m.grid.Cols-1)
	}
}

func (m *Model) ensureRowVisible() {
	viewH := m.rowsHeight()
	if m.grid == nil || len(m.grid.Rows) == 0 {
		m.row = 0
		m.topRow = 0
		return
	}
	if m.row < m.topRow {
		m.topRow = m.row
	}
	if m.row >= m.topRow+viewH {
		m.topRow = m.row - viewH + 1
	}
	maxTop := max(0, len(m.grid.Rows)-viewH)
	m.topRow = clamp(m.topRow, 0, maxTop)
}

func colVisible(spans []colSpan, col int) bool {
	for _, sp := range spans {
		if sp.col == col {
			return true
		}
	}
	return false
}

func (m *Model) ensureColVisible() {
	if m.grid == nil || m.grid.Cols == 0 || len(m.widths) == 0 {
		m.col = 0
		m.leftCol = 0
		return
	}
	w, _ := m.size()
	gutterW := m.gutterWidth()
	m.leftCol = clamp(m.leftCol, 0, m.grid.Cols-1)
	if m.col < m.leftCol {
		m.leftCol = m.col
	}
	for m.leftCol < m.col {
		spans := m.visibleColumns(gutterW, w)
		if colVisible(spans, m.col) {
			break
		}
		m.leftCol++
	}
}

// syncViewport clamps the cursor and scrolls the window so the cursor stays
// visible. Call it after any cursor, data, size, or layout change.
func (m *Model) syncViewport() {
	m.clampCursor()
	m.ensureRowVisible()
	m.ensureColVisible()
}

func (m *Model) moveTo(row, col int) {
	m.row, m.col = row, col
	m.syncViewport()
}

func (m *Model) moveBy(dr, dc int) {
	m.moveTo(m.row+dr, m.col+dc)
}

// pageBy scrolls one page up (delta -1) or down (delta 1).
func (m *Model) pageBy(delta int) {
	if m.grid == nil || len(m.grid.Rows) == 0 {
		m.syncViewport()
		return
	}
	page := m.rowsHeight()
	n := len(m.grid.Rows)
	maxTop := max(0, n-page)
	m.topRow = clamp(m.topRow+delta*page, 0, maxTop)
	m.row = clamp(m.row+delta*page, 0, n-1)
	m.syncViewport()
}

func (m *Model) startSearch() tea.Cmd {
	m.searching = true
	m.input.Reset()
	w, _ := m.size()
	m.input.Width = max(1, w-4)
	return m.input.Focus()
}

func (m *Model) clearSearch() {
	m.query = ""
	m.matches = nil
	m.matchSet = nil
	m.searchRunning = false
	m.searchSeq++
}

func (m *Model) submitSearch() tea.Cmd {
	query := m.input.Value()
	m.searching = false
	m.input.Blur()
	m.input.Reset()
	if query == "" {
		m.clearSearch()
		return nil
	}
	m.query = query
	m.matches = nil
	m.matchSet = nil
	m.searchRunning = true
	m.searchSeq++
	if m.grid == nil {
		m.searchRunning = false
		return nil
	}
	return searchCmd(m.searchSeq, m.grid, query)
}

func (m *Model) handleSearchInput(k tea.KeyMsg) tea.Cmd {
	switch k.Type {
	case tea.KeyEnter:
		return m.submitSearch()
	case tea.KeyEsc:
		m.searching = false
		m.input.Blur()
		m.input.Reset()
		return nil
	}
	var cmd tea.Cmd
	m.input, cmd = m.input.Update(k)
	return cmd
}

func (m *Model) handleKey(k tea.KeyMsg) tea.Cmd {
	key := k.String()
	if key == "ctrl+c" {
		return tea.Quit
	}
	if m.loadErr != nil {
		if key == "q" || key == "esc" {
			return tea.Quit
		}
		return nil
	}
	if m.searching {
		return m.handleSearchInput(k)
	}
	if key == "q" {
		return tea.Quit
	}
	if !m.loaded || m.grid == nil {
		return nil
	}
	if m.showHelp {
		w, h := m.size()
		_, visible, _, _ := m.helpLayout(w, h)
		maxScroll := m.helpMaxScroll()
		switch key {
		case "?", "esc":
			m.showHelp = false
			m.helpScroll = 0
		case "up", "k":
			m.helpScroll = clamp(m.helpScroll-1, 0, maxScroll)
		case "down", "j":
			m.helpScroll = clamp(m.helpScroll+1, 0, maxScroll)
		case "pgup":
			m.helpScroll = clamp(m.helpScroll-visible, 0, maxScroll)
		case "pgdown":
			m.helpScroll = clamp(m.helpScroll+visible, 0, maxScroll)
		case "g":
			m.helpScroll = 0
		case "G":
			m.helpScroll = maxScroll
		}
		return nil
	}
	if m.showCell {
		w, h := m.size()
		_, visible, _, _ := m.popupLayout(w, h)
		maxScroll := m.popupMaxScroll()
		switch key {
		case "esc", "enter":
			m.showCell = false
			m.cellScroll = 0
		case "up", "k":
			m.cellScroll = clamp(m.cellScroll-1, 0, maxScroll)
		case "down", "j":
			m.cellScroll = clamp(m.cellScroll+1, 0, maxScroll)
		case "pgup":
			m.cellScroll = clamp(m.cellScroll-visible, 0, maxScroll)
		case "pgdown":
			m.cellScroll = clamp(m.cellScroll+visible, 0, maxScroll)
		case "g":
			m.cellScroll = 0
		case "G":
			m.cellScroll = maxScroll
		}
		return nil
	}
	switch key {
	case "?":
		m.showHelp = true
		m.helpScroll = 0
		m.showCell = false
	case "enter":
		m.openCellPopup()
	case "/":
		return m.startSearch()
	case "n":
		if p, ok := nextMatch(m.matches, m.row, m.col); ok {
			m.moveTo(p.Row, p.Col)
		}
	case "N":
		if p, ok := prevMatch(m.matches, m.row, m.col); ok {
			m.moveTo(p.Row, p.Col)
		}
	case "esc":
		m.clearSearch()
	case "up", "k":
		m.moveBy(-1, 0)
	case "down", "j":
		m.moveBy(1, 0)
	case "left", "h":
		m.moveBy(0, -1)
	case "right", "l":
		m.moveBy(0, 1)
	case "pgup":
		m.pageBy(-1)
	case "pgdown":
		m.pageBy(1)
	case "g":
		m.moveTo(0, m.col)
	case "G":
		m.moveTo(len(m.grid.Rows)-1, m.col)
	case "0":
		m.moveTo(m.row, 0)
	case "$":
		m.moveTo(m.row, m.grid.Cols-1)
	}
	return nil
}
