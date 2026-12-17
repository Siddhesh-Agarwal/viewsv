# Lazy Loading Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Open CSV/TSV files and piped stdin of any size with bounded memory and a fast first screen, using one lazy backend for every input.

**Architecture:** A sequential background scanner streams the source into sparse block checkpoints, final row/column metadata, and column widths while the UI reads only a bounded LRU cache of parsed blocks. Search streams the source into an exact in-memory-or-spilled hit list after indexing completes. The Bubble Tea model drives bounded scan batches, block loads, hit lookups, and cleanup through commands so the UI goroutine never does disk I/O.

**Tech Stack:** Go 1.24.2, existing Go stdlib plus Bubble Tea, Bubbles, Lip Gloss, runewidth. No new dependencies.

**Spec:** `docs/superpowers/specs/2026-12-17-lazy-loading-design.md`

## Global Constraints

- One lazy backend for every input; no file-size threshold or eager fallback path.
- A single CSV record or cell must fit in memory; file size and row count are unbounded. Do not retain all rows or all search matches when budgets are exceeded.
- No disk I/O, temp-file management, or blocking work in `View` or on the UI goroutine; all source, spill, scan, block, and search lookups that touch disk run in commands.
- Preserve CLI flags, keybindings, delimiter resolution, CSV options (`FieldsPerRecord = -1`, `LazyQuotes = true`), BOM handling, ragged-row padding, sanitization, truncation, wrapping, search case rules, stale-result checks, `/dev/tty` input wiring, and screen-width invariants.
- Regular files are snapshotted at open; piped stdin streams into a temp file under `TMPDIR`. Temp files are unlinked immediately where supported and closed/removed on quit, error, and search replacement.
- `G` and search submission are unavailable while indexing; cursor/page movement clamps to published rows; provisional widths and column count are replaced once when indexing completes.
- Use `go vet ./...`, `go test ./...`, and `go test -race ./...` as verification commands.

## Review Focus

- Piped stdin while the writer is still open: initial rows must render without waiting for EOF, and the current end of available bytes must never be mistaken for final EOF.
- Quoted fields with embedded newlines, CRLF, blank lines, and a UTF-8 BOM split across blocks: reloading a block from its checkpoint must produce the exact same rows and offsets as the scan.
- Ragged rows discovered after the initial batch: provisional columns/widths must be replaced exactly once at completion, and `$` must land on the final last column.
- Malformed data or I/O failure discovered after rows are already visible: the existing error view must replace the table cleanly with no panic.
- Cache eviction while the cell popup is open or search is active: popup value and search highlights/navigation must keep working as blocks reload.

## File Structure

- Create `source.go`, `source_test.go`: temp files, regular-file/stdin input backing, random access plus sequential stream.
- Create `index.go`, `index_test.go`: spillable sparse block checkpoint index.
- Create `store.go`, `store_test.go`: streaming CSV scanner, table metadata snapshots, block reads, source search entry point.
- Create `hits.go`, `hits_test.go`: exact in-memory/spilled sorted hit list and match queries.
- Create `cache.go`, `cache_test.go`: bounded LRU cache of parsed blocks with per-search highlight flags.
- Modify `parse.go`: shared width helper and exported-to-package sniff sample constant.
- Modify `search.go`: shared case/match helpers and streamed search implementation hooks (keep `searchGrid` as oracle).
- Modify `model.go`, `view.go`, `overlay.go`, `main.go`: lazy UI integration, loading/indexing/search commands, cleanup, placeholders, status.
- Modify `model_test.go`, `view_test.go`, `overlay_test.go`, `search_test.go`, add lazy UI tests: migrate existing helpers/tests and cover new states.
- Modify `README.md`: replace the whole-file limit with lazy-loading and temp-file notes.

---

### Task 1: Input Sources and Temp Files

**Files:**
- Create: `source.go`
- Create: `source_test.go`

**Interfaces:**
- Consumes: nothing.
- Produces:
```go
type tempFile struct {
    *os.File
    path string // non-empty only if unlink-on-open failed
}
func newTempFile(pattern string) (*tempFile, error)
func (t *tempFile) Close() error // idempotent: close, then remove path if set

type input struct {
    file   *os.File   // regular input file or temp backing file
    size   int64      // snapshot size; -1 when unknown (stdin)
    stream io.Reader  // regular: SectionReader; stdin: TeeReader into backing file
    temp   *tempFile  // non-nil only for stdin backing
}
func openFileInput(path string) (*input, error)
func newStdinInput(r io.Reader) (*input, error) // nil r means os.Stdin
func (in *input) ReadAt(p []byte, off int64) (int, error)
func (in *input) Size() (int64, bool) // ok=false when size unknown
func (in *input) Close() error        // idempotent, closes temp/backing file
```

- [ ] **Step 1: Write failing source tests**

Create `source_test.go` with:
```go
func TestOpenFileInputReadsRangeAndStream(t *testing.T) {
    path := filepath.Join(t.TempDir(), "data.csv")
    if err := os.WriteFile(path, []byte("a,b\n1,2\n"), 0o600); err != nil { t.Fatal(err) }
    in, err := openFileInput(path)
    if err != nil { t.Fatal(err) }
    defer in.Close()
    if size, ok := in.Size(); !ok || size != 8 { t.Fatalf("size=(%d,%v), want (8,true)", size, ok) }
    buf := make([]byte, 3)
    if _, err := in.ReadAt(buf, 4); err != nil || string(buf) != "1,2" {
        t.Fatalf("ReadAt = %q, %v; want 1,2", buf, err)
    }
    all, err := io.ReadAll(in.stream)
    if err != nil || string(all) != "a,b\n1,2\n" { t.Fatalf("stream = %q, %v", all, err) }
}
```
Also add:
- `TestStdinInputSpoolsForRandomAccess`: create with `strings.NewReader("a,b\n1,2\n")`; assert `Size()` returns `ok=false`; `io.ReadAll(in.stream)` equals input; then `ReadAt(buf,4)` equals `"1,2"`; `Close` twice returns nil.
- `TestTempFileCloseRemovesFile`: call `newTempFile("viewsv-test-*")`, write bytes, close twice; close returns nil both times.
- `TestOpenFileInputMissing`: missing path returns an error.

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./... -run 'TestOpenFileInput|TestStdinInput|TestTempFile'`
Expected: FAIL to build with undefined `tempFile`, `openFileInput`, `newStdinInput`, etc.

- [ ] **Step 3: Implement `source.go`**

Implement the interfaces above. `newTempFile` uses `os.CreateTemp("", pattern)`, then immediately `os.Remove(name)`; only store `path` when remove fails. `newStdinInput` creates a temp file, sets `stream = io.TeeReader(r, t.File)` and `size = -1`. `openFileInput` stats the opened file, stores snapshot size, and sets `stream = io.NewSectionReader(f, 0, size)`. `Close` uses a close guard so repeated calls return nil; `input.Close` closes `temp` when present, otherwise `file`.

- [ ] **Step 4: Run tests and existing suite**

Run: `go test ./...`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add source.go source_test.go
git commit -m "feat: add file and spooled stdin input sources"
```

