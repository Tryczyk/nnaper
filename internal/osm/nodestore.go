package osm

import (
	"bufio"
	"container/heap"
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"os"
	"slices"
)

const (
	defaultNodeStoreChunkLimit = 2_000_000 // ~32 MB in-memory buffer before spilling a sorted chunk
	nodeRecordDiskBytes        = 10        // 8 bytes int64 ID + 1 byte occ + 1 byte deg
	coordUnset                 = int32(math.MinInt32)
	maxNodeCounter             = uint8(250)
)

type nodeRef struct {
	id  int64
	occ uint8
	deg uint8
}

// compactNodeStore stores only the OSM node IDs referenced by relevant ways/relations
// in flat, pointer-free typed slices so Go's GC overhead stays near zero for country-scale PBFs.
// During Pass 1 it buffers additions and spills sorted chunks to disk if needed,
// then k-way merges them into exact-sized slices before Pass 2 populates coordinates.
type compactNodeStore struct {
	chunkLimit int
	tempDir    string
	buf        []nodeRef
	chunkFiles []string

	ids        []int64
	occ        []uint8
	deg        []uint8
	latE7      []int32
	lonE7      []int32
	lastCursor int
}

func newCompactNodeStore(chunkLimit int) *compactNodeStore {
	if chunkLimit <= 0 {
		chunkLimit = defaultNodeStoreChunkLimit
	}
	return &compactNodeStore{
		chunkLimit: chunkLimit,
		tempDir:    os.TempDir(),
		buf:        make([]nodeRef, 0, min(chunkLimit, 65_536)),
	}
}

func satAdd250(a, b uint8) uint8 {
	sum := int(a) + int(b)
	if sum > int(maxNodeCounter) {
		return maxNodeCounter
	}
	return uint8(sum)
}

func (s *compactNodeStore) Add(id int64, occInc, degInc uint8) error {
	s.buf = append(s.buf, nodeRef{
		id:  id,
		occ: min(occInc, maxNodeCounter),
		deg: min(degInc, maxNodeCounter),
	})
	if len(s.buf) >= s.chunkLimit {
		return s.spillChunk()
	}
	return nil
}

func sortAndCompactRefs(refs []nodeRef) []nodeRef {
	if len(refs) == 0 {
		return nil
	}
	slices.SortFunc(refs, func(a, b nodeRef) int {
		if a.id < b.id {
			return -1
		}
		if a.id > b.id {
			return 1
		}
		return 0
	})
	out := refs[:0]
	cur := refs[0]
	for i := 1; i < len(refs); i++ {
		if refs[i].id == cur.id {
			cur.occ = satAdd250(cur.occ, refs[i].occ)
			cur.deg = satAdd250(cur.deg, refs[i].deg)
		} else {
			out = append(out, cur)
			cur = refs[i]
		}
	}
	out = append(out, cur)
	return out
}

func (s *compactNodeStore) spillChunk() error {
	compacted := sortAndCompactRefs(s.buf)
	if len(compacted) == 0 {
		s.buf = s.buf[:0]
		return nil
	}
	f, err := os.CreateTemp(s.tempDir, "nnaper-nodes-*.bin")
	if err != nil {
		return fmt.Errorf("create node chunk: %w", err)
	}
	path := f.Name()
	bw := bufio.NewWriterSize(f, 256*1024)
	var rec [nodeRecordDiskBytes]byte
	for _, r := range compacted {
		binary.LittleEndian.PutUint64(rec[0:8], uint64(r.id))
		rec[8] = r.occ
		rec[9] = r.deg
		if _, err := bw.Write(rec[:]); err != nil {
			f.Close()
			_ = os.Remove(path)
			return fmt.Errorf("write node chunk: %w", err)
		}
	}
	if err := bw.Flush(); err != nil {
		f.Close()
		_ = os.Remove(path)
		return fmt.Errorf("flush node chunk: %w", err)
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(path)
		return fmt.Errorf("close node chunk: %w", err)
	}
	s.chunkFiles = append(s.chunkFiles, path)
	s.buf = s.buf[:0]
	return nil
}

