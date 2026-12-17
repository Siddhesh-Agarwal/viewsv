# viewsv

Read-only interactive CSV/TSV viewer for the terminal, written in Go with Bubble Tea, Bubbles and Lip Gloss.

## Features

- Table view with a sticky header row and row numbers
- Vertical and horizontal scrolling with arrows, `hjkl`, `PgUp`/`PgDn`, `g`/`G`, and `0`/`$`
- Highlighted current cell; `Enter` opens a scrollable popup with the full value
- Search with `/`, `n`/`N` for next/previous match, highlighted matches, `Esc` to clear
- Status bar with file name, row/column position, total rows, and search match count
- `?` help overlay
- Handles quoted fields, embedded newlines, ragged rows, a UTF-8 BOM, empty files, and wide Unicode characters
- Caps column width at 40 cells and truncates with `…`; escapes control characters so file content cannot corrupt the terminal
- Lazily indexes files in the background, searches off the UI goroutine, caches visible blocks with a bounded cache, and renders only visible rows and columns
- Handles terminal resize, and reads keys from the controlling terminal when data is piped in

## Install

Requires Go 1.24.2 or newer.

```sh
go install github.com/siddhesh-agarwal/viewsv@latest
```

Or build from a checkout:

```sh
git clone https://github.com/siddhesh-agarwal/viewsv.git
cd viewsv
go build -o viewsv .
./viewsv --version
```

To put the binary on your `PATH`:

```sh
install -m 755 viewsv ~/.local/bin/viewsv
```

## Usage

```text
viewsv [flags] <file>
cat data.csv | viewsv [flags]
```

Flags:

| Flag | Description |
| --- | --- |
| `-d, --delimiter <char>` | Override the delimiter: a single character, `\t`, or `tab` |
| `--no-header` | Treat the first row as data; header labels become `A`, `B`, … `Z`, `AA`, … |
| `--version` | Print version and exit |
| `-h, --help` | Print help and exit |

Delimiter default: explicit flag first, then the file extension (`.csv` → comma, `.tsv`/`.tab` → tab), otherwise sniffed from content among comma, tab, semicolon, and pipe.

Examples:

```sh
viewsv data.csv
viewsv -d ';' export.txt
viewsv -d '\t' --no-header data.txt
cat data.csv | viewsv
```

## Keybindings

| Key | Action |
| --- | --- |
| `↑` / `k`, `↓` / `j` | Move cursor up / down |
| `←` / `h`, `→` / `l` | Move cursor left / right |
| `PgUp` / `PgDn` | Page up / down |
| `g` / `G` | First / last row (`G` unavailable while indexing) |
| `0` / `$` | First / last column |
| `Enter` | Show full cell value in a popup |
| `/` | Search all data cells (unavailable while indexing) |
| `n` / `N` | Next / previous match (wraps) |
| `Esc` | Clear search, or close the current overlay |
| `?` | Open help overlay |
| `q` / `Ctrl+C` | Quit |

Search input: type a query, `Enter` runs it, `Esc` cancels input without changing the previous search. While the input is active, `q` is typed as text.

Cell popup: `↑`/`↓` or `k`/`j` scroll one line, `PgUp`/`PgDn` scroll a page, `g`/`G` jump to the start/end, `Enter` or `Esc` closes.

Help overlay: `↑`/`↓`, `j`/`k`, `PgUp`/`PgDn`, `g`/`G` scroll when the terminal is too short to show every key; `?` or `Esc` closes.

## Search rules

- Searches all data cells (not the header row) for substrings.
- Case-insensitive unless the query contains an uppercase letter, in which case matching is case-sensitive.
- Matches are highlighted in the table; the status bar shows the query and match count.
- `n`/`N` move through matches in row-major order and wrap at the ends.
- Searching runs off the UI goroutine; stale results from earlier queries are ignored.

## Notes

- Files are read lazily: the first rows appear immediately, and a background pass makes exact total rows, `G`, search, final columns, and widths available. `G` and `/` are unavailable while indexing; the status bar shows indexing progress.
- Memory stays bounded except for a single row/cell; piped stdin is spooled to a temporary file (deleted automatically), and large search hit lists and checkpoint metadata spill to temporary files. Temp files need a writable `TMPDIR`.
- Control characters in cell content are escaped for terminal safety: ESC appears as `^[`, newline as `\n`, tab as `\t`, NUL as `^@`, C1 controls as `\u0085`-style escapes, and invalid UTF-8 is replaced with `�`.
- Column widths are capped at 40 cells and long values are truncated with `…` in the table; the popup shows the complete value.
- With piped input, data is read from stdin and keyboard input from `/dev/tty`.
- Out of scope: editing, sorting, filtering, exporting, config files, themes, and other file formats.

## Development

```sh
go vet ./...
go test ./...
```

Code layout (single `main` package):

- `main.go` — flags, input source detection, TTY wiring
- `parse.go` — BOM handling, delimiter detection, `encoding/csv` parsing, text safety/width helpers
- `search.go` — case rules, grid search, match navigation
- `model.go` — Bubble Tea model, async load/search commands, navigation and overlays state
- `view.go` — table, status bar, loading/error rendering
- `overlay.go` — cell popup and help overlay
- `style.go` — Lip Gloss styles
- `*_test.go` — table-driven tests for parsing, search, navigation, layout, and overlays