---

### Task 2: Spillable Checkpoint Index

**Files:**
- Create: `index.go`
- Create: `index_test.go`

**Interfaces:**
- Consumes: `tempFile`, `newTempFile` from Task 1.
- Produces:
```go
type blockRef struct {
    StartRow int
    Rows     int
    Offset   int64 // absolute byte offset in backing file at block's first record
}
const blockRefRecordSize = 24 // little-endian int64 startRow, rows, offset
type checkpointIndex struct { /* memory slice or temp file, count, mutex */ }
func newCheckpointIndex(memLimit int) *checkpointIndex
func (ix *checkpointIndex) append(ref blockRef) error
func (ix *checkpointIndex) lookup(row int) (blockRef, bool, error)
func (ix *checkpointIndex) count() int
func (ix *checkpointIndex) close() error
```

- [ ] **Step 1: Write failing index tests**

Create `index_test.go` with:
```go
func TestCheckpointIndexSpillsAndBinarySearches(t *testing.T) {
    ix := newCheckpointIndex(48) // room for two blockRefs
    refs := []blockRef{{0, 2, 10}, {2, 1, 20}, {3, 3, 30}, {6, 2, 40}, {8, 1, 50}}
    for _, ref := range refs {
        if err := ix.append(ref); err != nil { t.Fatal(err) }
    }
    defer ix.close()
    if ix.count() != len(refs) { t.Fatalf("count=%d", ix.count()) }
    for row := 0; row < 9; row++ {
        got, ok, err := ix.lookup(row)
        if err != nil || !ok { t.Fatalf("lookup(%d) = %+v,%v,%v", row, got, ok, err) }
        // assert row in [got.StartRow, got.StartRow+got.Rows) and matches the expected ref
    }
    if _, ok, err := ix.lookup(9); err != nil || ok { t.Fatalf("lookup past end = ok:%v err:%v", ok, err) }
}
```
Add:
- `TestCheckpointIndexMemoryLookup`: same refs with a large limit; verify boundaries and lookup before first entry (`lookup(-1)` returns false; or start refs at row 2 and lookup 0 false).
- `TestCheckpointIndexClosedErrors`: after `close`, `append` and `lookup` return errors and `close` is idempotent.

- [ ] **Step 2: Run failing tests**

Run: `go test ./... -run TestCheckpointIndex`
Expected: FAIL to build with undefined checkpoint types.

- [ ] **Step 3: Implement `index.go`**

Keep entries in a slice while `(len+1)*blockRefRecordSize <= memLimit`; otherwise create a `tempFile` (`viewsv-index-*`), write existing + new entries as 24-byte little-endian records, clear the slice, and append subsequent records to the file. `lookup` returns false for rows before the first entry; in-memory uses `sort.Search` for the last `StartRow <= row`; spilled binary-searches `count` fixed records with `ReadAt` and verifies `row < StartRow+Rows`. Guard methods with a mutex and reject calls after close.

- [ ] **Step 4: Run tests**

Run: `go test ./... -run TestCheckpointIndex && go test ./...`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add index.go index_test.go
git commit -m "feat: add spillable block checkpoint index"
```

---

### Task 3: Streaming Table Store

**Files:**
- Create: `store.go`
- Create: `store_test.go`
- Modify: `parse.go` (add `sniffSampleBytes`, `widthsFor`)
- Modify: `view.go` (`columnWidths` delegates to `widthsFor`)

**Interfaces:**
- Consumes: `input`, `openFileInput`, `newStdinInput`; `blockRef`, `newCheckpointIndex`.
- Produces:
```go
const sniffSampleBytes = 64 * 1024

type limits struct {
    initialScanRows    int // 128
    scanBatchRows      int // 512
    blockMaxRows       int // 128
    blockMaxBytes      int // 1 << 20
    cacheBytes         int // 16 << 20
    checkpointMemBytes int // 1 << 20
    hitMemBytes        int // 1 << 20
}
func defaultLimits() limits

type tableOptions struct {
    file      string    // path; empty means stdin
    filename  string    // display name for errors
    delimiter rune      // explicit override or 0
    noHeader  bool
    limits    limits
    stdin     io.Reader // nil means os.Stdin
}
type tableSnapshot struct {
    Header       []string // display header padded/generated for Cols
    Cols         int
    Widths       []int
    Rows         int      // published known rows; exact when Indexing is false
    Indexing     bool
    IndexedBytes int64
    TotalBytes   int64    // -1 when unknown (stdin)
}
type dataBlock struct {
    Ref  blockRef
    Rows [][]string // raw records; missing fields read as empty
}
type scanResult struct {
    Blocks   []dataBlock // blocks completed during this scan call
    Snapshot tableSnapshot
    Done     bool
    Err      error
}
type tableStore struct { /* source, scanner, metadata, index, mutex, closed */ }
func openTable(opts tableOptions) (*tableStore, error)
func (s *tableStore) scan(maxRows int) scanResult
func (s *tableStore) loadBlock(row int) (dataBlock, error)
func (s *tableStore) close() error
func widthsFor(header []string, rows [][]string, cols, maxWidth int) []int
```

- [ ] **Step 1: Write failing store tests**

Create `store_test.go`. Use helpers:
```go
func mustOpenStore(t *testing.T, csv string, noHeader bool, lim limits) *tableStore {
    t.Helper()
    st, err := openTable(tableOptions{
        filename: "t.csv", delimiter: ',', noHeader: noHeader,
        limits: lim, stdin: strings.NewReader(csv),
    })
    if err != nil { t.Fatal(err) }
    t.Cleanup(func() { st.close() })
    return st
}