func (s *compactNodeStore) FinalizeIDs() error {
	if len(s.chunkFiles) == 0 {
		compacted := sortAndCompactRefs(s.buf)
		s.allocSlices(len(compacted))
		for i, r := range compacted {
			s.ids[i] = r.id
			s.occ[i] = r.occ
			s.deg[i] = r.deg
			s.latE7[i] = coordUnset
		}
		s.buf = nil
		return nil
	}

	if len(s.buf) > 0 {
		if err := s.spillChunk(); err != nil {
			return err
		}
	}
	s.buf = nil

	mergedPath, uniqueCount, err := s.mergeChunksToDisk()
	s.removeChunkFiles()
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(mergedPath) }()

	s.allocSlices(uniqueCount)
	mf, err := os.Open(mergedPath)
	if err != nil {
		return fmt.Errorf("open merged nodes: %w", err)
	}
	defer mf.Close()

	br := bufio.NewReaderSize(mf, 256*1024)
	var rec [nodeRecordDiskBytes]byte
	for i := 0; i < uniqueCount; i++ {
		if _, err := io.ReadFull(br, rec[:]); err != nil {
			return fmt.Errorf("read merged nodes: %w", err)
		}
		s.ids[i] = int64(binary.LittleEndian.Uint64(rec[0:8]))
		s.occ[i] = rec[8]
		s.deg[i] = rec[9]
		s.latE7[i] = coordUnset
	}
	return nil
}

func (s *compactNodeStore) allocSlices(n int) {
	s.ids = make([]int64, n)
	s.occ = make([]uint8, n)
	s.deg = make([]uint8, n)
	s.latE7 = make([]int32, n)
	s.lonE7 = make([]int32, n)
	s.lastCursor = 0
}

type chunkCursor struct {
	ref   nodeRef
	idx   int
	read  *bufio.Reader
	file  *os.File
	eof   bool
}

type chunkMinHeap []*chunkCursor

func (h chunkMinHeap) Len() int           { return len(h) }
func (h chunkMinHeap) Less(i, j int) bool { return h[i].ref.id < h[j].ref.id }
func (h chunkMinHeap) Swap(i, j int)      { h[i], h[j] = h[j], h[i] }
func (h *chunkMinHeap) Push(x any)        { *h = append(*h, x.(*chunkCursor)) }
func (h *chunkMinHeap) Pop() any {
	old := *h
	n := len(old)
	item := old[n-1]
	*h = old[:n-1]
	return item
}

func readNextChunkRef(c *chunkCursor) error {
	var rec [nodeRecordDiskBytes]byte
	_, err := io.ReadFull(c.read, rec[:])
	if err == io.EOF {
		c.eof = true
		return nil
	}
	if err != nil {
		return err
	}
	c.ref = nodeRef{
		id:  int64(binary.LittleEndian.Uint64(rec[0:8])),
		occ: rec[8],
		deg: rec[9],
	}
	return nil
}

