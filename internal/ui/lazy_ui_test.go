package ui

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/siddhesh-agarwal/viewsv/internal/table"
)

type errAfterReader struct {
	data string
	read bool
	err  error
}

func (r *errAfterReader) Read(p []byte) (int, error) {
	if r.read {
		return 0, r.err
	}
	r.read = true
	return copy(p, r.data), nil
}

type blockingHits struct {
	inner   hitList
	release <-chan struct{}
}

func (b *blockingHits) wait() { <-b.release }

func (b *blockingHits) Count() int     { b.wait(); return b.inner.Count() }
func (b *blockingHits) InMemory() bool { b.wait(); return b.inner.InMemory() }
func (b *blockingHits) FirstFrom(row, col int) (table.Pos, bool, error) {
	b.wait()
	return b.inner.FirstFrom(row, col)
}
func (b *blockingHits) NextFrom(row, col int) (table.Pos, bool, error) {
	b.wait()
	return b.inner.NextFrom(row, col)
}
func (b *blockingHits) PrevFrom(row, col int) (table.Pos, bool, error) {
	b.wait()
	return b.inner.PrevFrom(row, col)
}
func (b *blockingHits) FlagsForRows(startRow, endRow int) (map[table.Pos]struct{}, error) {
	b.wait()
	return b.inner.FlagsForRows(startRow, endRow)
}
func (b *blockingHits) Close() error { b.wait(); return b.inner.Close() }

func drainCommands(t *testing.T, m *Model, cmd tea.Cmd) {
	t.Helper()
	runCmdTree(t, m, cmd)
}

func runCmdTree(t *testing.T, m *Model, cmd tea.Cmd) {
	t.Helper()
	if cmd == nil {
		return
	}
	msg := cmd()
	if msg == nil {
		return
	}
	if bm, ok := msg.(tea.BatchMsg); ok {
		for _, sub := range bm {
			runCmdTree(t, m, sub)
		}
		return
	}
	_, next := m.Update(msg)
	runCmdTree(t, m, next)
}

func TestBatchDropsNils(t *testing.T) {
	if batch() != nil || batch(nil, nil) != nil {
		t.Fatal("empty batch should return nil")
	}
	c1 := func() tea.Msg { return "one" }
	c2 := func() tea.Msg { return "two" }
	single := batch(nil, c1, nil)
	if single == nil {
		t.Fatal("single batch returned nil")
	}
	if got := single(); got != "one" {
		t.Fatalf("single batch msg = %#v, want %q", got, "one")
	}
	multi := batch(c1, c2)
	if multi == nil {
		t.Fatal("multi batch returned nil")
	}
	msg := multi()
	bm, ok := msg.(tea.BatchMsg)
	if !ok {
		t.Fatalf("multi batch returned %T, want tea.BatchMsg", msg)
	}
	if len(bm) != 2 {
		t.Fatalf("multi batch has %d cmds, want 2", len(bm))
	}
}

func TestLazyModelInitialScreenAndIndexingGate(t *testing.T) {
	var b strings.Builder
	b.WriteString("a,b\n")
	for i := 0; i < 300; i++ {
		fmt.Fprintf(&b, "r%d,x\n", i)
	}
	m := newModelWithLimits("", "t.csv", ',', false, table.DefaultLimits())
	t.Cleanup(m.Close)
	m.stdin = strings.NewReader(b.String())
	m.termW, m.termH = 40, 10
	cmd := m.Init()
	msg := cmd()
	opened, ok := msg.(openedMsg)
	if !ok {
		t.Fatalf("Init msg = %T, want openedMsg", msg)
	}
	_, next := m.Update(opened)
	if !m.loaded || !m.meta.Indexing || m.meta.Rows == 0 {
		t.Fatalf("initial state: loaded=%v indexing=%v rows=%d", m.loaded, m.meta.Indexing, m.meta.Rows)
	}
	if m.View() == m.loadingView(40, 10) {
		t.Fatal("still on loading view")
	}
	if !strings.Contains(ansi.Strip(m.View()), "r0") || !strings.Contains(ansi.Strip(m.View()), "indexing") {
		t.Fatalf("initial view:\n%s", ansi.Strip(m.View()))
	}
	indexingStatus := m.statusText()
	if !strings.Contains(indexingStatus, "row 1") || strings.Contains(indexingStatus, "row 1/") {
		t.Fatalf("indexing status = %q, want row position without partial total", indexingStatus)
	}
	m.handleKey(keyMsg("G"))
	if m.row != 0 {
		t.Fatalf("G moved cursor during indexing to %d", m.row)
	}
	m.handleKey(keyMsg("/"))
	if m.searching {
		t.Fatal("search input opened during indexing")
	}
	drainCommands(t, m, next)
	if m.meta.Indexing || m.meta.Rows != 300 {
		t.Fatalf("final meta = %+v", m.meta)
	}
	if !strings.Contains(ansi.Strip(m.View()), "row 1/300") {
		t.Fatalf("final status:\n%s", ansi.Strip(m.View()))
	}
	m.handleKey(keyMsg("G"))
	if m.row != 299 {
		t.Fatalf("G row=%d, want 299", m.row)
	}
	m.handleKey(keyMsg("/"))
	if !m.searching {
		t.Fatal("search did not open after indexing")
	}
}

