package ui

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/atotto/clipboard"

	"github.com/siddhesh-agarwal/viewsv/internal/table"
)

// hitList is the subset of table.HitList that the UI needs for navigation,
// highlighting, and cleanup.
type hitList interface {
	Count() int
	InMemory() bool
	FirstFrom(row, col int) (table.Pos, bool, error)
	NextFrom(row, col int) (table.Pos, bool, error)
	PrevFrom(row, col int) (table.Pos, bool, error)
	FlagsForRows(startRow, endRow int) (map[table.Pos]struct{}, error)
	Close() error
}

type copiedMsg struct {
	success string
	err     error
}

func copyTextCmd(value, success string, write func(string) error) tea.Cmd {
	return func() tea.Msg {
		return copiedMsg{success: success, err: write(value)}
	}
}

type yankTimeoutMsg struct {
	seq int
}

const yankWindow = 400 * time.Millisecond

func yankTimeoutCmd(seq int) tea.Cmd {
	return tea.Tick(yankWindow, func(time.Time) tea.Msg {
		return yankTimeoutMsg{seq: seq}
	})
}

type openedMsg struct {
	store *table.Store
	res   table.ScanResult
	err   error
}

func openTableCmd(opts table.Options) tea.Cmd {
	return func() tea.Msg {
		st, err := table.Open(opts)
		if err != nil {
			return openedMsg{err: err}
		}
		res := st.Scan(opts.Limits.InitialScanRows)
		return openedMsg{store: st, res: res}
	}
}

type scannedMsg struct {
	res table.ScanResult
}

func scanCmd(store *table.Store, maxRows int) tea.Cmd {
	return func() tea.Msg {
		return scannedMsg{res: store.Scan(maxRows)}
	}
}

type blockMsg struct {
	row   int
	block table.DataBlock
	err   error
}

func loadBlockCmd(store *table.Store, row int) tea.Cmd {
	return func() tea.Msg {
		b, err := store.LoadBlock(row)
		return blockMsg{row: row, block: b, err: err}
	}
}

type searchedMsg struct {
	seq   int
	query string
	hits  hitList
	err   error
}

func searchCmd(ctx context.Context, seq int, store *table.Store, query string, col int, regex bool, memLimit int) tea.Cmd {
	return func() tea.Msg {
		var (
			hits *table.HitList
			err  error
		)
		switch {
		case regex && col >= 0:
			hits, err = store.SearchColumnRegex(ctx, query, col, memLimit)
		case regex:
			hits, err = store.SearchRegex(ctx, query, memLimit)
		case col >= 0:
			hits, err = store.SearchColumn(ctx, query, col, memLimit)
		default:
			hits, err = store.Search(ctx, query, memLimit)
		}
		var hl hitList
		if hits != nil {
			hl = hits
		}
		return searchedMsg{seq: seq, query: query, hits: hl, err: err}
	}
}

type matchKind int

const (
	matchFirst matchKind = iota
	matchNext
	matchPrev
)

type matchMsg struct {
	seq  int
	kind matchKind
	pos  table.Pos
	ok   bool
	err  error
}

func matchQueryCmd(hits hitList, seq int, kind matchKind, row, col int) tea.Cmd {
	return func() tea.Msg {
		var (
			pos table.Pos
			ok  bool
			err error
		)
		switch kind {
		case matchFirst:
			pos, ok, err = hits.FirstFrom(row, col)
		case matchNext:
			pos, ok, err = hits.NextFrom(row, col)
		case matchPrev:
			pos, ok, err = hits.PrevFrom(row, col)
		}
		return matchMsg{seq: seq, kind: kind, pos: pos, ok: ok, err: err}
	}
}

type flagsMsg struct {
	seq      int
	startRow int
	flags    map[table.Pos]struct{}
	err      error
}

func flagsQueryCmd(hits hitList, seq, startRow, endRow int) tea.Cmd {
	return func() tea.Msg {
		flags, err := hits.FlagsForRows(startRow, endRow)
		return flagsMsg{seq: seq, startRow: startRow, flags: flags, err: err}
	}
}

// cleanupHitsCmd disposes of a detached hit list off the UI goroutine.
func cleanupHitsCmd(hits hitList) tea.Cmd {
	if hits == nil {
		return nil
	}
	return func() tea.Msg {
		hits.Close()
		return nil
	}
}