func (s *compactNodeStore) mergeChunksToDisk() (string, int, error) {
	cursors := make([]*chunkCursor, 0, len(s.chunkFiles))
	defer func() {
		for _, c := range cursors {
			if c.file != nil {
				_ = c.file.Close()
			}
		}
	}()

	h := make(chunkMinHeap, 0, len(s.chunkFiles))
	for i, path := range s.chunkFiles {
		f, err := os.Open(path)
		if err != nil {
			return "", 0, fmt.Errorf("open chunk %s: %w", path, err)
		}
		c := &chunkCursor{
			idx:  i,
			file: f,
			read: bufio.NewReaderSize(f, 64*1024),
		}
		cursors = append(cursors, c)
		if err := readNextChunkRef(c); err != nil {
			return "", 0, fmt.Errorf("read chunk %s: %w", path, err)
		}
		if !c.eof {
			h = append(h, c)
		}
	}
	heap.Init(&h)

	mf, err := os.CreateTemp(s.tempDir, "nnaper-nodes-merged-*.bin")
	if err != nil {
		return "", 0, fmt.Errorf("create merged node file: %w", err)
	}
	mergedPath := mf.Name()
	bw := bufio.NewWriterSize(mf, 256*1024)

	writeRec := func(r nodeRef) error {
		var rec [nodeRecordDiskBytes]byte
		binary.LittleEndian.PutUint64(rec[0:8], uint64(r.id))
		rec[8] = r.occ
		rec[9] = r.deg
		_, err := bw.Write(rec[:])
		return err
	}

	uniqueCount := 0
	var cur nodeRef
	hasCur := false

	for h.Len() > 0 {
		top := heap.Pop(&h).(*chunkCursor)
		if !hasCur {
			cur = top.ref
			hasCur = true
		} else if top.ref.id == cur.id {
			cur.occ = satAdd250(cur.occ, top.ref.occ)
			cur.deg = satAdd250(cur.deg, top.ref.deg)
		} else {
			if err := writeRec(cur); err != nil {
				mf.Close()
				_ = os.Remove(mergedPath)
				return "", 0, err
			}
			uniqueCount++
			cur = top.ref
		}

		if err := readNextChunkRef(top); err != nil {
			mf.Close()
			_ = os.Remove(mergedPath)
			return "", 0, err
		}
		if !top.eof {
			heap.Push(&h, top)
		}
	}
	if hasCur {
		if err := writeRec(cur); err != nil {
			mf.Close()
			_ = os.Remove(mergedPath)
			return "", 0, err
		}
		uniqueCount++
	}
	if err := bw.Flush(); err != nil {
		mf.Close()
		_ = os.Remove(mergedPath)
		return "", 0, err
	}
	if err := mf.Close(); err != nil {
		_ = os.Remove(mergedPath)
		return "", 0, err
	}
	return mergedPath, uniqueCount, nil
}

func (s *compactNodeStore) removeChunkFiles() {
	for _, p := range s.chunkFiles {
		_ = os.Remove(p)
	}
	s.chunkFiles = nil
}

func (s *compactNodeStore) Close() {
	s.removeChunkFiles()
	s.buf = nil
	s.ids = nil
	s.occ = nil
	s.deg = nil
	s.latE7 = nil
	s.lonE7 = nil
}

func (s *compactNodeStore) Len() int {
	return len(s.ids)
}

func (s *compactNodeStore) SetCoord(id int64, lat, lon float64) bool {
	if len(s.ids) == 0 {
		return false
	}
	idx := -1
	if s.lastCursor < len(s.ids) {
		curID := s.ids[s.lastCursor]
		if curID == id {
			idx = s.lastCursor
			s.lastCursor++
		} else if id > curID {
			lo := s.lastCursor + 1
			hi := lo
			step := 1
			for hi < len(s.ids) && s.ids[hi] < id {
				lo = hi + 1
				step <<= 1
				hi += step
			}
			end := hi + 1
			if end > len(s.ids) {
				end = len(s.ids)
			}
			pos, ok := slices.BinarySearch(s.ids[lo:end], id)
			s.lastCursor = lo + pos
			if ok {
				idx = lo + pos
				s.lastCursor = idx + 1
			}
		} else {
			if pos, ok := slices.BinarySearch(s.ids, id); ok {
				idx = pos
			}
		}
	} else {
		if pos, ok := slices.BinarySearch(s.ids, id); ok {
			idx = pos
		}
	}
	if idx < 0 {
		return false
	}
	s.latE7[idx] = int32(math.Round(lat * 1e7))
	s.lonE7[idx] = int32(math.Round(lon * 1e7))
	return true
}

func (s *compactNodeStore) Get(id int64) (lat, lon float64, ok bool) {
	pos, found := slices.BinarySearch(s.ids, id)
	if !found || s.latE7[pos] == coordUnset {
		return 0, 0, false
	}
	return float64(s.latE7[pos]) / 1e7, float64(s.lonE7[pos]) / 1e7, true
}

func (s *compactNodeStore) Occ(id int64) uint8 {
	pos, found := slices.BinarySearch(s.ids, id)
	if !found {
		return 0
	}
	return s.occ[pos]
}

func (s *compactNodeStore) Deg(id int64) uint8 {
	pos, found := slices.BinarySearch(s.ids, id)
	if !found {
		return 0
	}
	return s.deg[pos]
}
