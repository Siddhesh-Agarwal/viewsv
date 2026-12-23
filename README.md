# viewsv

An interactive CSV/TSV/JSONL/Parquet viewer for the terminal, written in Go with Bubble Tea, Bubbles and Lip Gloss.

## Installation

Requires Go 1.25 or newer.

```sh
go install github.com/siddhesh-agarwal/viewsv@latest
```

Or clone and build:

```sh
git clone https://github.com/siddhesh-agarwal/viewsv.git
cd viewsv
go build -o viewsv .
```

## Usage

```text
viewsv [flags] <file>
cat data.csv | viewsv [flags]
```

Flags:

- `-d, --delimiter <char>` — override the CSV/TSV delimiter: a single character, `\t`, or `tab`
- `--no-header` — treat the first CSV/TSV row as data
- `--head <n>` — show only the first n data rows (`0` shows the header only)
- `--tail <n>` — show only the last n data rows (`0` shows the header only)
- `--version` — print version and exit
- `-h, --help` — print help and exit

`--head` and `--tail` cannot be combined. On CSV, JSONL, and piped input, `--tail` scans the input once to find the last rows. Parquet files use their embedded schema for column names and values; `--delimiter` and `--no-header` are not supported for Parquet input. JSONL/NDJSON input is detected by `.jsonl`/`.ndjson` extension or content sniffing; columns are object keys in first-seen order, nested values render as compact JSON text, and `--delimiter` and `--no-header` are not supported. Nested or repeated Parquet columns are not supported.

Examples:

```sh
viewsv data.csv
viewsv -d ';' export.txt
viewsv -d '\t' --no-header data.txt
viewsv --head 20 data.csv
viewsv --tail 10 data.parquet
viewsv data.jsonl
viewsv --head 50 data.ndjson
viewsv data.parquet
cat data.csv | viewsv
```

Press `?` inside the viewer for keybindings.

## Features

- **CSV, TSV, JSONL/NDJSON, and Parquet support**: files or piped stdin, delimiter auto-detection and overrides, `--no-header`, streaming JSONL records with first-seen key columns, and typed Parquet values. Handles quoted fields, embedded newlines, ragged rows, BOM, empty files, and wide Unicode. Nested or repeated Parquet columns are not supported.
- **Large-file friendly**: background indexing with progress, visible-only rendering, lazy row blocks with a bounded cache, and bounded off-thread search.
- **Row limits**: `--head` and `--tail` limit visible data rows on CSV, TSV, JSONL, Parquet, and stdin.
- **Substring and regex search**: search all cells (`/`) or the current column (`$/`), toggle regex with `Ctrl+R`, step matches with `n` / `N`, and see highlights and match counts.
- **Navigation**: arrows/`hjkl`, `PgUp` / `PgDn`, `g` / `G`, `0`, and direct jumps with `:N`, `$M`, and `:N$M`.
- **Selection and copy**: `v` selects a rectangular range (movement keys extend it, `y` copies it as TSV); `Y` copies the current column with its header; `y` copies the cell and `yy` copies the row.
- **Export**: `:export <path>` writes the current selection, or the whole visible table, to `.csv`, `.tsv`/`.tab`, `.json`, or `.jsonl`/`.ndjson` (format by extension) in the background; it refuses to overwrite the file being viewed.
- **Cell inspection**: `Enter` shows the full value in a scrollable popup; valid JSON objects/arrays are pretty-printed and `p` toggles raw/pretty.
- **File info**: `i` opens a scrollable info/schema overlay with format, size, row and column counts; Parquet adds column types, logical annotations, nullability, compression, row groups, created-by, and key/value metadata.
- **Interface**: sticky header and row numbers, capped columns, escaped control characters, resize support, scrollable `?` help, and system clipboard copy.