func TestLazyModelPendingBlockPlaceholderAndReload(t *testing.T) {
	var b strings.Builder
	b.WriteString("a,b\n")
	for i := 0; i < 40; i++ {
		fmt.Fprintf(&b, "r%d,x\n", i)
	}
	lim := table.DefaultLimits()
	lim.BlockMaxRows = 1
	lim.ScanBatchRows = 8
	st, err := table.Open(table.Options{
		Filename: "t.csv", Delimiter: ',', Limits: lim,
		Stdin: strings.NewReader(b.String()),
	})
	if err != nil {
		t.Fatal(err)
	}
	var blocks []table.DataBlock
	var final table.Snapshot
	for {
		res := st.Scan(lim.ScanBatchRows)
		if res.Err != nil {
			t.Fatal(res.Err)
		}
		blocks = append(blocks, res.Blocks...)
		final = res.Snapshot
		if res.Done {
			break
		}
	}
	maxBlockBytes := 0
	for _, blk := range blocks {
		if n := table.BlockDataBytes(blk); n > maxBlockBytes {
			maxBlockBytes = n
		}
	}
	if maxBlockBytes == 0 {
		t.Fatal("no blocks scanned")
	}
	// Budget holds eight single-row blocks: the seven initial visible blocks
	// fit, and loading the seven rows near the end evicts row 0 and friends.
	lim.CacheBytes = 8 * maxBlockBytes
	m := newModelWithLimits("", "t.csv", ',', false, lim)
	m.store, m.loaded, m.meta = st, true, final
	m.termW, m.termH = 80, 10
	m.syncViewport()
	t.Cleanup(m.Close)
	for _, blk := range blocks {
		if blk.Ref.StartRow < m.rowsHeight() {
			m.cache.Add(blk)
		}
	}
	if m.cache.Lookup(39) != nil {
		t.Fatal("last row unexpectedly cached")
	}

	_, loadCmd := m.Update(keyMsg("G"))
	if m.row != 39 {
		t.Fatalf("G row = %d, want 39", m.row)
	}
	if loadCmd == nil {
		t.Fatal("G returned no load command")
	}
	if m.pendingLoadRow != 33 {
		t.Fatalf("pendingLoadRow = %d, want 33", m.pendingLoadRow)
	}
	out := m.View()
	assertScreen(t, out, 80, 10)
	plain := ansi.Strip(out)
	if !strings.Contains(plain, "…") {
		t.Fatalf("no placeholder while loading:\n%s", plain)
	}
	if !strings.Contains(m.statusText(), "loading") {
		t.Fatalf("status = %q, want loading indicator", m.statusText())
	}
	msg := loadCmd()
	bm, ok := msg.(blockMsg)
	if !ok {
		t.Fatalf("load cmd msg = %T, want blockMsg", msg)
	}
	if bm.err != nil {
		t.Fatal(bm.err)
	}
	_, next := m.Update(msg)
	if m.cache.Lookup(33) == nil {
		t.Fatal("loaded block missing from cache")
	}
	if !strings.Contains(ansi.Strip(m.View()), "r33") {
		t.Fatalf("placeholder not replaced by row value:\n%s", ansi.Strip(m.View()))
	}
	drainCommands(t, m, next)
	if m.pendingLoadRow != -1 {
		t.Fatalf("pendingLoadRow = %d, want -1", m.pendingLoadRow)
	}
	if m.cache.Lookup(39) == nil {
		t.Fatal("last row block missing from cache")
	}
	assertScreen(t, m.View(), 80, 10)
	if !strings.Contains(ansi.Strip(m.View()), "r39") {
		t.Fatalf("last row not visible after loading:\n%s", ansi.Strip(m.View()))
	}
	if m.cache.Lookup(0) != nil {
		t.Fatal("row 0 still cached, expected LRU eviction")
	}

	_, backCmd := m.Update(keyMsg("g"))
	if backCmd == nil {
		t.Fatal("g returned no load command")
	}
	if m.pendingLoadRow != 0 {
		t.Fatalf("pendingLoadRow = %d, want 0", m.pendingLoadRow)
	}
	backMsg := backCmd()
	bm, ok = backMsg.(blockMsg)
	if !ok {
		t.Fatalf("back load msg = %T, want blockMsg", backMsg)
	}
	if bm.row != 0 || bm.err != nil {
		t.Fatalf("back block = row %d err %v", bm.row, bm.err)
	}
	_, next = m.Update(backMsg)
	drainCommands(t, m, next)
	if m.pendingLoadRow != -1 {
		t.Fatalf("pendingLoadRow after reload = %d, want -1", m.pendingLoadRow)
	}
	if m.cache.Lookup(0) == nil {
		t.Fatal("row 0 not reloaded into cache")
	}
	assertScreen(t, m.View(), 80, 10)
	if !strings.Contains(ansi.Strip(m.View()), "r0") {
		t.Fatalf("row 0 not visible after reload:\n%s", ansi.Strip(m.View()))
	}
}