func drainStore(t *testing.T, st *tableStore, lim limits) (blocks []dataBlock, final tableSnapshot) {
    t.Helper()
    for {
        res := st.scan(lim.scanBatchRows)
        if res.Err != nil { t.Fatal(res.Err) }
        blocks = append(blocks, res.Blocks...)
        final = res.Snapshot
        if res.Done { return blocks, final }
    }
}
```
Add these tests:
- `TestWidthsForMatchesColumnWidths`: table cases from `TestColumnWidths`; compare `widthsFor(g.Header, g.Rows, g.Cols, maxColWidth)` with `columnWidths(g, maxColWidth)`.
- `TestStoreScanMatchesEagerParser`: table fixtures mirroring `TestParseCSV` plus BOM+CRLF+blank-lines (`"\xef\xbb\xbfa,b\r\n\r\n1,2\r\n\"x\r\ny\",3\r\n"`) and delimiter cases; set `lim.blockMaxRows=2`, `lim.scanBatchRows=3`, `lim.blockMaxBytes=13`, `lim.checkpointMemBytes=24`; drain; reconstruct rows padded to final `Cols`; assert final `Header`, `Cols`, row values, and `Widths` equal `parseCSV` + `columnWidths` oracle. Include `noHeader` fixture. For delimiter cases use explicit comma/tab/semicolon/pipe where needed, plus one unknown-extension sniff case using `openTable(tableOptions{filename:"data.txt", limits:lim, stdin:strings.NewReader("a;b\n1;2\n")})` and checking the parsed two columns.
- `TestStoreProvisionalThenFinalLayout`:
```go
lim := defaultLimits()
lim.blockMaxRows, lim.scanBatchRows = 1, 1
st := mustOpenStore(t, "a,b\nx,y\nwwwww,z,extra\n", false, lim)
res := st.scan(1)
if res.Done || res.Snapshot.Rows != 1 || res.Snapshot.Cols != 2 ||
    len(res.Snapshot.Widths) != 2 || res.Snapshot.Widths[0] != 1 {
    t.Fatalf("provisional = done:%v %+v", res.Done, res.Snapshot)
}
_, final := drainStore(t, st, lim)
if final.Indexing || final.Rows != 2 || final.Cols != 3 || final.Widths[0] != 5 {
    t.Fatalf("final = %+v", final)
}
```
- `TestStoreReloadsBlocksWithQuotedNewlinesBOMAndRaggedRows`: small limits (`blockMaxRows=2`, `blockMaxBytes=12`, `checkpointMemBytes=24`); fixture `"\xef\xbb\xbfa,b\r\n\"line1\r\nline2\",x\r\n3\r\n4,5,6\r\n"`; drain; for every row `0..Rows-1` call `loadBlock(row)`, assert the returned block contains the row and the record equals the corresponding eager-parsed row. Assert a row >= `Rows` returns an error.
- `TestStoreSingleOversizedRowIsItsOwnBlock`: `blockMaxRows=50`, `blockMaxBytes=1`, CSV with 3 rows; drain and assert 3 blocks of one row each with all rows preserved.
- `TestStoreScanDoesNotWaitForEOF`: use `io.Pipe` with explicit comma delimiter and `blockMaxRows=1`; write only `"a,b\n1,2\n"` while keeping the pipe open; call `openTable` then `scan(1)` from a goroutine and assert it returns `Done=false` with one block without waiting for write-end close; close writer and next scan reaches EOF/done.
- `TestStoreEmptyHeaderOnlyAndErrors`: empty and `"a,b\n"` snapshots; header-only has `Cols=2`, `Rows=0`, `Indexing=false`; read-error source returning header+one row then `errors.New("disk read failed")` causes first scan to publish rows, later scan `Err` to contain `"disk read failed"`; malformed header returns an error from `openTable`. Test closed store `scan`/`loadBlock` errors and idempotent close.
- `TestStoreFileSourceSnapshot`: write temp `.tsv` file, open with `file: path, filename: "data.tsv"` and no delimiter override; drain and confirm tab-split values (extension resolution); truncate file afterward and assert `loadBlock` returns an error.

- [ ] **Step 2: Run failing tests**

Run: `go test ./... -run 'TestWidthsFor|TestStore'`
Expected: FAIL to build with undefined store types and `widthsFor`.

- [ ] **Step 3: Implement width helper and store**

- In `parse.go`, replace the local sample constant in `sniffDelimiter` with `sniffSampleBytes = 64 * 1024`. Add `widthsFor` matching `columnWidths` semantics (sanitized display width, cap at `maxWidth`, minimum 1). In `view.go`, make `columnWidths` call `widthsFor(g.Header, g.Rows, g.Cols, maxWidth)`.
- Implement `openTable`:
  - Open `openFileInput(opts.file)` or `newStdinInput(opts.stdin)`; snapshot `TotalBytes = file size` or `-1`.
  - Wrap stream in `bufio.NewReaderSize(stream, sniffSampleBytes+1)`. Peek 3 bytes; if UTF-8 BOM, `Discard(3)` and set `baseOffset=3`.
  - Resolve delimiter: override, else `delimiterFromFilename(opts.file)`, else `Peek(sniffSampleBytes)` (accept `io.EOF` with data) and call `sniffDelimiter(sample)`.
  - Create `csv.NewReader(br)` with resolved delimiter, `FieldsPerRecord = -1`, `LazyQuotes = true`. If `!noHeader`, read first record as header (EOF means empty file, no error). Record next offset as `baseOffset + cr.InputOffset()`; for `noHeader`, block start offset is `baseOffset`. Wrap header parse errors as `fmt.Errorf("%s: parse CSV: %w", displayName, err)`.
  - Initialize running/final widths and `colsFinal` from raw header (or zero for noHeader), creating `checkpointIndex` with `opts.limits.checkpointMemBytes`.
- Implement `scan(maxRows)`:
  - Return `Err` if closed or `maxRows <= 0`.
  - Keep the same `csv.Reader` across calls. Read up to `maxRows` data rows. For each row: track row start offset (`nextOffset`), per-row byte delta, global max cols and running capped widths (initialize new column widths from header cell or generated column label for noHeader), and append to current block. Close a block when it reaches `blockMaxRows`, when adding the next row would exceed `blockMaxBytes` and the block is non-empty (the new row starts the next block), or at EOF for a partial block. On closure, append `blockRef` to the checkpoint index and a padded-copy `dataBlock` to result blocks, increment `Rows` published. The block size estimate for limits uses the row byte delta from `InputOffset`.
  - On EOF: close any partial block, set `Indexing=false`; final snapshot uses `colsFinal`, final widths, exact `Rows`, padded/generated display header. If an error occurs reading (not EOF), close partial state as needed, return `Err` wrapped as `parse CSV` when it comes from CSV, otherwise return underlying wrapped error with `"reading stdin"` when source is stdin.
  - On first `scan` call that does not reach EOF: compute provisional `Cols`/`Widths`/display `Header` from the header plus all rows parsed in that first call (use `widthsFor` with a temporary header/rows slice), and freeze them until completion. Published `Rows` is the total rows in completed blocks/checkpoints (not unfinished current block).
  - Snapshot copies `Header` and `Widths` slices; `IndexedBytes = baseOffset + cr.InputOffset()` (clamped to size when known); `TotalBytes` as opened.
- Implement `loadBlock(row)`: lookup `blockRef` via index; return error if closed/missing; parse from backing file using `io.NewSectionReader(in.file, ref.Offset, maxLimit)` and a fresh `csv.Reader` with the store delimiter/options; read exactly `ref.Rows` records, error on early EOF/parse/read failure, return `dataBlock{Ref: ref, Rows: rows}`. Do not touch the scan reader.
- Implement `close` idempotently: mark closed, close checkpoint index and input; take care that concurrent scan/load operations see errors rather than racing on mutable fields (mutex guards metadata/index access; parsing uses immutable file pointer).

- [ ] **Step 4: Run targeted and full tests**

Run: `go test ./... -run 'TestWidthsFor|TestStore|TestColumnWidths|TestParseCSV|TestSniffDelimiter' && go test ./...`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add parse.go view.go store.go store_test.go
git commit -m "feat: add streaming table store with lazy block reads"
```