// cleanupAndSearchCmd disposes of an obsolete hit list and then runs search,
// both off the UI goroutine, returning the search result.
func cleanupAndSearchCmd(old hitList, search tea.Cmd) tea.Cmd {
	if old == nil {
		return search
	}
	if search == nil {
		return cleanupHitsCmd(old)
	}
	return func() tea.Msg {
		old.Close()
		return search()
	}
}

func batch(cmds ...tea.Cmd) tea.Cmd {
	viable := make([]tea.Cmd, 0, len(cmds))
	for _, cmd := range cmds {
		if cmd != nil {
			viable = append(viable, cmd)
		}
	}
	switch len(viable) {
	case 0:
		return nil
	case 1:
		return viable[0]
	default:
		return tea.Batch(viable...)
	}
}

// Model is the Bubble Tea model for the viewer.
type Model struct {
	// Input source.
	file      string // path to read; empty means stdin
	filename  string // display name
	delimiter rune   // delimiter override; 0 means auto
	noHeader  bool
	rowLimit  table.RowLimit
	lim       table.Limits
	stdin     io.Reader

	// Loaded data.
	store          *table.Store
	meta           table.Snapshot
	loaded         bool
	loadErr        error
	cache          *table.BlockCache
	pendingLoadRow int // -1 when idle
	closed         bool

	// Terminal size.
	termW, termH int

	// Viewport.
	row, col int // cursor position in data rows/columns
	topRow   int
	leftCol  int

	// Cell selection.
	selecting bool
	selRow    int
	selCol    int

	// Search and goto input.
	input             textinput.Model
	searching         bool // user is typing a query
	gotoing           bool // user is typing a goto command
	gotoCol           bool // goto prompt is "$" instead of ":"
	query             string
	queryCol          int  // scope of active search; -1 means all columns
	queryRegex        bool // mode of active search
	inputCol          int  // scope of search being typed; -1 means all columns
	regexMode         bool // sticky search mode toggled by ctrl+r
	searchRunning     bool // async scan in flight
	searchSeq         int  // invalidates stale results
	searchCancel      context.CancelFunc
	hits              hitList
	hitCount          int  // cached immutable metadata from hits
	hitsSpilled       bool // true when hits are backed by a spill file
	searchErr         string
	matchPending      bool
	pendingFlagsStart int // -1 when idle

	// Overlays.
	showHelp   bool
	helpScroll int
	showCell   bool
	cellScroll int
	cellValue  string
	cellIsJSON bool
	cellRaw    bool
	showInfo   bool
	info       table.Info
	infoLoaded bool
	infoScroll int

	// Copy feedback.
	writeClipboard func(string) error
	notice         string
	yankPending    bool
	yankSeq        int

	// Export state.
	exporting bool
}

func NewModel(file, filename string, delimiter rune, noHeader bool) *Model {
	return newModelWithOptions(file, filename, delimiter, noHeader, table.RowLimit{}, table.DefaultLimits())
}

func NewModelWithRowLimit(file, filename string, delimiter rune, noHeader bool, rowLimit table.RowLimit) *Model {
	return newModelWithOptions(file, filename, delimiter, noHeader, rowLimit, table.DefaultLimits())
}

func newModelWithLimits(file, filename string, delimiter rune, noHeader bool, lim table.Limits) *Model {
	return newModelWithOptions(file, filename, delimiter, noHeader, table.RowLimit{}, lim)
}

func newModelWithOptions(file, filename string, delimiter rune, noHeader bool, rowLimit table.RowLimit, lim table.Limits) *Model {
	ti := textinput.New()
	ti.Prompt = "/"
	ti.Placeholder = "search"
	ti.PromptStyle = styleTitle
	ti.PlaceholderStyle = styleDim
	return &Model{
		file:              file,
		filename:          filename,
		delimiter:         delimiter,
		noHeader:          noHeader,
		rowLimit:          rowLimit,
		lim:               lim,
		stdin:             os.Stdin,
		cache:             table.NewBlockCache(lim.CacheBytes),
		pendingLoadRow:    -1,
		pendingFlagsStart: -1,
		queryCol:          -1,
		inputCol:          -1,
		input:             ti,
		writeClipboard:    clipboard.WriteAll,
	}
}

