# viewsv lazy loading — design

## Intent

Open very large CSV/TSV files and piped stdin quickly, with memory use independent of file size. One lazy backend serves every input, with no size threshold. Existing features and parsing rules stay; exact total rows, `G`, search, and final column layout become available when a background index pass finishes.

## Approaches considered

**Chosen: one lazy backend for all inputs.** Startup improves at every size, and there is one behavior to test. The cost is replacing how the UI reads data across loading, view, navigation, popups, and search.

**Rejected: hybrid by file size.** Existing in-memory loading for small files and a lazy backend for large ones. That means two implementations and a sharp behavior change at the threshold. Piped stdin also has no size until it is spooled.

## Goals, non-goals, constraints

Goals:

- Show the first table screen from a small initial read or stream, not a full-file parse.
- Keep memory bounded independently of rows and bytes on disk.
- Preserve existing behavior after indexing: delimiter resolution, quoted fields and embedded newlines, ragged rows padded to global max columns, BOM, empty and header-only files, no-header labels, sanitized and truncated cells, the cell popup, search case rules, match order and count, highlighting, `n`/`N` wrapping, resize, piped stdin with keyboard from `/dev/tty`, background work, and stale-result handling.
- Never block or perform disk I/O on the UI goroutine.

Non-goals and constraints:

- Editing, sorting, filtering, export, live tailing, cross-run caches, and persisted indexes stay out of scope.
- A single CSV record or cell must fit in memory. `encoding/csv` materializes fields, and the popup shows the full cell value. File size and row count are unbounded; a multi-GB cell is not supported.
- Input is a snapshot. A regular file's size is taken at open and external edits are not followed. Read and parse failures surface as errors.
- The app already uses `/dev/tty`; temp files follow `TMPDIR` and are cleaned up.

## Source and temp files

A source abstraction supports sequential streaming while loading, 64-bit random-access reads afterward, and a committed byte range.

- Regular files open read-only with their size snapshotted at open. Growth is ignored; truncation and read errors surface.
- Piped stdin streams into a temp file while the scanner reads it, so the committed range grows as bytes arrive. EOF ends the stream. The temp file is unlinked immediately where supported, or removed on close, quit, or error.
- Temp files are also used for oversized checkpoint metadata and oversized search hit lists. Creation or write failures surface as errors. Disk use is roughly input size for piped stdin, one fixed-size record per spilled match, and small metadata for checkpoints.

## Background loader and index scanner

One sequential scanner reads the input once without retaining all rows.

- Delimiter resolution keeps exact rules: explicit flag, then extension, then content sniffing over at most the first 64 KiB or EOF. Unknown extensions may wait for that sample before the delimiter is fixed; explicit or extension cases can parse immediately. BOM stripping and offsets are consistent between scanning and later block reads.
- Parsing uses streaming `encoding/csv` with `FieldsPerRecord = -1`, `LazyQuotes = true`, and existing BOM handling.
- The scanner publishes the header and initial rows as soon as they are parsed, or at EOF or error, so the table replaces "Loading…". Inputs reaching EOF during this initial read finish in one pass, equivalent to today.
- During the pass it records only metadata: exact total data rows and global max columns at EOF, global capped column widths computed from sanitized cell widths as today, and sparse checkpoints.
- A checkpoint covers consecutive data rows bounded by both max rows and max bytes, with at least one row per block. It records start row, row count, and byte range. Blocks are published only after being fully parsed.
- Checkpoint metadata stays in memory under a fixed budget and spills to a temp file past the budget. Lookups binary-search in memory or fixed-size records on disk, so memory is bounded for arbitrarily many blocks.
- Rows within published checkpoints are known rows. Completing the pass publishes the final row count, max columns, and widths, and marks indexing complete.

## Block loading and cache

The UI model owns a bounded LRU cache of parsed blocks, budgeted by estimated cell bytes. It never holds every block.

- Displaying rows from an uncached block issues an async load command. The loader finds the checkpoint by row, parses exactly that block from its byte offset with the known delimiter, and returns it. Random-access reads are safe alongside the scanner.
- Cursor and page movement clamp to known rows, so the user cannot outrun the scanner. Indexed blocks that were evicted reload on demand.
- Uncached or pending visible rows keep normal row numbers, separators, and exact screen dimensions. Cells show a dim placeholder or blank, and the status bar indicates loading. No layout dimensions change while loading.
- Pending loads are deduplicated, and stale results for blocks no longer visible are ignored.
- Block read errors use the existing full-screen error view. Cache eviction never loses cursor, search, or popup state.