---

### Task 4: Spillable Hit Lists and Streamed Search

**Files:**
- Create: `hits.go`
- Create: `hits_test.go`
- Modify: `search.go` (shared match helper; store search method)
- Modify: `parse.go` only if shared BOM skip helper is needed

**Interfaces:**
- Consumes: `Pos`, `isCaseSensitiveQuery`, `tableStore`, `tempFile`.
- Produces:
```go
const hitRecordSize = 16 // little-endian int64 row, col
type hitList struct { /* memory slice or temp file, count, mutex, closed */ }
func newHitList(memLimit int) *hitList
func (h *hitList) append(pos Pos) error
func (h *hitList) count() int
func (h *hitList) inMemory() bool
func (h *hitList) firstFrom(row, col int) (Pos, bool, error)
func (h *hitList) nextFrom(row, col int) (Pos, bool, error)
func (h *hitList) prevFrom(row, col int) (Pos, bool, error)
func (h *hitList) flagsForRows(startRow, endRow int) (map[Pos]struct{}, error)
func (h *hitList) close() error
func (s *tableStore) search(ctx context.Context, query string, memLimit int) (*hitList, error)
```

- [ ] **Step 1: Write failing hit and search tests**

Create `hits_test.go` with:
- `TestHitListQueriesMemoryAndSpilled`: use hits `[]Pos{{0,1},{0,3},{2,0}}`; run the exact cases from `TestMatchNavigation` against `firstFrom`, `nextFrom`, `prevFrom` for `newHitList(1<<20)` and `newHitList(32)`; assert the spilled list reports `inMemory()==false`; assert `flagsForRows(0,1)` returns `{0,1},{0,3}`, `flagsForRows(0,3)` all three, `flagsForRows(3,5)` empty, and `count()==3` in both modes.
- `TestHitListCloseRejectsOperations`: close then assert `append`, `firstFrom`, `flagsForRows` return errors and `close` is idempotent.
- `TestStoreSearchMatchesGridOracle`: load stores from CSV fixtures matching `TestSearchGrid` plus ragged/noHeader/embedded-newline cases (using Task 3 helpers); for each query compare `searchGrid(parseCSV oracle)` hits with the stored search's `flagsForRows(0, rows+1)` set and `count`; test both `hitMemBytes` large and tiny (`32`) so spill is exercised.
- `TestStoreSearchExactCountWhileSpilled`: CSV of 10 rows × 2 columns all containing `"x"`; search `"x"` with limit `32`; assert `count()==20`, `inMemory()==false`, `flagsForRows(0,10)` has 20 positions, and `firstFrom/nextFrom/prevFrom` wrap.
- `TestStoreSearchCancelAndGate`: canceled context returns `context.Canceled` with nil list; searching before `scan` reaches EOF returns an error; empty query returns an empty in-memory list with count 0.

- [ ] **Step 2: Run failing tests**

Run: `go test ./... -run 'TestHitList|TestStoreSearch'`
Expected: FAIL to build with undefined hitList/search.

- [ ] **Step 3: Implement hitList and search**

- In `search.go`, keep `Pos`, `isCaseSensitiveQuery`, `searchGrid`, and `firstMatchFrom/nextMatch/prevMatch` for the oracle/tests; factor a `cellMatches(value, query string, sensitive bool) bool` helper used by both `searchGrid` and streamed search.
- Implement `hitList` in `hits.go`: memory slice while `(len+1)*hitRecordSize <= memLimit`; when exceeding, create a `tempFile("viewsv-hits-*")`, write existing+new records as fixed 16-byte little-endian row/col records, clear memory, and append later hits to the file. All lookup methods operate on index count with binary search over a `posAt(i) (Pos, error)` helper (memory or `ReadAt`), implementing exact existing wrap semantics:
  - `firstFrom`: first `Pos >= (row,col)`, wrapping to index 0.
  - `nextFrom`: first `Pos > (row,col)` in row-major order, wrapping to index 0.
  - `prevFrom`: last `Pos < (row,col)`, wrapping to last index.
  - `flagsForRows`: all hits with `startRow <= Row < endRow` via lower-bound plus sequential `posAt`; returns nil map for empty ranges.
  - Guard with mutex; closed list returns errors.
- Implement `(*tableStore).search(ctx, query, memLimit)`:
  - If `query == ""`, return `newHitList(memLimit), nil` without scanning.
  - Verify store not closed and index complete (otherwise return an error); copy file pointer, delimiter, noHeader, display metadata under lock; do not hold the lock during the scan.
  - Open a fresh sequential reader over backing file (skip UTF-8 BOM), create csv.Reader with same options. If `!noHeader`, read and discard the header record. Iterate records with row index starting 0; for each record check fields `c < len(row)` using `cellMatches`; append `Pos{Row: row, Col: c}` to a new hitList. Check `ctx.Err()` before each row and return `context.Canceled`/ctx error after closing the list. Return the completed list; on any read/parse/spill error close list and return error.

- [ ] **Step 4: Run tests and full suite**