func TestLazyModelVisibleBlocksExceedingCacheTerminate(t *testing.T) {
	lim := table.DefaultLimits()
	lim.BlockMaxRows = 1
	lim.CacheBytes = 1
	m := newLoadedModel(t, "a\nr0\nr1\nr2\nr3\nr4\n", ',', false, 40, 8, lim)
	m.cache.Clear()

	cmd := m.ensureLoadCmd()
	loads := 0
	for cmd != nil {
		if loads >= 2*m.meta.Rows {
			t.Fatal("visible block loads did not terminate; cache is evicting visible blocks")
		}
		msg := cmd()
		if _, ok := msg.(blockMsg); !ok {
			t.Fatalf("load command message = %T, want blockMsg", msg)
		}
		_, cmd = m.Update(msg)
		loads++
	}
	if loads != m.meta.Rows {
		t.Fatalf("load count = %d, want %d", loads, m.meta.Rows)
	}
	for row := 0; row < m.meta.Rows; row++ {
		value, loaded := m.cellAt(row, 0)
		want := fmt.Sprintf("r%d", row)
		if !loaded || value != want {
			t.Fatalf("visible row %d = %q, loaded=%v; want %q, true", row, value, loaded, want)
		}
	}
	plain := ansi.Strip(m.View())
	for row := 0; row < m.meta.Rows; row++ {
		if want := fmt.Sprintf("r%d", row); !strings.Contains(plain, want) {
			t.Fatalf("visible row value %q missing from view:\n%s", want, plain)
		}
	}
}

func TestLazyModelIgnoresOffscreenBlockResult(t *testing.T) {
	var input strings.Builder
	input.WriteString("a\n")
	for row := 0; row < 20; row++ {
		fmt.Fprintf(&input, "r%d\n", row)
	}
	lim := table.DefaultLimits()
	lim.BlockMaxRows = 1
	m := newLoadedModel(t, input.String(), ',', false, 40, 6, lim)
	stale, err := m.store.LoadBlock(0)
	if err != nil {
		t.Fatal(err)
	}
	m.cache.Clear()
	m.moveTo(10, 0)
	for row := m.topRow; row <= m.row; row++ {
		block, err := m.store.LoadBlock(row)
		if err != nil {
			t.Fatal(err)
		}
		m.cache.Add(block)
	}
	m.pendingLoadRow = 0

	_, next := m.Update(blockMsg{row: 0, block: stale})
	if m.pendingLoadRow != -1 {
		t.Fatalf("pendingLoadRow = %d, want -1", m.pendingLoadRow)
	}
	if block := m.cache.Lookup(0); block != nil {
		t.Fatalf("off-screen block was cached: %+v", block.Ref)
	}
	if next != nil {
		t.Fatal("unexpected command with every visible block already cached")
	}
}

func TestLazyModelScanStopsAfterLoadError(t *testing.T) {
	m := newLoadedModel(t, "a\nr0\nr1\n", ',', false, 40, 6, table.DefaultLimits())
	before := m.meta
	m.loadErr = errors.New("block load failed")

	_, cmd := m.Update(scannedMsg{res: table.ScanResult{
		Snapshot: table.Snapshot{Rows: 999, Indexing: true},
		Done:     false,
	}})
	if cmd != nil {
		t.Fatal("scannedMsg scheduled more work after loadErr")
	}
	if m.meta.Rows != before.Rows {
		t.Fatalf("scannedMsg changed rows after loadErr to %d, want %d", m.meta.Rows, before.Rows)
	}
}

