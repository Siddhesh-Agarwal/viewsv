# viewsv

An interactive CSV/TSV/Parquet viewer for the terminal, written in Go with Bubble Tea, Bubbles and Lip Gloss.

## Installation

Requires Go 1.24.9 or newer.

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

- **CSV, TSV, and Parquet support** (flat Parquet schemas with scalar columns)
- **Large-file friendly** (built-in Lazy loading)
- **Substring + Regex Search**
- **Navigation**
- **Cell inspection and copy**
- **vim-inspired key-bindings**