Run: `go test ./... -run 'TestHitList|TestStoreSearch|TestSearchGrid|TestMatchNavigation' && go test ./...`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add hits.go hits_test.go search.go
git commit -m "feat: add spillable hit list and streamed search"
```

---

### Task 5: Bounded Block Cache

**Files:**
- Create: `cache.go`
- Create: `cache_test.go`

**Interfaces:**
- Consumes: `dataBlock`, `Pos`.
- Produces:
```go
type cachedBlock struct {
    dataBlock
    bytes    int
    used     int64
    flagsSeq int
    flags    map[Pos]struct{}
}
type blockCache struct { /* map keyed by block StartRow, used bytes, budget, clock */ }
func blockDataBytes(b dataBlock) int // sum(len(cell)+16) + 24 per row
func newBlockCache(budget int) *blockCache
func (c *blockCache) add(b dataBlock) *cachedBlock
func (c *blockCache) lookup(row int) *cachedBlock // finds containing block and updates LRU clock
func (c *blockCache) setFlags(startRow, seq int, flags map[Pos]struct{})
func (c *blockCache) clearFlags()
func (c *blockCache) clear()
func (c *blockCache) visibleBlocks(startRow, endRow int) []*cachedBlock
func (c *blockCache) allBlocks() []*cachedBlock
```

- [ ] **Step 1: Write failing cache tests**

Create `cache_test.go`:
- `TestBlockCacheLookupAndLRUEviction`: blocks `{0, rows 0-1}`, `{2, rows 2-3}`, `{4, rows 4-5}`; budget = size(first two); add first two; lookup(0) to refresh first; add third; assert second was evicted, first and third remain, used bytes <= budget.
- `TestBlockCacheOversizedBlockRetained`: add a block larger than the entire budget, then a second block also larger than the budget; assert the most recently added block remains queryable, the first is evicted, and no panic occurs.
- `TestBlockCacheFlagsAndVisibleBlocks`: set flags for block start 0 with seq 2; assert lookup(0).flagsSeq==2 and flag map present; `visibleBlocks(0,3)` returns intersecting blocks; `allBlocks` returns every cached block; `clearFlags` resets seq/map; `clear` empties cache; `visibleBlocks` excludes blocks outside range.
- `TestBlockDataBytesFormula`: small block with known cells asserts `len(cell)+16` per cell and `24` per row.

- [ ] **Step 2: Run failing tests**

Run: `go test ./... -run TestBlockCache`
Expected: FAIL to build with undefined cache types.

- [ ] **Step 3: Implement `cache.go`**

`lookup(row)` finds the cached block where `StartRow <= row < StartRow+Rows` and updates `used`. `add` replaces any block with same `StartRow`, increments clock, then evicts least-recently-used blocks while `usedBytes > budget` and more than one block exists; the just-added block is never evicted. `setFlags` updates matching block if present; `clearFlags` resets all flags/seq; `clear` resets map/used. `visibleBlocks` returns blocks intersecting `[startRow, endRow)`.

- [ ] **Step 4: Run tests**

Run: `go test ./... -run TestBlockCache && go test ./...`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add cache.go cache_test.go
git commit -m "feat: add bounded block cache with search flags"
```

---

### Task 6: Switch UI to Lazy Store

**Files:**
- Modify: `model.go`, `view.go`, `overlay.go`, `main.go`
- Modify: `model_test.go`, `view_test.go`, `overlay_test.go`, `search_test.go`
- Create: `lazy_ui_test.go`

**Interfaces:**
- Consumes: `tableStore`, `tableSnapshot`, `scanResult`, `limits`, `hitList`, `blockCache`, `openTable`.
- Produces (in `model.go`):
```go
type openedMsg struct { store *tableStore; res scanResult; err error }
func openTableCmd(opts tableOptions) tea.Cmd
type scannedMsg struct { res scanResult }
func scanCmd(store *tableStore, maxRows int) tea.Cmd
type blockMsg struct { row int; block dataBlock; err error }
func loadBlockCmd(store *tableStore, row int) tea.Cmd

type searchedMsg struct { seq int; query string; hits *hitList; err error }
func searchCmd(ctx context.Context, seq int, store *tableStore, query string, memLimit int) tea.Cmd
type matchKind int
const (matchFirst matchKind = iota; matchNext; matchPrev)
type matchMsg struct { seq int; kind matchKind; pos Pos; ok bool; err error }
func matchQueryCmd(hits *hitList, seq int, kind matchKind, row, col int) tea.Cmd
type flagsMsg struct { seq, startRow int; flags map[Pos]struct{}; err error }
func flagsQueryCmd(hits *hitList, seq, startRow, endRow int) tea.Cmd
func batch(cmds ...tea.Cmd) tea.Cmd // drops nils, returns single command directly, else tea.Batch

type Model struct {
    file, filename string
    delimiter rune
    noHeader bool
    lim limits
    stdin io.Reader

    store *tableStore
    meta tableSnapshot
    loaded bool
    loadErr error
    cache *blockCache
    pendingLoadRow int   // -1 when idle
    closed bool

    termW, termH int
    row, col, topRow, leftCol int

    input textinput.Model
    searching bool
    query string
    searchRunning bool
    searchSeq int
    searchCancel context.CancelFunc
    hits *hitList
    searchErr string
    matchPending bool
    pendingFlagsStart int // -1 when idle

    showHelp bool; helpScroll int
    showCell bool; cellScroll int; cellValue string
}
func newModel(file, filename string, delimiter rune, noHeader bool) *Model
func newModelWithLimits(file, filename string, delimiter rune, noHeader bool, lim limits) *Model
func (m *Model) Init() tea.Cmd
func (m *Model) close() // idempotent cleanup: cancel search, close hits/store, clear cache
```
- Model helper methods: `applyScan(res scanResult)`, `ensureLoadCmd() tea.Cmd`, `ensureFlagsCmd() tea.Cmd`, `cellAt(row, col int) (string, bool)`, `isMatch(pos Pos) bool`, `syncViewport()`, existing navigation helpers adapted, `indexingProgress(snap tableSnapshot) string`, updated `statusText()`.
- Existing methods retained: `startSearch`, `clearSearch`, `submitSearch`, `handleSearchInput`, `handleKey`, `openCellPopup`, `popupValueLines`, `dataLine`, `headerLine`, `tableView`, etc.

- [ ] **Step 1: Write new lazy UI tests (`lazy_ui_test.go`) and update test helpers**

Add test helper in existing test files:
```go
func newLoadedModel(t *testing.T, csv string, delim rune, noHeader bool, w, h int, lim limits) *Model {
    t.Helper()
    st, err := openTable(tableOptions{
        filename: "t.csv", delimiter: delim, noHeader: noHeader, limits: lim,
        stdin: strings.NewReader(csv),
    })
    if err != nil { t.Fatal(err) }
    var blocks []dataBlock
    var final tableSnapshot
    for {
        res := st.scan(lim.scanBatchRows)
        if res.Err != nil { t.Fatal(res.Err) }
        blocks = append(blocks, res.Blocks...)
        final = res.Snapshot
        if res.Done { break }
    }
    m := newModelWithLimits("", "t.csv", delim, noHeader, lim)
    m.store, m.loaded, m.meta = st, true, final
    for _, b := range blocks { m.cache.add(b) }
    m.termW, m.termH = w, h
    m.syncViewport()
    t.Cleanup(m.close)
    return m
}
```
- Replace `viewModelFromCSV` with `newLoadedModel(t, csv, ',', false, w, h, defaultLimits())`.
- Rewrite `makeSearchModel(g *Grid, w, h)` as a test adapter: encode `g` to CSV (header row when `g.HasHeader`, rows padded to `g.Cols`; when `!g.HasHeader` use `noHeader=true` and emit only rows) using `encoding/csv`, then call `newLoadedModel` with delimiter `,`; keep its signature so existing search/overlay tests compile, or update call sites as needed.
- Rewrite `makeNavModel`/`viewModelFromCSV` uses in model/view tests; update `TestEmptyAndHeaderOnlyViews` no-header case to call `newLoadedModel(t, "1,2\n3,4\n", ',', true, 50, 8, defaultLimits())` instead of mutating a grid.
- Update old tests that reference removed fields:
  - `m.matches`/`m.matchSet` checks become `m.hits != nil`, `m.hits.count()`, and `m.isMatch(Pos{...})`; for all-hits list use `m.hits.flagsForRows(0, m.meta.Rows+1)`.
  - `TestHelpKeepsSearchState` checks `m.hits.count()==1`.
  - `TestStaleSearchResultsIgnored`: submit second query, verify old `searchedMsg` is ignored and its hit list is closed (calling a method on it errors); current result sets count via `m.hits.count()`; clear leaves `m.hits==nil`.
  - `TestLoadingAndErrorViews`: construct empty loaded model via helper, set `m.loadErr` for error view.
  - `loadedMsg` no longer exists; all tests use the new helpers/commands.

