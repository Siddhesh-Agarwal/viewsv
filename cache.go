package main

import "sort"

type cachedBlock struct {
	dataBlock
	bytes    int
	used     int64
	flagsSeq int
	flags    map[Pos]struct{}
}

type blockCache struct {
	blocks    map[int]*cachedBlock // keyed by block StartRow
	usedBytes int
	budget    int
	clock     int64
}

// blockDataBytes estimates memory used by a data block: per cell len(cell)+16,
// plus 24 per row for slice/overhead.
func blockDataBytes(b dataBlock) int {
	total := 0
	for _, row := range b.Rows {
		total += 24
		for _, cell := range row {
			total += len(cell) + 16
		}
	}
	return total
}

func newBlockCache(budget int) *blockCache {
	return &blockCache{
		blocks: make(map[int]*cachedBlock),
		budget: budget,
	}
}

func (c *blockCache) add(b dataBlock) *cachedBlock {
	return c.addProtected(b, 0, 0)
}

// addProtected adds b and evicts least-recently-used blocks outside the
// protected row range. Protected blocks may exceed the budget together; this
// prevents a visible viewport from continually evicting and reloading itself.
func (c *blockCache) addProtected(b dataBlock, protectStart, protectEnd int) *cachedBlock {
	start := b.Ref.StartRow
	if old, ok := c.blocks[start]; ok {
		c.usedBytes -= old.bytes
		delete(c.blocks, start)
	}

	c.clock++
	cb := &cachedBlock{
		dataBlock: b,
		bytes:     blockDataBytes(b),
		used:      c.clock,
	}
	c.blocks[start] = cb
	c.usedBytes += cb.bytes

	for c.usedBytes > c.budget && len(c.blocks) > 1 {
		var victim *cachedBlock
		for _, candidate := range c.blocks {
			candidateStart := candidate.Ref.StartRow
			candidateEnd := candidateStart + candidate.Ref.Rows
			if candidate == cb || (candidateStart < protectEnd && candidateEnd > protectStart) {
				continue
			}
			if victim == nil || candidate.used < victim.used {
				victim = candidate
			}
		}
		if victim == nil {
			break
		}
		c.usedBytes -= victim.bytes
		delete(c.blocks, victim.Ref.StartRow)
	}
	return cb
}

func (c *blockCache) lookup(row int) *cachedBlock {
	var found *cachedBlock
	for start, cb := range c.blocks {
		if start <= row && row < start+cb.Ref.Rows {
			if found == nil || start > found.Ref.StartRow {
				found = cb
			}
		}
	}
	if found != nil {
		c.clock++
		found.used = c.clock
	}
	return found
}

func (c *blockCache) setFlags(startRow, seq int, flags map[Pos]struct{}) {
	if cb, ok := c.blocks[startRow]; ok {
		cb.flagsSeq = seq
		cb.flags = flags
	}
}

func (c *blockCache) clearFlags() {
	for _, cb := range c.blocks {
		cb.flagsSeq = 0
		cb.flags = nil
	}
}

func (c *blockCache) clear() {
	c.blocks = make(map[int]*cachedBlock)
	c.usedBytes = 0
	c.clock = 0
}

// visibleBlocks returns cached blocks intersecting [startRow, endRow), sorted
// by StartRow.
func (c *blockCache) visibleBlocks(startRow, endRow int) []*cachedBlock {
	var out []*cachedBlock
	for start, cb := range c.blocks {
		if start < endRow && start+cb.Ref.Rows > startRow {
			out = append(out, cb)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].Ref.StartRow < out[j].Ref.StartRow
	})
	return out
}

// allBlocks returns every cached block, sorted by StartRow.
func (c *blockCache) allBlocks() []*cachedBlock {
	out := make([]*cachedBlock, 0, len(c.blocks))
	for _, cb := range c.blocks {
		out = append(out, cb)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].Ref.StartRow < out[j].Ref.StartRow
	})
	return out
}