func (m *Model) tableOptions() table.Options {
	return table.Options{
		File:      m.file,
		Filename:  m.filename,
		Delimiter: m.delimiter,
		NoHeader:  m.noHeader,
		RowLimit:  m.rowLimit,
		Limits:    m.lim,
		Stdin:     m.stdin,
	}
}

func (m *Model) Init() tea.Cmd {
	return openTableCmd(m.tableOptions())
}

// adoptHits installs hits as the active hit list and caches its immutable
// count and storage kind so Update/View never need to call hit list methods.
func (m *Model) adoptHits(hits hitList) {
	m.hits = hits
	if hits == nil {
		m.hitCount = 0
		m.hitsSpilled = false
		return
	}
	m.hitCount = hits.Count()
	m.hitsSpilled = !hits.InMemory()
}

// close is idempotent cleanup: cancel any search, close hits and the store,
// and drop cached blocks.
func (m *Model) Close() {
	if m.closed {
		return
	}
	if hits := m.cancelSearch(); hits != nil {
		hits.Close()
	}
	m.searchRunning = false
	if m.store != nil {
		m.store.Close()
	}
	if m.cache != nil {
		m.cache.Clear()
	}
	m.closed = true
}

// FinishModel closes the model before the program exits, including error
// exits, and returns the process exit code for the finished run.
func FinishModel(m *Model, final tea.Model, runErr error, stderr io.Writer) int {
	defer m.Close()
	if runErr != nil {
		fmt.Fprintf(stderr, "viewsv: %v\n", runErr)
		return 1
	}
	if fm, ok := final.(*Model); ok && fm.loadErr != nil {
		fmt.Fprintf(stderr, "viewsv: %v\n", fm.loadErr)
		return 1
	}
	return 0
}