Add tests in `lazy_ui_test.go`:
- `TestLazyModelInitialScreenAndIndexingGate`:
```go
var b strings.Builder
b.WriteString("a,b\n")
for i := 0; i < 300; i++ { fmt.Fprintf(&b, "r%d,x\n", i) }
m := newModelWithLimits("", "t.csv", ',', false, defaultLimits())
m.stdin = strings.NewReader(b.String())
m.termW, m.termH = 40, 10
cmd := m.Init()
msg := cmd()
opened, ok := msg.(openedMsg)
if !ok { t.Fatalf("Init msg = %T, want openedMsg", msg) }
_, next := m.Update(opened)
if !m.loaded || !m.meta.Indexing || m.meta.Rows == 0 { t.Fatalf("initial state: loaded=%v indexing=%v rows=%d", m.loaded, m.meta.Indexing, m.meta.Rows) }
if m.View() == m.loadingView(40, 10) { t.Fatal("still on loading view") }
if !strings.Contains(ansi.Strip(m.View()), "r0") || !strings.Contains(ansi.Strip(m.View()), "indexing") { t.Fatalf("initial view:\n%s", ansi.Strip(m.View())) }
m.handleKey(keyMsg("G"))
if m.row != 0 { t.Fatalf("G moved cursor during indexing to %d", m.row) }
m.handleKey(keyMsg("/"))
if m.searching { t.Fatal("search input opened during indexing") }
drainCommands(t, m, next) // helper below
if m.meta.Indexing || m.meta.Rows != 300 { t.Fatalf("final meta = %+v", m.meta) }
if !strings.Contains(ansi.Strip(m.View()), "row 1/300") { t.Fatalf("final status:\n%s", ansi.Strip(m.View())) }
m.handleKey(keyMsg("G"))
if m.row != 299 { t.Fatalf("G row=%d, want 299", m.row) }
m.handleKey(keyMsg("/"))
if !m.searching { t.Fatal("search did not open after indexing") }
```
  Add helper `drainCommands` that feeds commands into `m.Update` and recursively expands `tea.BatchMsg` (do not call a command twice; handle `tea.BatchMsg` directly without passing it to Update).
- `TestLazyModelPendingBlockPlaceholderAndReload`:
  - limits `blockMaxRows=1`, `scanBatchRows=8`, `cacheBytes=...`; load 40 rows fully while at top viewport; cache only initial visible blocks; use `m.Update(keyMsg("G"))` or `moveTo` + `ensureLoadCmd` to move to an indexed uncached last row; assert `View` keeps exact `w x h` and contains dim/blank placeholder `…` on the target row and status contains `loading`; returned load cmd when executed, fed to `Update`, replaces placeholder with row value, `pendingLoadRow==-1`, cache includes target block; screen width still exact. Test move back to row 0 reloads from checkpoint (not from scan).