func TestLazyModelPopupSurvivesEviction(t *testing.T) {
	longVal := "start-" + strings.Repeat("middle ", 39) + "ENDMARK"
	csv := "a,b\nx,\"" + longVal + "\"\n"
	m := newLoadedModel(t, csv, ',', false, 30, 8, table.DefaultLimits())
	m.moveTo(0, 1)
	m.handleKey(keyMsg("enter"))
	if !m.showCell {
		t.Fatal("popup did not open")
	}
	saved := m.cellValue
	if saved != longVal {
		t.Fatalf("cellValue = %q, want full original", saved)
	}
	m.cache.Clear()
	m.handleKey(keyMsg("G"))
	out := m.View()
	lines := assertScreen(t, out, 30, 8)
	plain := ansi.Strip(strings.Join(lines, "\n"))
	if !strings.Contains(plain, "ENDMARK") {
		t.Fatalf("popup lost value after eviction:\n%s", plain)
	}
	if m.cellValue != saved {
		t.Fatal("cellValue changed after eviction")
	}
	m.Update(tea.WindowSizeMsg{Width: 60, Height: 12})
	lines = assertScreen(t, m.View(), 60, 12)
	plain = ansi.Strip(strings.Join(lines, "\n"))
	if !strings.Contains(plain, "ENDMARK") {
		t.Fatalf("popup lost value after resize:\n%s", plain)
	}
	m.Update(tea.WindowSizeMsg{Width: 20, Height: 6})
	assertScreen(t, m.View(), 20, 6)
}

func TestLazyModelErrorAfterRowsReplacesView(t *testing.T) {
	var b strings.Builder
	b.WriteString("a,b\n")
	for i := 0; i < 128; i++ {
		fmt.Fprintf(&b, "r%d,x\n", i)
	}
	m := newModelWithLimits("", "t.csv", ',', false, table.DefaultLimits())
	t.Cleanup(m.Close)
	m.stdin = &errAfterReader{data: b.String(), err: errors.New("disk read failed")}
	m.termW, m.termH = 40, 10
	msg := m.Init()()
	opened, ok := msg.(openedMsg)
	if !ok {
		t.Fatalf("Init msg = %T, want openedMsg", msg)
	}
	if opened.err != nil {
		t.Fatalf("open err = %v", opened.err)
	}
	_, next := m.Update(opened)
	if m.loadErr != nil {
		t.Fatalf("unexpected early loadErr: %v", m.loadErr)
	}
	openedPlain := ansi.Strip(m.View())
	if !strings.Contains(openedPlain, "r0") {
		t.Fatalf("opened rows not visible:\n%s", openedPlain)
	}
	if strings.Contains(openedPlain, "Error") {
		t.Fatalf("error shown before scan failed:\n%s", openedPlain)
	}
	if next == nil {
		t.Fatal("no next scan command after opened")
	}
	scanMsg := next()
	if _, ok := scanMsg.(scannedMsg); !ok {
		t.Fatalf("next cmd msg = %T, want scannedMsg", scanMsg)
	}
	m.Update(scanMsg)
	if m.loadErr == nil {
		t.Fatal("expected loadErr after scan failure")
	}
	out := m.View()
	assertScreen(t, out, 40, 10)
	plain := ansi.Strip(out)
	flat := strings.Join(strings.Fields(plain), " ")
	for _, want := range []string{"Error", "disk read failed", "Press q to quit"} {
		if !strings.Contains(flat, want) {
			t.Fatalf("error view missing %q:\n%s", want, plain)
		}
	}
}

func TestLazyModelFinalWidthsAndDollarColumn(t *testing.T) {
	lim := table.DefaultLimits()
	lim.BlockMaxRows = 1
	lim.ScanBatchRows = 1
	lim.InitialScanRows = 1
	m := newModelWithLimits("", "t.csv", ',', false, lim)
	t.Cleanup(m.Close)
	m.stdin = strings.NewReader("a,b\nx,y\nwwwww,z,extra\n")
	m.termW, m.termH = 50, 10
	msg := m.Init()()
	opened, ok := msg.(openedMsg)
	if !ok {
		t.Fatalf("Init msg = %T, want openedMsg", msg)
	}
	if opened.err != nil || opened.res.Err != nil {
		t.Fatalf("open err = %v scan err = %v", opened.err, opened.res.Err)
	}
	_, next := m.Update(opened)
	if m.meta.Cols != 2 {
		t.Fatalf("provisional cols = %d, want 2", m.meta.Cols)
	}
	if !m.meta.Indexing {
		t.Fatal("expected indexing to be in progress")
	}
	submitGoto(t, m, "$", "")
	if m.col != 1 {
		t.Fatalf("$ during indexing col = %d, want 1", m.col)
	}
	if next == nil {
		t.Fatal("expected remaining scan command")
	}
	drainCommands(t, m, next)
	if m.meta.Indexing {
		t.Fatalf("still indexing: %+v", m.meta)
	}
	if m.meta.Cols != 3 {
		t.Fatalf("final cols = %d, want 3", m.meta.Cols)
	}
	if len(m.meta.Widths) != 3 || m.meta.Widths[0] != 5 {
		t.Fatalf("final widths = %v, want first width 5", m.meta.Widths)
	}
	submitGoto(t, m, "$", "")
	if m.col != 2 {
		t.Fatalf("$ after indexing col = %d, want 2", m.col)
	}
	if !strings.Contains(m.statusText(), "col 3/3") {
		t.Fatalf("status = %q, want col 3/3", m.statusText())
	}
	assertScreen(t, m.View(), 50, 10)
}