func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.termW, m.termH = msg.Width, msg.Height
		if m.searching || m.gotoing {
			m.input.Width = max(1, msg.Width-4)
		}
		if m.showCell {
			m.clampCellScroll()
		}
		if m.showHelp {
			m.clampHelpScroll()
		}
		if m.showInfo {
			m.clampInfoScroll()
		}
		if m.loaded && m.loadErr == nil {
			m.syncViewport()
		}
		return m, batch(m.ensureLoadCmd(), m.ensureFlagsCmd())

	case openedMsg:
		m.loaded = true
		if msg.err != nil {
			m.loadErr = msg.err
			return m, nil
		}
		m.store = msg.store
		m.applyScan(msg.res)
		if msg.res.Err != nil {
			m.loadErr = msg.res.Err
		}
		var cmds []tea.Cmd
		if msg.res.Err == nil && !msg.res.Done {
			cmds = append(cmds, scanCmd(m.store, m.lim.ScanBatchRows))
		}
		cmds = append(cmds, m.ensureLoadCmd(), m.ensureFlagsCmd())
		return m, batch(cmds...)

	case scannedMsg:
		if m.loadErr != nil || m.closed {
			return m, nil
		}
		m.applyScan(msg.res)
		if msg.res.Err != nil {
			m.loadErr = msg.res.Err
		}
		var cmds []tea.Cmd
		if m.loadErr == nil && !m.closed && msg.res.Err == nil && !msg.res.Done {
			cmds = append(cmds, scanCmd(m.store, m.lim.ScanBatchRows))
		}
		cmds = append(cmds, m.ensureLoadCmd(), m.ensureFlagsCmd())
		return m, batch(cmds...)

	case blockMsg:
		m.pendingLoadRow = -1
		if msg.err != nil {
			m.loadErr = msg.err
			return m, nil
		}
		if m.closed {
			return m, nil
		}
		visStart, visEnd := m.visibleRowRange()
		blockStart := msg.block.Ref.StartRow
		blockEnd := blockStart + msg.block.Ref.Rows
		if blockStart < visEnd && blockEnd > visStart {
			m.cache.AddProtected(msg.block, visStart, visEnd)
			if len(msg.block.Widths) > 0 {
				for c, w := range msg.block.Widths {
					if c < len(m.meta.Widths) && w > m.meta.Widths[c] {
						m.meta.Widths[c] = w
					}
				}
				m.syncViewport()
			}
			if m.hits != nil && !m.hitsSpilled {
				flags, err := m.hits.FlagsForRows(blockStart, blockEnd)
				if err != nil {
					m.searchErr = err.Error()
				} else {
					m.cache.SetFlags(blockStart, m.searchSeq, flags)
				}
			}
		}
		return m, batch(m.ensureLoadCmd(), m.ensureFlagsCmd())

	case flagsMsg:
		if msg.seq != m.searchSeq {
			return m, nil
		}
		m.pendingFlagsStart = -1
		if msg.err != nil {
			m.searchErr = msg.err.Error()
			return m, nil
		}
		m.cache.SetFlags(msg.startRow, msg.seq, msg.flags)
		return m, m.ensureFlagsCmd()

	case searchedMsg:
		if msg.seq != m.searchSeq || msg.query != m.query {
			return m, cleanupHitsCmd(msg.hits)
		}
		m.searchRunning = false
		if msg.err != nil {
			if !errors.Is(msg.err, context.Canceled) {
				m.searchErr = msg.err.Error()
			}
			return m, batch(
				cleanupHitsCmd(msg.hits),
				m.ensureLoadCmd(),
				m.ensureFlagsCmd(),
			)
		}
		var cleanup tea.Cmd
		if m.hits != nil && m.hits != msg.hits {
			cleanup = cleanupHitsCmd(m.hits)
			m.hits = nil
			m.hitCount = 0
			m.hitsSpilled = false
		}
		m.adoptHits(msg.hits)
		m.searchErr = ""
		if m.hits == nil || m.hitCount == 0 {
			return m, batch(cleanup, m.ensureLoadCmd(), m.ensureFlagsCmd())
		}
		if !m.hitsSpilled {
			for _, cb := range m.cache.AllBlocks() {
				start := cb.Ref.StartRow
				flags, err := m.hits.FlagsForRows(start, start+cb.Ref.Rows)
				if err != nil {
					m.searchErr = err.Error()
					break
				}
				m.cache.SetFlags(start, m.searchSeq, flags)
			}
			if m.searchErr == "" && !m.showCell && !m.showHelp && !m.searching && !m.gotoing {
				if pos, ok, err := m.hits.FirstFrom(m.row, m.col); err != nil {
					m.searchErr = err.Error()
				} else if ok {
					m.moveTo(pos.Row, pos.Col)
				}
			}
			return m, batch(cleanup, m.ensureLoadCmd(), m.ensureFlagsCmd())
		}
		m.matchPending = true
		return m, batch(
			cleanup,
			m.ensureLoadCmd(),
			m.ensureFlagsCmd(),
			matchQueryCmd(m.hits, m.searchSeq, matchFirst, m.row, m.col),
		)

	case matchMsg:
		if msg.seq != m.searchSeq {
			return m, nil
		}
		m.matchPending = false
		if msg.err != nil {
			m.searchErr = msg.err.Error()
		} else if msg.ok && (msg.kind != matchFirst || (!m.showCell && !m.showHelp && !m.searching && !m.gotoing)) {
			m.moveTo(msg.pos.Row, msg.pos.Col)
		}
		return m, batch(m.ensureLoadCmd(), m.ensureFlagsCmd())

	case copiedMsg:
		if msg.err != nil {
			m.notice = "copy failed: " + msg.err.Error()
		} else {
			m.notice = msg.success
		}
		return m, nil

	case exportedMsg:
		m.exporting = false
		m.exportResultNotice(msg)
		return m, nil

	case infoMsg:
		m.info = msg.info
		m.infoLoaded = true
		m.clampInfoScroll()
		return m, nil

	case yankTimeoutMsg:
		if !m.yankPending || msg.seq != m.yankSeq {
			return m, nil
		}
		m.yankPending = false
		m.yankSeq++
		cmd := m.copyCurrentCell()
		if cmd == nil {
			m.notice = ""
		}
		return m, cmd

	case tea.KeyMsg:
		cmd := m.handleKey(msg)
		return m, batch(cmd, m.ensureLoadCmd(), m.ensureFlagsCmd())
	}
	return m, nil
}

func (m *Model) visibleRowRange() (int, int) {
	return m.topRow, min(m.topRow+m.rowsHeight(), m.meta.Rows)
}

// applyScan installs the latest metadata snapshot, caches any returned blocks
// intersecting the visible viewport, and clamps the cursor to known rows.
func (m *Model) applyScan(res table.ScanResult) {
	m.meta = res.Snapshot
	start, end := m.visibleRowRange()
	for _, b := range res.Blocks {
		bStart := b.Ref.StartRow
		bEnd := bStart + b.Ref.Rows
		if bEnd > start && bStart < end {
			m.cache.AddProtected(b, start, end)
		}
	}
	m.syncViewport()
}

