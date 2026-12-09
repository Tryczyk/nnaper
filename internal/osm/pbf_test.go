package osm

import (
	"bytes"
	"encoding/binary"
	"testing"
)

func appendVarint(dst []byte, v uint64) []byte {
	var buf [binary.MaxVarintLen64]byte
	n := binary.PutUvarint(buf[:], v)
	return append(dst, buf[:n]...)
}

func appendTag(dst []byte, fieldNum uint64, wireType uint64) []byte {
	return appendVarint(dst, (fieldNum<<3)|wireType)
}

func appendBytesField(dst []byte, fieldNum uint64, data []byte) []byte {
	dst = appendTag(dst, fieldNum, 2)
	dst = appendVarint(dst, uint64(len(data)))
	return append(dst, data...)
}

func encodeZigZag(v int64) uint64 {
	return uint64((v << 1) ^ (v >> 63))
}

func TestReadPBFFromReader_TruncatedHeaderErrors(t *testing.T) {
	err := ReadPBFFromReader(bytes.NewReader([]byte{0x00, 0x01}), Callbacks{})
	if err == nil {
		t.Fatal("expected error on truncated 2-byte header prefix, got nil")
	}
}

func TestDecodeBlob_RejectsOversizedDeclaredRawSize(t *testing.T) {
	var blob []byte
	blob = appendTag(blob, 2, 0)
	blob = appendVarint(blob, uint64(maxBlobDecodedBytes+1024))
	blob = appendBytesField(blob, 3, []byte{0x78, 0x9c}) // minimal zlib header
	if _, err := decodeBlob(blob); err == nil {
		t.Fatal("expected error when declared rawSize exceeds maxBlobDecodedBytes")
	}
}

func TestParseDenseNodes_OverflowTagIndexDoesNotPanic(t *testing.T) {
	var idBytes, latBytes, lonBytes, kvBytes []byte
	idBytes = appendVarint(idBytes, encodeZigZag(100))
	latBytes = appendVarint(latBytes, encodeZigZag(1000))
	lonBytes = appendVarint(lonBytes, encodeZigZag(2000))
	// Key index with bit 63 set (would become negative if cast to int on 64-bit)
	kvBytes = appendVarint(kvBytes, 0xffffffffffffffff)
	kvBytes = appendVarint(kvBytes, 1)
	kvBytes = appendVarint(kvBytes, 0)

	var dense []byte
	dense = appendBytesField(dense, 1, idBytes)
	dense = appendBytesField(dense, 8, latBytes)
	dense = appendBytesField(dense, 9, lonBytes)
	dense = appendBytesField(dense, 10, kvBytes)

	var got []NodeData
	parseDenseNodes(dense, []string{"", "k", "v"}, 100, 0, 0, func(n NodeData) {
		got = append(got, n)
	})
	if len(got) != 1 || got[0].ID != 100 {
		t.Fatalf("unexpected dense nodes result: %+v", got)
	}
	if len(got[0].Tags) != 0 {
		t.Fatalf("expected invalid overflow tag index to be ignored, got %+v", got[0].Tags)
	}
}

func TestParseWayAndRelation_UnpackedFields(t *testing.T) {
	st := []string{"", "highway", "residential", "outer"}

	// Unpacked Way: id=42, keys=[1], vals=[2], refs delta [10, +5 -> 15]
	var wayBytes []byte
	wayBytes = appendTag(wayBytes, 1, 0)
	wayBytes = appendVarint(wayBytes, 42)
	wayBytes = appendTag(wayBytes, 2, 0)
	wayBytes = appendVarint(wayBytes, 1)
	wayBytes = appendTag(wayBytes, 3, 0)
	wayBytes = appendVarint(wayBytes, 2)
	wayBytes = appendTag(wayBytes, 8, 0)
	wayBytes = appendVarint(wayBytes, encodeZigZag(10))
	wayBytes = appendTag(wayBytes, 8, 0)
	wayBytes = appendVarint(wayBytes, encodeZigZag(5))

	w, ok := parseWay(wayBytes, st)
	if !ok || w.ID != 42 || len(w.NodeIDs) != 2 || w.NodeIDs[0] != 10 || w.NodeIDs[1] != 15 || w.Tags["highway"] != "residential" {
		t.Fatalf("unpacked parseWay failed: ok=%v, w=%+v", ok, w)
	}

	// Unpacked Relation: id=7, member way 42 with role "outer" (st[3])
	var relBytes []byte
	relBytes = appendTag(relBytes, 1, 0)
	relBytes = appendVarint(relBytes, 7)
	relBytes = appendTag(relBytes, 8, 0)
	relBytes = appendVarint(relBytes, 3)
	relBytes = appendTag(relBytes, 9, 0)
	relBytes = appendVarint(relBytes, encodeZigZag(42))
	relBytes = appendTag(relBytes, 10, 0)
	relBytes = appendVarint(relBytes, 1)

	r, ok := parseRelation(relBytes, st)
	if !ok || r.ID != 7 || len(r.Members) != 1 || r.Members[0].ID != 42 || r.Members[0].Type != 1 || r.Members[0].Role != "outer" {
		t.Fatalf("unpacked parseRelation failed: ok=%v, r=%+v", ok, r)
	}
}