func TestLazyModelSearchErrorStaysInStatus(t *testing.T) {
	m := newLoadedModel(t, "a,b\nx,y\n", ',', false, 40, 10, table.DefaultLimits())
	m.query = "x"
	m.searchSeq++
	m.searchRunning = true
	m.Update(searchedMsg{seq: m.searchSeq, query: "x", err: errors.New("search boom")})
	if m.searchRunning {
		t.Fatal("searchRunning still true after error")
	}
	if m.loadErr != nil {
		t.Fatalf("search error became loadErr: %v", m.loadErr)
	}
	if m.hits != nil {
		t.Fatal("hits not cleared after search error")
	}
	plain := ansi.Strip(m.View())
	if !strings.Contains(plain, "x") || !strings.Contains(plain, "a") {
		t.Fatalf("table not rendered after search error:\n%s", plain)
	}
	status := m.statusText()
	if !strings.Contains(status, "search failed") || !strings.Contains(status, "search boom") {
		t.Fatalf("status = %q, want failure message", status)
	}
}

func TestLazyModelSpilledSearchNavigationAndFlags(t *testing.T) {
	lim := table.DefaultLimits()
	lim.HitMemBytes = 16
	csv := "id,name\n1,alpha beta\n2,gamma\n3,beta alpha\n4,BETA\n"
	m := newLoadedModel(t, csv, ',', false, 60, 12, lim)
	cmd := runSearch(t, m, "beta")
	if cmd == nil {
		t.Fatal("search returned nil command")
	}
	msg := cmd()
	if _, ok := msg.(searchedMsg); !ok {
		t.Fatalf("search msg = %T, want searchedMsg", msg)
	}
	_, next := m.Update(msg)
	if m.hits == nil || m.hits.InMemory() || !m.hitsSpilled {
		t.Fatal("expected spilled hit list")
	}
	if m.hitCount != 3 || m.hits.Count() != 3 {
		t.Fatalf("hit count = %d (cached %d), want 3", m.hits.Count(), m.hitCount)
	}
	if !strings.Contains(m.statusText(), "3 matches") {
		t.Fatalf("status = %q, want 3 matches", m.statusText())
	}
	// Clear the cache so the first match must load and flag its block.
	m.cache.Clear()
	drainCommands(t, m, next)
	if m.row != 0 || m.col != 1 {
		t.Fatalf("cursor after search = (%d,%d), want (0,1)", m.row, m.col)
	}
	if m.matchPending {
		t.Fatal("matchPending still true after first match")
	}
	if !m.isMatch(table.Pos{Row: 0, Col: 1}) {
		t.Fatal("first match not highlighted")
	}

	m.cache.Clear()
	_, next = m.Update(keyMsg("n"))
	drainCommands(t, m, next)
	if m.row != 2 || m.col != 1 {
		t.Fatalf("after n: cursor = (%d,%d), want (2,1)", m.row, m.col)
	}
	if !m.isMatch(table.Pos{Row: 2, Col: 1}) {
		t.Fatal("next match highlight not loaded")
	}

	_, next = m.Update(keyMsg("n"))
	drainCommands(t, m, next)
	if m.row != 3 || m.col != 1 {
		t.Fatalf("second n cursor = (%d,%d), want (3,1)", m.row, m.col)
	}
	_, next = m.Update(keyMsg("n"))
	drainCommands(t, m, next)
	if m.row != 0 || m.col != 1 {
		t.Fatalf("wrapping n cursor = (%d,%d), want (0,1)", m.row, m.col)
	}
	_, next = m.Update(keyMsg("N"))
	drainCommands(t, m, next)
	if m.row != 3 || m.col != 1 {
		t.Fatalf("wrapping N cursor = (%d,%d), want (3,1)", m.row, m.col)
	}

	oldHits := m.hits
	cmd = runSearch(t, m, "gamma")
	if m.hits != nil || m.hitCount != 0 || m.hitsSpilled {
		t.Fatal("old hits metadata not cleared when starting new search")
	}
	if _, err := oldHits.FlagsForRows(0, 10); err != nil {
		t.Fatalf("old hit list closed synchronously on UI goroutine: %v", err)
	}
	if m.isMatch(table.Pos{Row: 0, Col: 1}) {
		t.Fatal("old match highlight still present before new result")
	}
	if cmd == nil {
		t.Fatal("new search returned no command")
	}
	drainCommands(t, m, cmd)
	if _, err := oldHits.FlagsForRows(0, 10); err == nil {
		t.Fatal("old hit list not closed by cleanup command")
	}
	if m.hits == nil || m.hitCount != 1 {
		t.Fatalf("new search metadata: hits=%v count=%d, want 1", m.hits, m.hitCount)
	}
	if m.row != 1 || m.col != 1 {
		t.Fatalf("cursor after new search = (%d,%d), want (1,1)", m.row, m.col)
	}
	if !m.isMatch(table.Pos{Row: 1, Col: 1}) || m.isMatch(table.Pos{Row: 0, Col: 1}) {
		t.Fatal("highlights not replaced by new search")
	}
}