// ensureLoadCmd requests the first visible row whose block is not cached.
func (m *Model) ensureLoadCmd() tea.Cmd {
	if m.store == nil || m.closed || m.pendingLoadRow >= 0 || m.loadErr != nil {
		return nil
	}
	end := min(m.topRow+m.rowsHeight(), m.meta.Rows)
	missing := -1
	for r := m.topRow; r < end; r++ {
		if m.cache.Lookup(r) == nil && missing < 0 {
			missing = r
		}
	}
	if missing < 0 {
		return nil
	}
	m.pendingLoadRow = missing
	return loadBlockCmd(m.store, missing)
}

// ensureFlagsCmd requests match flags for the first visible cached block whose
// flags belong to an older search sequence.
func (m *Model) ensureFlagsCmd() tea.Cmd {
	if m.hits == nil || !m.hitsSpilled || m.pendingFlagsStart >= 0 || m.closed ||
		m.loadErr != nil || m.searchErr != "" {
		return nil
	}
	end := min(m.topRow+m.rowsHeight(), m.meta.Rows)
	for _, cb := range m.cache.VisibleBlocks(m.topRow, end) {
		if cb.FlagsSeq != m.searchSeq {
			m.pendingFlagsStart = cb.Ref.StartRow
			return flagsQueryCmd(m.hits, m.searchSeq, cb.Ref.StartRow, cb.Ref.StartRow+cb.Ref.Rows)
		}
	}
	return nil
}

// rowAt returns the raw record for row and whether its block is loaded.
func (m *Model) rowAt(row int) ([]string, bool) {
	if m.cache == nil {
		return nil, false
	}
	cb := m.cache.Lookup(row)
	if cb == nil {
		return nil, false
	}
	r := row - cb.Ref.StartRow
	if r < 0 || r >= len(cb.Rows) {
		return nil, false
	}
	return cb.Rows[r], true
}

// cellAt returns the cell value and whether its row block is currently loaded.
// A loaded row with fewer fields returns the empty string and true.
func (m *Model) cellAt(row, col int) (string, bool) {
	record, ok := m.rowAt(row)
	if !ok {
		return "", false
	}
	if col < 0 || col >= len(record) {
		return "", true
	}
	return record[col], true
}

// isMatch reports whether pos is highlighted under the current search.
func (m *Model) isMatch(pos table.Pos) bool {
	if m.cache == nil {
		return false
	}
	cb := m.cache.Lookup(pos.Row)
	if cb == nil || cb.FlagsSeq != m.searchSeq {
		return false
	}
	_, ok := cb.Flags[pos]
	return ok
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
	if m.meta.Rows == 0 {
		m.row, m.topRow = 0, 0
	} else {
		m.row = clamp(m.row, 0, m.meta.Rows-1)
	}
	if m.meta.Cols == 0 {
		m.col, m.leftCol = 0, 0
	} else {
		m.col = clamp(m.col, 0, m.meta.Cols-1)
	}
}

