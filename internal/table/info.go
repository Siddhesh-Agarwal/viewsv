package table

import (
	"github.com/parquet-go/parquet-go"
	pqformat "github.com/parquet-go/parquet-go/format"
)

// Info describes a table's format and metadata. Row counts reflect the state
// at the time Info is called; TotalRows is -1 when the total is not known
// without an extra scan.
type Info struct {
	Name      string
	Format    string // "CSV", "JSONL", "Parquet"
	Delimiter rune   // CSV only, 0 otherwise
	SizeBytes int64  // -1 when unknown (piped stdin)
	Rows      int    // visible rows currently known
	TotalRows int    // total data rows when known, -1 when unknown
	Cols      int
	Indexing  bool
	Columns   []ColumnInfo
	RowGroups []RowGroupInfo // Parquet only
	CreatedBy string         // Parquet only
	Metadata  []KeyValue     // Parquet only
}

type ColumnInfo struct {
	Name         string
	PhysicalType string // Parquet only, e.g. "INT64", "BYTE_ARRAY"
	LogicalType  string // Parquet only, "" when none
	Optional     bool   // Parquet only
	Compression  string // Parquet only, codec name or "mixed"
}

type RowGroupInfo struct {
	Rows              int
	CompressedBytes   int64
	UncompressedBytes int64
}

type KeyValue struct {
	Key   string
	Value string
}

func buildParquetInfo(name string, size int64, totalRows, visibleRows int, columns []*parquet.Column, md *pqformat.FileMetaData) Info {
	info := Info{
		Name:      name,
		Format:    "Parquet",
		SizeBytes: size,
		Rows:      visibleRows,
		TotalRows: totalRows,
		Cols:      len(columns),
		Columns:   make([]ColumnInfo, len(columns)),
	}
	for i, col := range columns {
		ci := ColumnInfo{
			Name:         col.Name(),
			PhysicalType: col.Type().Kind().String(),
			Optional:     col.Optional(),
		}
		if lt := col.Type().LogicalType(); lt != nil {
			ci.LogicalType = lt.String()
		}
		info.Columns[i] = ci
	}
	if md == nil {
		return info
	}

	info.CreatedBy = md.CreatedBy
	for _, kv := range md.KeyValueMetadata {
		info.Metadata = append(info.Metadata, KeyValue{Key: kv.Key, Value: kv.Value})
	}
	for i := range info.Columns {
		codecs := make(map[string]bool)
		for _, rg := range md.RowGroups {
			if i < len(rg.Columns) {
				codecs[rg.Columns[i].MetaData.Codec.String()] = true
			}
		}
		switch len(codecs) {
		case 0:
		case 1:
			for c := range codecs {
				info.Columns[i].Compression = c
			}
		default:
			info.Columns[i].Compression = "mixed"
		}
	}
	for _, rg := range md.RowGroups {
		group := RowGroupInfo{Rows: int(rg.NumRows)}
		for _, cc := range rg.Columns {
			group.CompressedBytes += cc.MetaData.TotalCompressedSize
			group.UncompressedBytes += cc.MetaData.TotalUncompressedSize
		}
		info.RowGroups = append(info.RowGroups, group)
	}
	return info
}