func TestLazyModelSearchErrorHitCleanupOffUI(t *testing.T) {
	m := newLoadedModel(t, "a,b\nx,y\n", ',', false, 40, 10, table.DefaultLimits())
	hits := table.NewHitList(16)
	if err := hits.Append(table.Pos{Row: 0, Col: 0}); err != nil {
		t.Fatal(err)
	}
	if err := hits.Append(table.Pos{Row: 1, Col: 1}); err != nil {
		t.Fatal(err)
	}
	m.query = "x"
	m.searchSeq++
	m.searchRunning = true
	_, cleanup := m.Update(searchedMsg{seq: m.searchSeq, query: "x", hits: hits, err: errors.New("search boom")})
	if cleanup == nil {
		t.Fatal("search error with hits did not return cleanup command")
	}
	if _, err := hits.FlagsForRows(0, 10); err != nil {
		t.Fatalf("error hits closed synchronously on UI goroutine: %v", err)
	}
	drainCommands(t, m, cleanup)
	if _, err := hits.FlagsForRows(0, 10); err == nil {
		t.Fatal("cleanup command did not close error hits")
	}
}

func TestLazyModelMetadataReadableDuringBlockedSpilledLookup(t *testing.T) {
	lim := table.DefaultLimits()
	lim.HitMemBytes = 16
	csv := "id,name\n1,alpha beta\n2,gamma\n3,beta alpha\n4,BETA\n"
	m := newLoadedModel(t, csv, ',', false, 60, 12, lim)
	cmd := runSearch(t, m, "beta")
	if cmd == nil {
		t.Fatal("search returned nil command")
	}
	msg := cmd()
	if _, ok := msg.(searchedMsg); !ok {
		t.Fatalf("search msg = %T, want searchedMsg", msg)
	}
	_, next := m.Update(msg)
	if m.hits == nil || !m.hitsSpilled || m.hitCount != 3 {
		t.Fatalf("metadata: hits=%v spilled=%v count=%d", m.hits, m.hitsSpilled, m.hitCount)
	}
	drainCommands(t, m, next)
	if m.matchPending {
		t.Fatal("matchPending still true after first match")
	}

	// Simulate a slow spilled lookup by wrapping the hit list so every
	// operation blocks until released. UI rendering and scheduling must not
	// call any hit-list method synchronously.
	release := make(chan struct{})
	m.hits = &blockingHits{inner: m.hits, release: release}

	type result struct {
		status   string
		view     string
		pending  bool
		keyCmd   tea.Cmd
		flagsCmd tea.Cmd
	}
	done := make(chan result, 1)
	go func() {
		status := m.statusText()
		view := ansi.Strip(m.View())
		_, keyCmd := m.Update(keyMsg("n"))
		pending := m.matchPending
		flagsCmd := m.ensureFlagsCmd()
		done <- result{status: status, view: view, pending: pending, keyCmd: keyCmd, flagsCmd: flagsCmd}
	}()

	var got result
	select {
	case got = <-done:
	case <-time.After(2 * time.Second):
		close(release)
		t.Fatal("View/Update blocked on hit list operation during spilled lookup")
	}
	close(release)

	if !strings.Contains(got.status, "3 matches") {
		t.Fatalf("status = %q, want 3 matches", got.status)
	}
	if !strings.Contains(got.view, "3 matches") {
		t.Fatalf("view missing status match count:\n%s", got.view)
	}
	if !got.pending || got.keyCmd == nil {
		t.Fatalf("n key: pending=%v cmd=%v, want scheduled spilled match", got.pending, got.keyCmd == nil)
	}
	if got.flagsCmd != nil {
		t.Fatal("ensureFlagsCmd returned a command while all visible blocks were flagged")
	}
}