## Behavior while indexing

- The header appears once the delimiter is known and the header is parsed.
- Initial column counts and widths come from the header and available rows. During indexing, widths are provisional; wider values truncate with ellipsis until the final layout arrives.
- On index completion, global max columns and widths replace provisional ones once, so columns may grow or widen once without repeated jitter. Ragged rows read as empty beyond their field count. Header and no-header labels pad to final columns.
- Gutter width derives from known row count and grows as rows are discovered; the final gutter reflects the exact total.
- While indexing, the status bar shows filename, position, and an indexing indicator: percentage by bytes when file size is known, indeterminate for stdin. It omits total rows until known, then returns to the existing `row X/N · col C/M` format.
- `G` and search submission are unavailable until indexing completes. `$` uses the last known column, then the final last column. All other keys work within known data.
- The cell popup opens only when its row is loaded; `Enter` is ignored while pending. Once open, it keeps the complete sanitized and wrapped value independent of cache eviction and behaves as today across resize and scroll. Help is unchanged.

## Search

Search starts only after indexing completes and keeps existing case rules, header exclusion, row-major order, highlighting, and wrapping `n`/`N`.

- A query scans the source in the background without holding all rows. The status bar shows the existing `searching…`.
- The hit list preserves every match for an exact count, highlights, first match, and `n`/`N`. It stays in memory under a fixed budget and spills sorted fixed-size hit records to a temp file beyond it. Visible-range, next, previous, and first-match lookups use one hit-list abstraction; spilled lookups run in commands, never as disk I/O in `View`. In-memory navigation stays immediate.
- Highlight flags load with visible blocks; a block load also fetches hit flags for its row range. Moving to an unloaded match row moves the cursor and viewport immediately and shows placeholders until its block loads. Counts remain exact when spilled.
- A new query or `Esc` clear cancels the in-flight scan cooperatively and removes its temp file. Stale results are ignored by existing sequence and query checks.
- Search read or temp errors cancel the search, clear running state, and show the error in the status bar without discarding the table.

## Errors and cleanup

Source open and read errors, delimiter or CSV parse errors, index and checkpoint errors, and block-load errors show the existing full-screen error view with `q` to quit. A malformed file may appear briefly before its bad record is reached.

All temp files are closed and removed on normal quit, load error, search cancellation, and program exit. Unlink-on-open provides crash cleanup where supported. Quit remains guarded during overlays and search input; cleanup still runs when `tea.Quit` wins.

## Compatibility and code shape

- Streaming parsing shares existing delimiter sniffing, sanitize, truncation, and wrapping helpers. Flag parsing, `/dev/tty` wiring, styles, and overlay layout stay.
- The model and view replace direct `Grid` access with a table snapshot interface from the lazy store. `parseCSV` and `Grid` can remain as test oracle helpers. Search keeps pure case and match helpers; grid scanning is replaced by source scanning.
- README is updated: remove the ~100 MB whole-file limit and document fast first paint, delayed indexing features, bounded memory except a single record or cell, temp disk use for piped stdin and large match or checkpoint spills, and unchanged keys except while indexing.

## Verification

- Store tests compare lazy results against the eager parser for quoted fields and embedded newlines, ragged rows and padding, BOM, empty, header-only, no-header, delimiter flags and extension and sniffing, and wide or control characters.
- Tests force tiny chunk, block, cache, index, and hit budgets to exercise eviction, checkpoint reload and binary search, hit spill and navigation, and backpressure at the unindexed frontier.
- Tests instrument sources and chunking and track cache, checkpoint, and hit limits to assert bounded memory and no whole-file read.
- UI tests cover first screen before indexing completes, provisional then final layout, unknown totals, gated `G` and search, pending block placeholders and async fill, frontier clamping, popup across eviction and resize, search highlights and navigation across cached and spilled hits, stale and cancelled searches, temp cleanup, resize while indexing, and errors after partial display.
- Stdin pipe tests cover early rows before EOF, spool correctness, full behavior after EOF, and cleanup. CLI smoke coverage uses an instrumented generated larger input rather than huge fixture files.
- Run `go vet ./...` and `go test ./...`, with race coverage around concurrent I/O.

## What's left to the builder

Concrete constants for initial reads and chunks, block row and byte limits, cache budgets, and checkpoint and hit spill budgets; exact spill file formats; Bubble Tea event and command plumbing; placeholder rendering; and how `/` communicates the indexing delay. These are builder calls within this design.