- `TestLazyModelPopupSurvivesEviction`: loaded model with long cell; open popup; capture `cellValue`; call `m.cache.clear()`; scroll popup (`G`) and `View`; assert full value/end marker still visible and popup dimensions exact; resize works.
- `TestLazyModelErrorAfterRowsReplacesView`: custom `io.Reader` emits header + 128 rows then returns `errors.New("disk read failed")` on next read; explicit delimiter; Init opened rows visible; drain next scan command -> `loadErr`; `View` contains `"Error"`, `"disk read failed"`, `"Press q to quit"` with exact screen dimensions.
- `TestLazyModelFinalWidthsAndDollarColumn`: CSV `"a,b\nx,y\nwwwww,z,extra\n"` with `blockMaxRows=1`, `scanBatchRows=1`; first scan yields provisional `Cols=2`, `$` moves to col 1; drain remaining scans; final `Cols=3`, width[0]==5, `$` moves to col 2, status shows `col 3/3`.
- `TestLazyModelSearchErrorStaysInStatus`: on a loaded model, inject a `searchedMsg{seq:m.searchSeq+1, query:"x", err:errors.New("search boom")}` after setting `m.query="x"; m.searchSeq++`; Update -> table remains rendered, `searchRunning==false`, `statusText` contains `"search failed"` and `"search boom"`.
- `TestLazyModelSpilledSearchNavigationAndFlags`: newLoadedModel with `hitMemBytes=16` so second hit spills; CSV `"id,name\n1,alpha beta\n2,gamma\n3,beta alpha\n4,BETA\n"`; run search `"beta"` via `runSearch`; execute search command, `Update` result, assert `m.hits != nil && !m.hits.inMemory()`, `m.hits.count()==3`, status contains `"3 matches"`; drain returned commands (match + flags) -> cursor at `(0,1)` and `m.isMatch(Pos{Row:0,Col:1})`; press `n`, drain command -> cursor `(2,1)` and highlight loaded after block; press `N`, drain -> wraps correctly. Assert new search clears old hits/flags.
- Existing tests for resize/navigation/view/search/overlay must pass with equivalent assertions; add `t.Cleanup` where helpers own stores.

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./... -run 'TestLazyModel|TestSearchInteraction|TestView'`
Expected: FAIL to build because model still uses `grid/widths`, messages not defined, etc.

- [ ] **Step 3: Implement `model.go`**

Replace `grid`/`widths` with `store`, `meta`, `cache`, `lim`, `stdin`, pending fields, search fields, `cellValue`.

- `newModelWithLimits` initializes `lim`, `cache: newBlockCache(lim.cacheBytes)`, `stdin: os.Stdin`, `pendingLoadRow: -1`, `pendingFlagsStart: -1`, textinput settings. `newModel` calls it with `defaultLimits()`.
- `Init()` returns `openTableCmd(m.tableOptions())` where `tableOptions` uses `file: m.file, filename: m.filename, delimiter: m.delimiter, noHeader: m.noHeader, limits: m.lim, stdin: m.stdin`. `openTableCmd` opens store then calls `s.scan(opts.limits.initialScanRows)`; returns `openedMsg{store, res, err}` (open error only in `err`; scan errors in `res.Err`).
- `Update`:
  - `tea.WindowSizeMsg`: update sizes, clamp overlays, if loaded and no loadErr call `syncViewport`, return batch of `ensureLoadCmd`, `ensureFlagsCmd`.
  - `openedMsg`: if err set `loaded=true, loadErr=err`; else set `m.store=msg.store`, `loaded=true`, `applyScan(msg.res)`; if `res.Err!=nil` set `loadErr=res.Err`; else if `!res.Done` add `scanCmd(m.store, m.lim.scanBatchRows)` to commands; return batch(commands..., ensureLoadCmd, ensureFlagsCmd).
  - `scannedMsg`: apply; if `res.Err!=nil` set loadErr; else if `!res.Done` include next `scanCmd`; return batch(... ensureLoad/ensureFlags). Don't start another chain if already done.
  - `blockMsg`: clear `pendingLoadRow`; on error set `loadErr`; else add block to cache; if `hits` in memory attach flags for block rows immediately; return batch(ensureLoadCmd, ensureFlagsCmd).
  - `flagsMsg`: if seq != searchSeq ignore; else clear `pendingFlagsStart`; on error set `searchErr`; else `cache.setFlags(msg.startRow, msg.seq, msg.flags)`; return `ensureFlagsCmd`.
  - `searchedMsg`: stale if `seq != searchSeq || query != m.query`: close `msg.hits` if nonnil, return nil. Else `searchRunning=false`; if err: if not `context.Canceled` set `searchErr`; close any hits; return batch(ensure...); else set `m.hits=msg.hits`; if `hits.count()==0` no movement; if in-memory: attach flags to every cached block using `cache.allBlocks()` (`flagsForRows` per block) and move to first match synchronously when `!m.showCell && !m.showHelp && !m.searching`; else schedule `matchQueryCmd(m.hits, seq, matchFirst, m.row, m.col)` with `matchPending=true`; in all cases return batch(ensureLoadCmd, ensureFlagsCmd, possible match cmd).
  - `matchMsg`: stale if seq != searchSeq; else `matchPending=false`; on error set searchErr; else if ok and (kind != matchFirst or overlays closed) `moveTo(pos.Row,pos.Col)`; return batch(ensureLoadCmd, ensureFlagsCmd).
  - `KeyMsg`: delegate `handleKey`; key handling returns commands from search start/submit/match.
- `applyScan(res)`: set `m.meta=res.Snapshot`; for each returned block intersecting current visible window `[topRow, topRow+rowsHeight())` add to cache; if res.Done final meta already has final widths/cols/rows; call `syncViewport` (clamp cursor to `m.meta.Rows` known rows). Note `meta.Rows` is the published known count while indexing and exact when done.
- `ensureLoadCmd`: if store nil/closed or pendingLoadRow>=0 return nil; scan visible rows `topRow .. min(topRow+rowsHeight(), meta.Rows)`; first row with `cache.lookup(row)==nil` sets `pendingLoadRow=row` and returns `loadBlockCmd(store,row)`; if none return nil. (`lookup` refreshing the LRU clock for visible rows is desirable.)
- `ensureFlagsCmd`: if hits nil or hits.inMemory() or pendingFlagsStart>=0 or closed return nil; find visible cached block via `cache.visibleBlocks(topRow, min(topRow+rowsHeight(), meta.Rows))` whose `flagsSeq != searchSeq`; set `pendingFlagsStart=block.StartRow`; return `flagsQueryCmd(hits, searchSeq, block.StartRow, block.StartRow+block.Rows)`; else nil.
- `syncViewport/clampCursor`: use `m.meta.Rows` (known rows) and `m.meta.Cols`; if rows==0 row/topRow=0; if cols==0 col/leftCol=0; no `grid` nil checks.
- `moveBy/pageBy/moveTo` unchanged except clamps against meta.
- `handleKey`: keep ctrl+c/q and overlay/search-input handling. When `!m.loaded || m.store == nil` return nil (a loaded empty file still allows help and gated search like today). `?`, `enter`, `esc`, navigation work; `G` only when `!m.meta.Indexing` and rows>0 -> moveTo(rows-1,col); `/` only if `!m.meta.Indexing` else return nil; `0`/`$` use meta.Cols; `n/N` use hitList:
  - if hits nil return nil.
  - if hits.inMemory(): call next/prev and move synchronously; on error set searchErr.
  - else if matchPending return nil; set matchPending=true; return matchQueryCmd(...).
- `startSearch`: if `m.meta.Indexing || m.store==nil || m.meta.Rows==0?` Existing allows search with 0 rows? It opens input even empty grid? Old model if grid exists 0 rows, start input then submit sets running false on empty grid? Existing allowed. Only indexing guard needed. Set searching/input focus as before.
- Search clear/submit:
  - Add `cancelSearch()` helper: call `searchCancel` if nonnil, nil it; close `hits` if nonnil, nil it; clear flags (`cache.clearFlags`), reset `matchPending=false`, `pendingFlagsStart=-1`, `searchErr=""`.
  - `clearSearch`: cancelSearch; query="", searchRunning=false, searchSeq++.
  - `submitSearch`: capture query, exit input mode as before. If empty -> clearSearch return nil. cancelSearch (closes old hits/flags/cancels old scan); query=query; `searchSeq++`; `searchRunning=true`; `ctx,cancel:=context.WithCancel(context.Background()); m.searchCancel=cancel`; return `searchCmd(ctx, seq, m.store, query, m.lim.hitMemBytes)`. If store nil/rows==0? Existing grid nil guard set running false; keep if meta rows==0 maybe still run search returning 0 matches; allow when index done; if store nil return nil. For 0 rows search runs scan and returns 0 matches if Query nonempty? Existing when grid exists rows0 ran search and got 0 matches; startSearch allowed? `m.grid` exists, yes. Keep running search.
  - `clearSearch` called on Esc normal; flags/hits cleanup.
- `close`: idempotent; cancelSearch; close hits via cancelSearch; if store != nil store.close(); cache.clear; set closed. `handleKey` q/ctrl+c returns tea.Quit as before; main handles cleanup.
- `handleSearchInput` unchanged semantics; submit returns search cmd.
- `statusText` / `indexingProgress` in `view.go` or `model.go`: implement as designed. Search status uses `m.hits.count()` (nil -> searching/error); if searchErr nonempty show `"/query  search failed: <sanitized>"`; if searchRunning `"/query  searching…"`; else match count. Indexing branch before search query (query would be empty while indexing anyway).
- View/overlay updates:
  - `m.grid` -> `m.meta`/`m.cache` everywhere (`gutterWidth`, `visibleColumns`, `headerLine`, `dataLine`, `tableView`, `statusText`, `popup*`).
  - `headerLine` uses `m.meta.Header[sp.col]`.
  - `dataLine`: for each col, call `m.cellAt(r, sp.col)`; if loaded render sanitized text (or empty beyond fields); if not loaded render placeholder `padRight("…", sp.width)` with dim style (or current style if current cell row/col) ensuring exact width. Match/current style selection uses `m.isMatch(Pos{r, sp.col})` only when loaded.
  - `tableView`: uses `m.meta.Cols`, `m.meta.Rows`; empty when `meta.Cols==0`; `(no data rows)` when rows==0; rows beyond known show blank space; uses `rowsHeight`.
  - `openCellPopup`: only open when `cellAt(m.row,m.col)` returns loaded and meta.Cols>0/Rows>0; save `m.cellValue=value`; popup value lines wrap `sanitize(m.cellValue)` (not grid); popup functions no longer need store/cache; title header from meta.Header.
  - `View`/loading/error unchanged except `m.loadErr` check.
- Main cleanup:
  - In `main.go` after `m := newModel(...)`, `defer m.close()`. Keep final loadErr check/exit as before. Ensure `/dev/tty` wiring unchanged.

- [ ] **Step 4: Run targeted and full tests, fix failures**

Run: `go test ./... -run 'TestLazyModel|TestSearchInteraction|TestView|TestCellPopup|TestHelp|TestNavigation|TestWindowSize'`
Expected: PASS.
Run: `go test ./...`
Expected: PASS.
Run: `go vet ./...`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add model.go view.go overlay.go main.go model_test.go view_test.go overlay_test.go search_test.go lazy_ui_test.go
git commit -m "feat: switch viewer UI to lazy table store"
```