func TestStdinEarlyRowsBeforeEOFThenFinalize(t *testing.T) {
	pr, pw := io.Pipe()
	m := newModelWithLimits("", "<stdin>", ',', false, table.DefaultLimits())
	m.stdin = pr
	m.termW, m.termH = 40, 10
	t.Cleanup(func() {
		m.Close()
		pw.Close()
	})

	var b strings.Builder
	b.WriteString("a,b\n")
	for i := 0; i < table.DefaultLimits().InitialScanRows; i++ {
		fmt.Fprintf(&b, "row%d,x\n", i)
	}
	written := make(chan error, 1)
	go func() { _, err := io.WriteString(pw, b.String()); written <- err }()

	msg := m.Init()()
	opened, ok := msg.(openedMsg)
	if !ok {
		t.Fatalf("Init msg = %T", msg)
	}
	if opened.err != nil || opened.res.Err != nil {
		t.Fatalf("open err = %v scan err = %v", opened.err, opened.res.Err)
	}
	_, nextCmd := m.Update(opened)
	if err := <-written; err != nil {
		t.Fatalf("write stdin: %v", err)
	}
	if !m.meta.Indexing || m.meta.Rows != table.DefaultLimits().InitialScanRows {
		t.Fatalf("early meta = %+v", m.meta)
	}
	plain := ansi.Strip(m.View())
	if !strings.Contains(plain, "row0") || !strings.Contains(plain, "indexing") {
		t.Fatalf("early view = %q", plain)
	}
	if err := pw.Close(); err != nil {
		t.Fatal(err)
	}
	drainCommands(t, m, nextCmd)
	if m.meta.Indexing || m.meta.Rows != table.DefaultLimits().InitialScanRows {
		t.Fatalf("final meta = %+v", m.meta)
	}
	plain = ansi.Strip(m.View())
	if !strings.Contains(plain, "row 1/128") {
		t.Fatalf("final view = %q", plain)
	}
}