func (m *Model) ensureRowVisible() {
	viewH := m.rowsHeight()
	if m.meta.Rows == 0 {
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
	maxTop := max(0, m.meta.Rows-viewH)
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
	if m.meta.Cols == 0 || len(m.meta.Widths) == 0 {
		m.col = 0
		m.leftCol = 0
		return
	}
	w, _ := m.size()
	gutterW := m.gutterWidth()
	m.leftCol = clamp(m.leftCol, 0, m.meta.Cols-1)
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
	if m.selecting {
		m.clampSelection()
	}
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
	if m.meta.Rows == 0 {
		m.syncViewport()
		return
	}
	page := m.rowsHeight()
	n := m.meta.Rows
	maxTop := max(0, n-page)
	m.topRow = clamp(m.topRow+delta*page, 0, maxTop)
	m.row = clamp(m.row+delta*page, 0, n-1)
	m.syncViewport()
}

// cancelSearch cancels any in-flight search, detaches the active hit list, and
// drops cached match flags. The returned hit list must be disposed off the UI
// goroutine via cleanupHitsCmd (or closed during shutdown).
func (m *Model) cancelSearch() hitList {
	if m.searchCancel != nil {
		m.searchCancel()
		m.searchCancel = nil
	}
	old := m.hits
	m.hits = nil
	m.hitCount = 0
	m.hitsSpilled = false
	if m.cache != nil {
		m.cache.ClearFlags()
	}
	m.matchPending = false
	m.pendingFlagsStart = -1
	m.searchErr = ""
	return old
}

func (m *Model) resetInput() {
	m.input.Blur()
	m.input.Reset()
	m.input.Prompt = "/"
	m.input.Placeholder = "search"
	m.inputCol = -1
}

func (m *Model) updateSearchPrompt() {
	switch {
	case m.inputCol >= 0 && m.regexMode:
		m.input.Prompt = "re$/"
		m.input.Placeholder = fmt.Sprintf("regex col %d", m.inputCol+1)
	case m.inputCol >= 0:
		m.input.Prompt = "$/"
		m.input.Placeholder = fmt.Sprintf("search col %d", m.inputCol+1)
	case m.regexMode:
		m.input.Prompt = "re/"
		m.input.Placeholder = "regex"
	default:
		m.input.Prompt = "/"
		m.input.Placeholder = "search"
	}
}

func (m *Model) startSearch() tea.Cmd {
	return m.startSearchInColumn(-1)
}

func (m *Model) startColumnSearch(col int) tea.Cmd {
	return m.startSearchInColumn(col)
}

func (m *Model) startSearchInColumn(col int) tea.Cmd {
	if m.meta.Indexing || m.store == nil {
		return nil
	}
	m.searching = true
	m.gotoing = false
	m.gotoCol = false
	m.inputCol = col
	m.updateSearchPrompt()
	m.input.Reset()
	w, _ := m.size()
	m.input.Width = max(1, w-4)
	return m.input.Focus()
}

func (m *Model) startGoto(colOnly bool) tea.Cmd {
	if m.store == nil {
		return nil
	}
	if colOnly && m.meta.Cols == 0 {
		return nil
	}
	m.gotoing = true
	m.gotoCol = colOnly
	if colOnly {
		m.input.Prompt = "$"
		m.input.Placeholder = "column"
	} else {
		m.input.Prompt = ":"
		m.input.Placeholder = "row, row$col, or export path"
	}
	m.input.Reset()
	w, _ := m.size()
	m.input.Width = max(1, w-4)
	return m.input.Focus()
}

func (m *Model) cancelGoto() {
	m.gotoing = false
	m.gotoCol = false
	m.resetInput()
}

func parseGotoNumber(value string, last int) (int, bool) {
	if value == "" {
		return last, true
	}
	n, err := strconv.Atoi(value)
	if err != nil {
		return 0, false
	}
	return n - 1, true
}

func parseGotoValue(value string, colOnly bool, cols int) (row, col int, hasRow, hasCol, ok bool) {
	if colOnly {
		col, ok = parseGotoNumber(value, cols-1)
		if !ok {
			return 0, 0, false, false, false
		}
		return 0, col, false, true, true
	}
	rowPart, colPart, hasSep := strings.Cut(value, "$")
	if rowPart != "" {
		n, err := strconv.Atoi(rowPart)
		if err != nil {
			return 0, 0, false, false, false
		}
		row, hasRow = n-1, true
	}
	if hasSep {
		hasCol = true
		if colPart == "" {
			col = cols - 1
		} else {
			n, err := strconv.Atoi(colPart)
			if err != nil {
				return 0, 0, false, false, false
			}
			col = n - 1
		}
	}
	if !hasRow && !hasCol {
		return 0, 0, false, false, false
	}
	return row, col, hasRow, hasCol, true
}

func (m *Model) submitGoto() tea.Cmd {
	raw := m.input.Value()
	colOnly := m.gotoCol
	m.gotoing = false
	m.gotoCol = false
	m.resetInput()
	if colOnly {
		row, col, hasRow, hasCol, ok := parseGotoValue(raw, true, m.meta.Cols)
		if !ok {
			return nil
		}
		targetRow, targetCol := m.row, m.col
		if hasRow {
			targetRow = row
		}
		if hasCol {
			targetCol = col
		}
		m.clearSelection()
		m.moveTo(targetRow, targetCol)
		return nil
	}
	value := strings.TrimSpace(raw)
	if value == "" {
		return nil
	}
	first := value[0]
	if (first >= '0' && first <= '9') || first == '$' {
		if m.meta.Indexing {
			return nil
		}
		row, col, hasRow, hasCol, ok := parseGotoValue(value, false, m.meta.Cols)
		if !ok {
			return nil
		}
		targetRow, targetCol := m.row, m.col
		if hasRow {
			targetRow = row
		}
		if hasCol {
			targetCol = col
		}
		m.clearSelection()
		m.moveTo(targetRow, targetCol)
		return nil
	}
	word, rest := parsePromptCommand(value)
	if word == "export" {
		return m.startExport(strings.TrimSpace(rest))
	}
	m.notice = "unknown command: " + word
	return nil
}

func (m *Model) handleGotoInput(k tea.KeyMsg) tea.Cmd {
	if k.Type == tea.KeyRunes && len(k.Runes) == 1 && k.Runes[0] == '/' && m.gotoCol && m.input.Value() == "" {
		return m.startColumnSearch(m.col)
	}
	switch k.Type {
	case tea.KeyEnter:
		return m.submitGoto()
	case tea.KeyEsc:
		m.cancelGoto()
		return nil
	}
	if k.Type == tea.KeyRunes && m.gotoCol {
		hasDollar := m.gotoCol || strings.ContainsRune(m.input.Value(), '$')
		allowed := make([]rune, 0, len(k.Runes))
		for _, r := range k.Runes {
			switch {
			case r >= '0' && r <= '9':
				allowed = append(allowed, r)
			case r == '$' && !hasDollar:
				hasDollar = true
				allowed = append(allowed, r)
			}
		}
		if len(allowed) == 0 {
			return nil
		}
		k.Runes = allowed
	}
	var cmd tea.Cmd
	m.input, cmd = m.input.Update(k)
	return cmd
}

func (m *Model) clearSearch() tea.Cmd {
	old := m.cancelSearch()
	m.query = ""
	m.queryCol = -1
	m.queryRegex = false
	m.searchRunning = false
	m.searchSeq++
	return cleanupHitsCmd(old)
}

func (m *Model) submitSearch() tea.Cmd {
	query := m.input.Value()
	scope := m.inputCol
	regex := m.regexMode
	m.searching = false
	m.resetInput()
	if query == "" {
		return m.clearSearch()
	}
	old := m.cancelSearch()
	m.query = query
	m.queryCol = scope
	m.queryRegex = regex
	m.searchSeq++
	if m.store == nil || m.closed {
		m.searchRunning = false
		return cleanupHitsCmd(old)
	}
	m.searchRunning = true
	ctx, cancel := context.WithCancel(context.Background())
	m.searchCancel = cancel
	return cleanupAndSearchCmd(old, searchCmd(ctx, m.searchSeq, m.store, query, scope, regex, m.lim.HitMemBytes))
}

func (m *Model) matchStep(kind matchKind) tea.Cmd {
	if m.hits == nil {
		return nil
	}
	if !m.hitsSpilled {
		var (
			pos table.Pos
			ok  bool
			err error
		)
		switch kind {
		case matchNext:
			pos, ok, err = m.hits.NextFrom(m.row, m.col)
		case matchPrev:
			pos, ok, err = m.hits.PrevFrom(m.row, m.col)
		case matchFirst:
			pos, ok, err = m.hits.FirstFrom(m.row, m.col)
		}
		if err != nil {
			m.searchErr = err.Error()
			return nil
		}
		if ok {
			m.moveTo(pos.Row, pos.Col)
		}
		return nil
	}
	if m.matchPending {
		return nil
	}
	m.matchPending = true
	return matchQueryCmd(m.hits, m.searchSeq, kind, m.row, m.col)
}

func (m *Model) handleSearchInput(k tea.KeyMsg) tea.Cmd {
	if k.Type == tea.KeyCtrlR {
		m.regexMode = !m.regexMode
		m.updateSearchPrompt()
		return nil
	}
	switch k.Type {
	case tea.KeyEnter:
		return m.submitSearch()
	case tea.KeyEsc:
		m.searching = false
		m.resetInput()
		return nil
	}
	var cmd tea.Cmd
	m.input, cmd = m.input.Update(k)
	return cmd
}

func (m *Model) copyCurrentCell() tea.Cmd {
	if m.meta.Rows == 0 || m.meta.Cols == 0 || m.writeClipboard == nil {
		return nil
	}
	value, ok := m.cellAt(m.row, m.col)
	if !ok {
		return nil
	}
	return copyTextCmd(value, "copied", m.writeClipboard)
}

func (m *Model) copyCurrentRow() tea.Cmd {
	if m.meta.Rows == 0 || m.meta.Cols == 0 || m.store == nil || m.writeClipboard == nil {
		return nil
	}
	record, ok := m.rowAt(m.row)
	if !ok {
		return nil
	}
	value, err := m.store.FormatRow(record, m.meta.Cols)
	if err != nil {
		return func() tea.Msg {
			return copiedMsg{success: "copied row", err: err}
		}
	}
	return copyTextCmd(value, "copied row", m.writeClipboard)
}

func (m *Model) startYank() tea.Cmd {
	if m.meta.Rows == 0 || m.meta.Cols == 0 || m.store == nil {
		return nil
	}
	if _, ok := m.cellAt(m.row, m.col); !ok {
		return nil
	}
	m.yankPending = true
	m.yankSeq++
	m.notice = "y…"
	return yankTimeoutCmd(m.yankSeq)
}

func (m *Model) handleKey(k tea.KeyMsg) tea.Cmd {
	key := k.String()
	if key == "ctrl+c" {
		return tea.Quit
	}
	m.notice = ""
	yankSecond := false
	if m.yankPending {
		m.yankPending = false
		m.yankSeq++
		yankSecond = key == "y"
	}
	if yankSecond {
		return m.copyCurrentRow()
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
	if m.gotoing {
		return m.handleGotoInput(k)
	}
	if key == "q" {
		return tea.Quit
	}
	if !m.loaded || m.store == nil {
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
		case "p":
			if m.cellIsJSON {
				m.cellRaw = !m.cellRaw
				m.cellScroll = 0
			}
		}
		return nil
	}
	if m.showInfo {
		w, h := m.size()
		_, visible, _, _ := m.infoLayout(w, h)
		maxScroll := m.infoMaxScroll()
		switch key {
		case "esc", "i", "enter":
			m.showInfo = false
			m.infoScroll = 0
		case "up", "k":
			m.infoScroll = clamp(m.infoScroll-1, 0, maxScroll)
		case "down", "j":
			m.infoScroll = clamp(m.infoScroll+1, 0, maxScroll)
		case "pgup":
			m.infoScroll = clamp(m.infoScroll-visible, 0, maxScroll)
		case "pgdown":
			m.infoScroll = clamp(m.infoScroll+visible, 0, maxScroll)
		case "g":
			m.infoScroll = 0
		case "G":
			m.infoScroll = maxScroll
		}
		return nil
	}
	switch key {
	case "v":
		if m.selecting {
			m.clearSelection()
		} else {
			m.startSelection()
		}
	case "?":
		m.clearSelection()
		m.showHelp = true
		m.helpScroll = 0
		m.showCell = false
	case "enter":
		m.clearSelection()
		m.openCellPopup()
	case "i":
		m.clearSelection()
		m.showHelp = false
		m.showCell = false
		m.showInfo = true
		m.infoLoaded = false
		m.infoScroll = 0
		return infoCmd(m.store)
	case "y":
		if m.selecting {
			return m.copySelectionCmd()
		}
		return m.startYank()
	case "Y":
		m.clearSelection()
		return m.copyColumnCmd()
	case "/":
		m.clearSelection()
		return m.startSearch()
	case ":":
		return m.startGoto(false)
	case "$":
		if m.selecting {
			if m.meta.Cols > 0 {
				m.moveTo(m.row, m.meta.Cols-1)
			}
			return nil
		}
		m.clearSelection()
		return m.startGoto(true)
	case "n":
		m.clearSelection()
		return m.matchStep(matchNext)
	case "N":
		m.clearSelection()
		return m.matchStep(matchPrev)
	case "esc":
		if m.selecting {
			m.clearSelection()
			return nil
		}
		return m.clearSearch()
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
		if !m.meta.Indexing && m.meta.Rows > 0 {
			m.moveTo(m.meta.Rows-1, m.col)
		}
	case "0":
		m.moveTo(m.row, 0)
	}
	return nil
}
