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
- `--version` — print version and exit
- `-h, --help` — print help and exit

Parquet files use their embedded schema for column names and values; `--delimiter` and `--no-header` are not supported for Parquet input.

Examples:

```sh
viewsv data.csv
viewsv -d ';' export.txt
viewsv -d '\t' --no-header data.txt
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

