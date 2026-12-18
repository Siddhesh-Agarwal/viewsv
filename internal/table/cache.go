package table

import "sort"

type CachedBlock struct {
	DataBlock
	bytes    int
	used     int64
	FlagsSeq int
	Flags    map[Pos]struct{}
}

type BlockCache struct {
	blocks    map[int]*CachedBlock // keyed by block StartRow
	usedBytes int
	budget    int
	clock     int64
}

// BlockDataBytes estimates memory used by a data block: per cell len(cell)+16,
// plus 24 per row for slice/overhead.
func BlockDataBytes(b DataBlock) int {
	total := 0
	for _, row := range b.Rows {
		total += 24
		for _, cell := range row {
			total += len(cell) + 16
		}
	}
	return total
}

func NewBlockCache(budget int) *BlockCache {
	return &BlockCache{
		blocks: make(map[int]*CachedBlock),
		budget: budget,
	}
}

func (c *BlockCache) Add(b DataBlock) *CachedBlock {
	return c.AddProtected(b, 0, 0)
}

// addProtected adds b and evicts least-recently-used blocks outside the
// protected row range. Protected blocks may exceed the budget together; this
// prevents a visible viewport from continually evicting and reloading itself.
func (c *BlockCache) AddProtected(b DataBlock, protectStart, protectEnd int) *CachedBlock {
	start := b.Ref.StartRow
	if old, ok := c.blocks[start]; ok {
		c.usedBytes -= old.bytes
		delete(c.blocks, start)
	}

	c.clock++
	cb := &CachedBlock{
		DataBlock: b,
		bytes:     BlockDataBytes(b),
		used:      c.clock,
	}
	c.blocks[start] = cb
	c.usedBytes += cb.bytes

	for c.usedBytes > c.budget && len(c.blocks) > 1 {
		var victim *CachedBlock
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

func (c *BlockCache) Lookup(row int) *CachedBlock {
	var found *CachedBlock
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

func (c *BlockCache) SetFlags(startRow, seq int, flags map[Pos]struct{}) {
	if cb, ok := c.blocks[startRow]; ok {
		cb.FlagsSeq = seq
		cb.Flags = flags
	}
}

func (c *BlockCache) ClearFlags() {
	for _, cb := range c.blocks {
		cb.FlagsSeq = 0
		cb.Flags = nil
	}
}

func (c *BlockCache) Clear() {
	c.blocks = make(map[int]*CachedBlock)
	c.usedBytes = 0
	c.clock = 0
}

// visibleBlocks returns cached blocks intersecting [startRow, endRow), sorted
// by StartRow.
func (c *BlockCache) VisibleBlocks(startRow, endRow int) []*CachedBlock {
	var out []*CachedBlock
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
func (c *BlockCache) AllBlocks() []*CachedBlock {
	out := make([]*CachedBlock, 0, len(c.blocks))
	for _, cb := range c.blocks {
		out = append(out, cb)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].Ref.StartRow < out[j].Ref.StartRow
	})
	return out
}
