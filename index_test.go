package main

import "testing"

func TestCheckpointIndexSpillsAndBinarySearches(t *testing.T) {
	ix := newCheckpointIndex(48) // room for two blockRefs
	refs := []blockRef{{0, 2, 10}, {2, 1, 20}, {3, 3, 30}, {6, 2, 40}, {8, 1, 50}}
	for _, ref := range refs {
		if err := ix.append(ref); err != nil {
			t.Fatal(err)
		}
	}
	defer ix.close()
	if ix.count() != len(refs) {
		t.Fatalf("count=%d", ix.count())
	}
	for row := 0; row < 9; row++ {
		got, ok, err := ix.lookup(row)
		if err != nil || !ok {
			t.Fatalf("lookup(%d) = %+v,%v,%v", row, got, ok, err)
		}
		want := expectedRefForRow(t, refs, row)
		if got != want {
			t.Fatalf("lookup(%d) = %+v, want %+v", row, got, want)
		}
		if row < got.StartRow || row >= got.StartRow+got.Rows {
			t.Fatalf("lookup(%d) = %+v does not cover row", row, got)
		}
	}
	if _, ok, err := ix.lookup(9); err != nil || ok {
		t.Fatalf("lookup past end = ok:%v err:%v", ok, err)
	}
}

func TestCheckpointIndexMemoryLookup(t *testing.T) {
	ix := newCheckpointIndex(1024)
	refs := []blockRef{{0, 2, 10}, {2, 1, 20}, {3, 3, 30}, {6, 2, 40}, {8, 1, 50}}
	for _, ref := range refs {
		if err := ix.append(ref); err != nil {
			t.Fatal(err)
		}
	}
	defer ix.close()
	if ix.count() != len(refs) {
		t.Fatalf("count=%d", ix.count())
	}
	for row := 0; row < 9; row++ {
		got, ok, err := ix.lookup(row)
		if err != nil || !ok {
			t.Fatalf("lookup(%d) = %+v,%v,%v", row, got, ok, err)
		}
		want := expectedRefForRow(t, refs, row)
		if got != want {
			t.Fatalf("lookup(%d) = %+v, want %+v", row, got, want)
		}
	}
	if _, ok, err := ix.lookup(-1); err != nil || ok {
		t.Fatalf("lookup(-1) = ok:%v err:%v, want false,nil", ok, err)
	}
	if _, ok, err := ix.lookup(9); err != nil || ok {
		t.Fatalf("lookup(9) = ok:%v err:%v, want false,nil", ok, err)
	}

	late := newCheckpointIndex(1024)
	if err := late.append(blockRef{StartRow: 2, Rows: 3, Offset: 10}); err != nil {
		t.Fatal(err)
	}
	defer late.close()
	if _, ok, err := late.lookup(0); err != nil || ok {
		t.Fatalf("lookup before first entry = ok:%v err:%v, want false,nil", ok, err)
	}
}

func TestCheckpointIndexClosedErrors(t *testing.T) {
	ix := newCheckpointIndex(48)
	if err := ix.append(blockRef{0, 1, 10}); err != nil {
		t.Fatal(err)
	}
	if err := ix.append(blockRef{1, 1, 20}); err != nil {
		t.Fatal(err)
	}
	if err := ix.append(blockRef{2, 1, 30}); err != nil {
		t.Fatal(err)
	}
	if err := ix.close(); err != nil {
		t.Fatalf("first close = %v, want nil", err)
	}
	if err := ix.append(blockRef{3, 1, 40}); err == nil {
		t.Fatal("append after close = nil error, want error")
	}
	if _, _, err := ix.lookup(0); err == nil {
		t.Fatal("lookup after close = nil error, want error")
	}
	if err := ix.close(); err != nil {
		t.Fatalf("second close = %v, want nil", err)
	}
}

func expectedRefForRow(t *testing.T, refs []blockRef, row int) blockRef {
	t.Helper()
	for _, ref := range refs {
		if row >= ref.StartRow && row < ref.StartRow+ref.Rows {
			return ref
		}
	}
	t.Fatalf("no ref covers row %d", row)
	return blockRef{}
}
