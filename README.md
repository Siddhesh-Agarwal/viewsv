# viewsv

An interactive CSV/TSV viewer for the terminal, written in Go with Bubble Tea, Bubbles and Lip Gloss.

## Features

- **CSV and TSV support**: auto-detects the delimiter from the file extension or contents, with `-d` / `--delimiter` overrides. Reads from a file path or piped stdin.
- **Large-file friendly**: scans and indexes input incrementally while keeping memory bounded.
- **Search**: search all cells with `/` or the current column with `$/`. Literal searches are case-insensitive unless the query contains uppercase letters. Press `Ctrl+R` in the search prompt to toggle regex mode, and use `n` / `N` to move between matches.
- **Navigation**: jump to a row or column (`:123`, `$4`), move to the first or last row/column, and page through data.
- **Cell inspection and copy**: press `Enter` to view a full cell value, `y` to copy the current cell, or `yy` to copy the row as delimiter-separated text.
- **Headerless data**: use `--no-header` to treat the first row as data.
- **In-app help**: press `?` to view all keybindings.

## Installation

Requires Go 1.24.2 or newer.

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

- `-d, --delimiter <char>` — override the delimiter: a single character, `\t`, or `tab`
- `--no-header` — treat the first row as data
- `--version` — print version and exit
- `-h, --help` — print help and exit

Examples:

```sh
viewsv data.csv
viewsv -d ';' export.txt
viewsv -d '\t' --no-header data.txt
cat data.csv | viewsv
```

Press `?` inside the viewer for keybindings.
