# viewsv

An interactive CSV/TSV/Parquet viewer for the terminal, written in Go with Bubble Tea, Bubbles and Lip Gloss.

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

`--head` and `--tail` cannot be combined. On CSV and piped input, `--tail` scans the input once to find the last rows. Parquet files use their embedded schema for column names and values; `--delimiter` and `--no-header` are not supported for Parquet input.

Examples:

```sh
viewsv data.csv
viewsv -d ';' export.txt
viewsv -d '\t' --no-header data.txt
viewsv --head 20 data.csv
viewsv --tail 10 data.parquet
cat data.csv | viewsv --head 5
viewsv data.parquet
cat data.csv | viewsv
```

Press `?` inside the viewer for keybindings.

## Features

- **CSV, TSV, and Parquet support**: files or piped stdin, delimiter auto-detection and overrides, `--no-header`, and typed Parquet values. Handles quoted fields, embedded newlines, ragged rows, BOM, empty files, and wide Unicode.
- **Large-file friendly**: background indexing with progress, visible-only rendering, lazy row blocks with a bounded cache, and bounded off-thread search.
- **Row limits**: `--head` and `--tail` limit visible data rows on CSV, TSV, Parquet, and stdin.
- **Substring and regex search**: search all cells (`/`) or the current column (`$/`), toggle regex with `Ctrl+R`, step matches with `n` / `N`, and see highlights and match counts.
- **Navigation**: arrows/`hjkl`, `PgUp` / `PgDn`, `g` / `G`, `0`, and direct jumps with `:N`, `$M`, and `:N$M`.
- **Cell inspection and copy**: `Enter` shows the full value in a scrollable popup; `y` copies the cell and `yy` copies the row.
- **Interface**: sticky header and row numbers, capped columns, escaped control characters, resize support, scrollable `?` help, and system clipboard copy.

