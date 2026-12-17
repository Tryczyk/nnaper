package osm

import (
	"math"
	"testing"
)

func TestCompactNodeStore_SingleChunkAndCoords(t *testing.T) {
	ns := newCompactNodeStore(100)
	defer ns.Close()

	_ = ns.Add(30, 1, 2)
	_ = ns.Add(10, 1, 1)
	_ = ns.Add(20, 0, 0)
	_ = ns.Add(10, 1, 2)
	_ = ns.Add(30, 249, 249) // saturates at 250

	if err := ns.FinalizeIDs(); err != nil {
		t.Fatalf("FinalizeIDs: %v", err)
	}
	if ns.Len() != 3 {
		t.Fatalf("expected 3 unique IDs, got %d", ns.Len())
	}
	if ns.Occ(10) != 2 || ns.Deg(10) != 3 {
		t.Fatalf("unexpected node 10 counters: occ=%d deg=%d", ns.Occ(10), ns.Deg(10))
	}
	if ns.Occ(20) != 0 || ns.Deg(20) != 0 {
		t.Fatalf("unexpected node 20 counters: occ=%d deg=%d", ns.Occ(20), ns.Deg(20))
	}
	if ns.Occ(30) != 250 || ns.Deg(30) != 250 {
		t.Fatalf("expected saturation at 250, got occ=%d deg=%d", ns.Occ(30), ns.Deg(30))
	}

	if _, _, ok := ns.Get(10); ok {
		t.Fatal("expected node 10 coordinate to be unset before SetCoord")
	}

	// Out-of-order + monotonic SetCoord
	if !ns.SetCoord(30, 54.352025, 18.646638) {
		t.Fatal("expected SetCoord(30) to return true")
	}
	if ns.SetCoord(999, 50.0, 20.0) {
		t.Fatal("expected SetCoord(999) to return false")
	}
	if !ns.SetCoord(10, 52.229676, 21.012229) {
		t.Fatal("expected SetCoord(10) to return true")
	}
	if !ns.SetCoord(20, 50.064650, 19.944980) {
		t.Fatal("expected SetCoord(20) to return true")
	}

	lat, lon, ok := ns.Get(10)
	if !ok || math.Abs(lat-52.229676) > 1e-6 || math.Abs(lon-21.012229) > 1e-6 {
		t.Fatalf("unexpected node 10 coord: lat=%v lon=%v ok=%v", lat, lon, ok)
	}
	lat, lon, ok = ns.Get(30)
	if !ok || math.Abs(lat-54.352025) > 1e-6 || math.Abs(lon-18.646638) > 1e-6 {
		t.Fatalf("unexpected node 30 coord: lat=%v lon=%v ok=%v", lat, lon, ok)
	}
}

func TestCompactNodeStore_MultiChunkSpillAndMerge(t *testing.T) {
	// Force spilling every 5 additions across multiple chunks
	ns := newCompactNodeStore(5)
	defer ns.Close()
	ns.tempDir = t.TempDir()

	additions := []struct {
		id  int64
		occ uint8
		deg uint8
	}{
		{50, 1, 2}, {10, 1, 1}, {40, 1, 2}, {20, 1, 1}, {30, 1, 2},
		{10, 2, 3}, {60, 1, 1}, {30, 1, 1}, {5, 1, 1}, {50, 249, 250},
		{15, 0, 0}, {40, 1, 1}, {25, 1, 2}, {70, 1, 1},
	}
	for _, a := range additions {
		if err := ns.Add(a.id, a.occ, a.deg); err != nil {
			t.Fatalf("Add(%d): %v", a.id, err)
		}
	}
	if len(ns.chunkFiles) < 2 {
		t.Fatalf("expected >= 2 spilled chunks, got %d", len(ns.chunkFiles))
	}
	if err := ns.FinalizeIDs(); err != nil {
		t.Fatalf("FinalizeIDs: %v", err)
	}
	if ns.Len() != 10 {
		t.Fatalf("expected 10 unique IDs, got %d", ns.Len())
	}
	if ns.Occ(10) != 3 || ns.Deg(10) != 4 {
		t.Fatalf("unexpected merged node 10: occ=%d deg=%d", ns.Occ(10), ns.Deg(10))
	}
	if ns.Occ(50) != 250 || ns.Deg(50) != 250 {
		t.Fatalf("unexpected merged node 50 saturation: occ=%d deg=%d", ns.Occ(50), ns.Deg(50))
	}

	// Sequential SetCoord across all sorted IDs (plus missing IDs between them)
	for id := int64(5); id <= 75; id += 5 {
		ns.SetCoord(id, 51.0+float64(id)*0.01, 17.0+float64(id)*0.01)
	}
	for _, id := range []int64{5, 10, 15, 20, 25, 30, 40, 50, 60, 70} {
		lat, lon, ok := ns.Get(id)
		if !ok {
			t.Fatalf("expected coord for id=%d", id)
		}
		if math.Abs(lat-(51.0+float64(id)*0.01)) > 1e-6 || math.Abs(lon-(17.0+float64(id)*0.01)) > 1e-6 {
			t.Fatalf("bad coord for id=%d: (%v, %v)", id, lat, lon)
		}
	}
	if _, _, ok := ns.Get(35); ok {
		t.Fatal("expected unindexed id 35 to return false")
	}
}
