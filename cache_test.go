package main

import "testing"

func testBlock(startRow, rows int, text string) dataBlock {
	rowsData := make([][]string, rows)
	for i := range rowsData {
		rowsData[i] = []string{text}
	}
	return dataBlock{
		Ref:  blockRef{StartRow: startRow, Rows: rows},
		Rows: rowsData,
	}
}

func TestBlockCacheLookupAndLRUEviction(t *testing.T) {
	b0 := testBlock(0, 2, "a")
	b1 := testBlock(2, 2, "b")
	b2 := testBlock(4, 2, "c")

	budget := blockDataBytes(b0) + blockDataBytes(b1)
	c := newBlockCache(budget)

	cb0 := c.add(b0)
	cb1 := c.add(b1)
	if cb0 == nil || cb1 == nil {
		t.Fatal("add returned nil")
	}

	// Refresh first block so second becomes least recently used.
	if got := c.lookup(0); got == nil || got.Ref.StartRow != 0 {
		t.Fatalf("lookup(0) = %v, want block starting at 0", got)
	}

	c.add(b2)

	if got := c.lookup(2); got != nil {
		t.Fatalf("lookup(2) = block starting at %d, want nil (evicted)", got.Ref.StartRow)
	}
	if got := c.lookup(0); got == nil || got.Ref.StartRow != 0 {
		t.Fatalf("lookup(0) = %v, want block starting at 0", got)
	}
	if got := c.lookup(4); got == nil || got.Ref.StartRow != 4 {
		t.Fatalf("lookup(4) = %v, want block starting at 4", got)
	}
	if c.usedBytes > c.budget {
		t.Fatalf("usedBytes = %d, want <= budget %d", c.usedBytes, c.budget)
	}
}

func TestBlockCacheOversizedBlockRetained(t *testing.T) {
	b0 := testBlock(0, 2, "oversized-first")
	b1 := testBlock(2, 2, "oversized-second")

	budget := 1
	c := newBlockCache(budget)

	c.add(b0)
	c.add(b1)

	if got := c.lookup(0); got != nil {
		t.Fatalf("lookup(0) = block starting at %d, want nil (evicted)", got.Ref.StartRow)
	}
	if got := c.lookup(2); got == nil || got.Ref.StartRow != 2 {
		t.Fatalf("lookup(2) = %v, want block starting at 2", got)
	}
}

func TestBlockCacheFlagsAndVisibleBlocks(t *testing.T) {
	b0 := testBlock(0, 2, "a")
	b1 := testBlock(2, 2, "b")
	b2 := testBlock(4, 2, "c")

	c := newBlockCache(blockDataBytes(b0) + blockDataBytes(b1) + blockDataBytes(b2))
	c.add(b0)
	c.add(b1)
	c.add(b2)

	flags := map[Pos]struct{}{{Row: 0, Col: 0}: {}}
	c.setFlags(0, 2, flags)

	got := c.lookup(0)
	if got == nil {
		t.Fatal("lookup(0) = nil")
	}
	if got.flagsSeq != 2 {
		t.Fatalf("flagsSeq = %d, want 2", got.flagsSeq)
	}
	if got.flags == nil {
		t.Fatal("flags map is nil, want present")
	}
	if _, ok := got.flags[Pos{Row: 0, Col: 0}]; !ok {
		t.Fatalf("flags = %v, want Pos{0,0} present", got.flags)
	}

	vis := c.visibleBlocks(0, 3)
	if len(vis) != 2 {
		t.Fatalf("visibleBlocks(0,3) returned %d blocks, want 2", len(vis))
	}
	for _, cb := range vis {
		if cb.Ref.StartRow == 4 {
			t.Fatalf("visibleBlocks(0,3) included block at 4")
		}
	}

	// Blocks outside range are excluded.
	outside := c.visibleBlocks(4, 6)
	if len(outside) != 1 || outside[0].Ref.StartRow != 4 {
		t.Fatalf("visibleBlocks(4,6) = %v, want only block at 4", outside)
	}

	if all := c.allBlocks(); len(all) != 3 {
		t.Fatalf("allBlocks returned %d blocks, want 3", len(all))
	}

	c.clearFlags()
	for _, cb := range c.allBlocks() {
		if cb.flagsSeq != 0 || cb.flags != nil {
			t.Fatalf("block at %d flagsSeq=%d flags=%v, want 0/nil", cb.Ref.StartRow, cb.flagsSeq, cb.flags)
		}
	}

	c.clear()
	if got := c.lookup(0); got != nil {
		t.Fatalf("lookup(0) after clear = %v, want nil", got)
	}
	if len(c.allBlocks()) != 0 {
		t.Fatalf("allBlocks after clear returned %d blocks, want 0", len(c.allBlocks()))
	}
	if len(c.visibleBlocks(0, 6)) != 0 {
		t.Fatalf("visibleBlocks after clear returned blocks, want 0")
	}
	if c.usedBytes != 0 {
		t.Fatalf("usedBytes after clear = %d, want 0", c.usedBytes)
	}
}

func TestBlockDataBytesFormula(t *testing.T) {
	b := dataBlock{
		Ref: blockRef{StartRow: 0, Rows: 2},
		Rows: [][]string{
			{"ab", "c"},
			{"def"},
		},
	}
	// Row 1: (2+16)+(1+16)+24 = 59; row 2: (3+16)+24 = 43; total 102.
	const want = 59 + 43
	if got := blockDataBytes(b); got != want {
		t.Fatalf("blockDataBytes = %d, want %d", got, want)
	}
}