func TestFileModelReportsProgressAndFinalizes(t *testing.T) {
	var b strings.Builder
	b.WriteString("a,b\n")
	for i := 0; i < 300; i++ {
		fmt.Fprintf(&b, "r%d,x\n", i)
	}
	path := filepath.Join(t.TempDir(), "data.csv")
	if err := os.WriteFile(path, []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	m := NewModel(path, "data.csv", 0, false)
	t.Cleanup(m.Close)
	m.termW, m.termH = 40, 10
	msg := m.Init()()
	opened, ok := msg.(openedMsg)
	if !ok {
		t.Fatalf("Init msg = %T, want openedMsg", msg)
	}
	if opened.err != nil || opened.res.Err != nil {
		t.Fatalf("open err = %v scan err = %v", opened.err, opened.res.Err)
	}
	_, next := m.Update(opened)
	if !m.meta.Indexing {
		t.Fatalf("meta not indexing: %+v", m.meta)
	}
	if m.meta.TotalBytes <= 0 {
		t.Fatalf("TotalBytes = %d, want > 0", m.meta.TotalBytes)
	}
	status := m.statusText()
	if !strings.Contains(status, "indexing") || !strings.Contains(status, "%") {
		t.Fatalf("status = %q, want indexing progress with %%", status)
	}
	drainCommands(t, m, next)
	if m.meta.Indexing || m.meta.Rows != 300 {
		t.Fatalf("final meta = %+v, want done with 300 rows", m.meta)
	}
	if !strings.Contains(m.statusText(), "row 1/300") {
		t.Fatalf("final status = %q, want row 1/300", m.statusText())
	}
	m.Close()
	m.Close()
	if res := m.store.Scan(1); !errors.Is(res.Err, table.ErrTableStoreClosed) {
		t.Fatalf("scan after close err = %v, want table.ErrTableStoreClosed", res.Err)
	}
	if _, err := m.store.LoadBlock(0); !errors.Is(err, table.ErrTableStoreClosed) {
		t.Fatalf("loadBlock after close err = %v, want table.ErrTableStoreClosed", err)
	}
	if _, err := m.store.Search(context.Background(), "r1", m.lim.HitMemBytes); !errors.Is(err, table.ErrTableStoreClosed) {
		t.Fatalf("search after close err = %v, want table.ErrTableStoreClosed", err)
	}
}

func TestModelCloseCancelsSearchAndCleansUp(t *testing.T) {
	t.Run("running search", func(t *testing.T) {
		m := newLoadedModel(t, "a,b\nx,y\n", ',', false, 40, 10, table.DefaultLimits())
		cmd := runSearch(t, m, "x")
		if cmd == nil {
			t.Fatal("search returned nil command")
		}
		if !m.searchRunning {
			t.Fatal("searchRunning not set before close")
		}
		m.Close()
		if !m.closed {
			t.Fatal("model not marked closed")
		}
		if m.hits != nil {
			t.Fatalf("hits = %v, want nil after close", m.hits)
		}
		if m.searchRunning {
			t.Fatal("searchRunning still true after close")
		}
		if res := m.store.Scan(1); !errors.Is(res.Err, table.ErrTableStoreClosed) {
			t.Fatalf("store scan err = %v, want table.ErrTableStoreClosed", res.Err)
		}
		m.Close()
	})
	t.Run("active hits", func(t *testing.T) {
		m := newLoadedModel(t, "a,b\nx,y\n", ',', false, 40, 10, table.DefaultLimits())
		cmd := runSearch(t, m, "x")
		if cmd == nil {
			t.Fatal("search returned nil command")
		}
		drainCommands(t, m, cmd)
		if m.hits == nil {
			t.Fatal("expected active hits before close")
		}
		m.Close()
		if !m.closed {
			t.Fatal("model not marked closed")
		}
		if m.hits != nil {
			t.Fatalf("hits = %v, want nil after close", m.hits)
		}
		m.Close()
	})
}

func TestStdinSearchAfterEOF(t *testing.T) {
	var b strings.Builder
	b.WriteString("a,b\n")
	for i := 0; i < 300; i++ {
		fmt.Fprintf(&b, "row%d,x\n", i)
	}
	m := newModelWithLimits("", "<stdin>", ',', false, table.DefaultLimits())
	t.Cleanup(m.Close)
	m.stdin = strings.NewReader(b.String())
	m.termW, m.termH = 40, 10
	msg := m.Init()()
	opened, ok := msg.(openedMsg)
	if !ok {
		t.Fatalf("Init msg = %T, want openedMsg", msg)
	}
	if opened.err != nil || opened.res.Err != nil {
		t.Fatalf("open err = %v scan err = %v", opened.err, opened.res.Err)
	}
	_, next := m.Update(opened)
	drainCommands(t, m, next)
	if m.meta.Indexing || m.meta.Rows != 300 {
		t.Fatalf("final meta = %+v, want done with 300 rows", m.meta)
	}
	cmd := runSearch(t, m, "row127")
	if cmd == nil {
		t.Fatal("search returned nil command")
	}
	drainCommands(t, m, cmd)
	if m.hitCount != 1 || m.hits == nil || m.hits.Count() != 1 {
		t.Fatalf("hit count = %d (hits=%v), want 1", m.hitCount, m.hits)
	}
	if m.row != 127 || m.col != 0 {
		t.Fatalf("cursor after search = (%d,%d), want (127,0)", m.row, m.col)
	}
}

func TestFinishModelClosesResourcesOnErrorExit(t *testing.T) {
	setup := func(t *testing.T) (*Model, *table.HitList) {
		t.Helper()
		m := newModelWithLimits("", "t.csv", ',', false, table.DefaultLimits())
		m.stdin = strings.NewReader("a,b\n1,2\n")
		msg := m.Init()()
		opened, ok := msg.(openedMsg)
		if !ok || opened.err != nil {
			t.Fatalf("Init msg = %#v (ok=%v)", msg, ok)
		}
		m.Update(opened)
		hits := table.NewHitList(16)
		if err := hits.Append(table.Pos{Row: 0, Col: 0}); err != nil {
			t.Fatal(err)
		}
		if err := hits.Append(table.Pos{Row: 1, Col: 1}); err != nil {
			t.Fatal(err)
		}
		m.hits = hits
		m.hitCount = 2
		m.hitsSpilled = true
		return m, hits
	}
	checkClosed := func(t *testing.T, m *Model, hits *table.HitList) {
		t.Helper()
		if !m.closed {
			t.Fatal("model not marked closed")
		}
		if res := m.store.Scan(1); !errors.Is(res.Err, table.ErrTableStoreClosed) {
			t.Fatalf("store scan err = %v, want table.ErrTableStoreClosed", res.Err)
		}
		if _, err := hits.FlagsForRows(0, 10); err == nil {
			t.Fatal("hit spill file not closed")
		}
	}
	t.Run("program run error", func(t *testing.T) {
		m, hits := setup(t)
		var stderr bytes.Buffer
		code := FinishModel(m, m, errors.New("run boom"), &stderr)
		if code != 1 {
			t.Fatalf("code = %d, want 1", code)
		}
		checkClosed(t, m, hits)
		if !strings.Contains(stderr.String(), "run boom") {
			t.Fatalf("stderr = %q, want run error", stderr.String())
		}
	})
	t.Run("model load error", func(t *testing.T) {
		m, hits := setup(t)
		m.loadErr = errors.New("scan boom")
		var stderr bytes.Buffer
		code := FinishModel(m, m, nil, &stderr)
		if code != 1 {
			t.Fatalf("code = %d, want 1", code)
		}
		checkClosed(t, m, hits)
		if !strings.Contains(stderr.String(), "scan boom") {
			t.Fatalf("stderr = %q, want load error", stderr.String())
		}
	})
	t.Run("clean exit", func(t *testing.T) {
		m, hits := setup(t)
		var stderr bytes.Buffer
		code := FinishModel(m, m, nil, &stderr)
		if code != 0 {
			t.Fatalf("code = %d, want 0", code)
		}
		checkClosed(t, m, hits)
		if stderr.Len() != 0 {
			t.Fatalf("stderr = %q, want empty", stderr.String())
		}
	})
}