---

### Task 7: Streaming Stdin, Lifecycle Coverage, and README

**Files:**
- Modify: `model_test.go` / add `lazy_ui_test.go` (streaming tests)
- Modify: `README.md`

**Interfaces:**
- Consumes: all prior tasks; no new production interfaces. Adds test-only `drainCommands` helper if not already added in Task 6.
- Produces: verified stdin streaming behavior, file-source progress through the model, cleanup documentation.

- [ ] **Step 1: Add failing streaming and cleanup tests**

In `lazy_ui_test.go` add:
```go
func TestStdinEarlyRowsBeforeEOFThenFinalize(t *testing.T) {
    pr, pw := io.Pipe()
    m := newModelWithLimits("", "<stdin>", ',', false, defaultLimits())
    m.stdin = pr
    m.termW, m.termH = 40, 10
    t.Cleanup(func() { m.close(); pw.Close() })

    var b strings.Builder
    b.WriteString("a,b\n")
    for i := 0; i < defaultLimits().initialScanRows; i++ {
        fmt.Fprintf(&b, "row%d,x\n", i)
    }
    written := make(chan error, 1)
    go func() { _, err := io.WriteString(pw, b.String()); written <- err }()

    msg := m.Init()()
    opened, ok := msg.(openedMsg)
    if !ok { t.Fatalf("Init msg = %T", msg) }
    _, nextCmd := m.Update(opened)
    <-written
    if !m.meta.Indexing || m.meta.Rows != defaultLimits().initialScanRows {
        t.Fatalf("early meta = %+v", m.meta)
    }
    plain := ansi.Strip(m.View())
    if !strings.Contains(plain, "row0") || !strings.Contains(plain, "indexing") {
        t.Fatalf("early view = %q", plain)
    }
    if err := pw.Close(); err != nil { t.Fatal(err) }
    drainCommands(t, m, nextCmd)
    if m.meta.Indexing || m.meta.Rows != defaultLimits().initialScanRows {
        t.Fatalf("final meta = %+v", m.meta)
    }
    plain = ansi.Strip(m.View())
    if !strings.Contains(plain, "row 1/128") { t.Fatalf("final view = %q", plain) }
}
```
- Add `TestFileModelReportsProgressAndFinalizes`: write a temp `.csv` file with 300 rows; `m := newModel(path, "data.csv", 0, false); m.termW, m.termH=40,10`; execute first `Init()` command and Update; assert `meta.Indexing`, `meta.TotalBytes > 0`, status contains `"indexing"` and `"%"`; drain commands; assert done, `Rows=300`, status `row 1/300`; `m.close()` twice no panic; subsequent `m.store` operations on closed store return errors.
- Add `TestModelCloseCancelsSearchAndCleansUp`: use `strings.NewReader` model or loaded model; start a search request (don't drain), call `m.close()`, assert `closed`, `hits==nil`, `searchRunning==false` after close; call `close` again.
- Add `TestStdinSearchAfterEOF`: with a closed/complete piped input model (simple strings reader is fine), drain indexing, run search `"row127"`, drain commands, assert count 1 and cursor moves; ensures streamed search over spooled temp file.

- [ ] **Step 2: Run new tests to verify they fail if behavior is missing**

Run: `go test ./... -run 'TestStdinEarlyRows|TestFileModelReportsProgress|TestModelClose|TestStdinSearchAfterEOF'`
Expected: PASS only if Task 6 already streams correctly; otherwise FAIL and fix the relevant gaps (not accepting EOF early, not blocking initial batch).

- [ ] **Step 3: Update README.md**

Update Features and Notes to match the approved design:
- Replace the whole-file/100 MB note in Notes with: files are read lazily; the first rows appear immediately; a background pass makes exact total rows, `G`, search, final columns, and widths available; `G` and `/` are unavailable while indexing; status shows indexing progress.
- Add notes: memory stays bounded except for a single row/cell; piped stdin is spooled to a temporary file (deleted automatically); large search hit lists and checkpoint metadata spill to temporary files; temp files need a writable `TMPDIR`.
- Update the Features bullet about background loading/rendering to mention lazy indexing and bounded block caching.
- Keep install/usage/flags/keybindings accurate (note indexing gating for `G`/`/`).

- [ ] **Step 4: Run full verification**

Run: `go vet ./...`
Expected: exit 0.
Run: `go test ./...`
Expected: PASS.
Run: `go test -race ./...`
Expected: PASS (cleanup/scanner/search concurrency has no data races).

- [ ] **Step 5: Commit**

```bash
git add lazy_ui_test.go model_test.go README.md
git commit -m "test: cover stdin streaming and cleanup; docs: document lazy loading"
```
