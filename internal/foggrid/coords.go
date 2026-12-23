package foggrid

import (
	"encoding/binary"
	"math"
	"math/bits"
)

const (
	ZCell      = 20
	ZChunk     = 12
	ChunkShift = ZCell - ZChunk // 8 -> 256x256 cells per chunk
	ChunkDim   = 1 << ChunkShift
	ChunkCells = ChunkDim * ChunkDim
	ChunkWords = ChunkCells / 64 // 1024 uint64s
	ChunkBytes = ChunkWords * 8  // 8192 bytes

	GridDim       = 1 << ZCell  // 1,048,576 cells globally
	ChunkGridDim  = 1 << ZChunk // 4,096 chunks globally
	SummaryBytes  = 32          // 16x16 bits
	EarthCircumM  = 40075016.68557849
	MaxMercatorLa = 85.0511287
)

// ChunkCoord identifies a ZChunk (z=12) grid block.
type ChunkCoord struct {
	X int32
	Y int32
}

// ChunkBox is an inclusive bounding box of chunk coordinates.
type ChunkBox struct {
	MinX int32
	MinY int32
	MaxX int32
	MaxY int32
}

func (b ChunkBox) Contains(c ChunkCoord) bool {
	return c.X >= b.MinX && c.X <= b.MaxX && c.Y >= b.MinY && c.Y <= b.MaxY
}

// ChunkBits stores a 256x256 bitplane (row-major: idx = ly*256 + lx).
type ChunkBits [ChunkWords]uint64

func (b *ChunkBits) Set(lx, ly int) {
	idx := ly*ChunkDim + lx
	b[idx>>6] |= 1 << (uint(idx) & 63)
}

func (b *ChunkBits) Clear(lx, ly int) {
	idx := ly*ChunkDim + lx
	b[idx>>6] &^= 1 << (uint(idx) & 63)
}

func (b *ChunkBits) Get(lx, ly int) bool {
	if b == nil {
		return false
	}
	idx := ly*ChunkDim + lx
	return (b[idx>>6] & (1 << (uint(idx) & 63))) != 0
}

func (b *ChunkBits) Or(other *ChunkBits) {
	if other == nil {
		return
	}
	for i := 0; i < ChunkWords; i++ {
		b[i] |= other[i]
	}
}

func (b *ChunkBits) AndNot(other *ChunkBits) {
	if other == nil {
		return
	}
	for i := 0; i < ChunkWords; i++ {
		b[i] &^= other[i]
	}
}

func (b *ChunkBits) PopCount() int {
	if b == nil {
		return 0
	}
	total := 0
	for i := 0; i < ChunkWords; i++ {
		if b[i] != 0 {
			total += bits.OnesCount64(b[i])
		}
	}
	return total
}

func (b *ChunkBits) IsEmpty() bool {
	if b == nil {
		return true
	}
	for i := 0; i < ChunkWords; i++ {
		if b[i] != 0 {
			return false
		}
	}
	return true
}

func (b *ChunkBits) ToBytes() []byte {
	out := make([]byte, ChunkBytes)
	if b == nil {
		return out
	}
	for i := 0; i < ChunkWords; i++ {
		binary.LittleEndian.PutUint64(out[i*8:(i+1)*8], b[i])
	}
	return out
}

func ChunkBitsFromBytes(data []byte) *ChunkBits {
	var out ChunkBits
	if len(data) < ChunkBytes {
		return &out
	}
	for i := 0; i < ChunkWords; i++ {
		out[i] = binary.LittleEndian.Uint64(data[i*8 : (i+1)*8])
	}
	return &out
}

// BuildSummary16x16 computes a 16x16 macro-block OR summary (32 bytes)
// where each bit is 1 iff any of its 16x16 subcells is set in a or b.
func BuildSummary16x16(a, b *ChunkBits) [SummaryBytes]byte {
	var sum [SummaryBytes]byte
	for my := 0; my < 16; my++ {
		y0 := my * 16
		for mx := 0; mx < 16; mx++ {
			wordOff := mx >> 2      // 0..3 (4 words per 256-bit row)
			shift := uint((mx & 3) * 16)
			mask := uint64(0xFFFF) << shift
			anySet := false
			for dy := 0; dy < 16; dy++ {
				wIdx := (y0+dy)*4 + wordOff
				var w uint64
				if a != nil {
					w |= a[wIdx]
				}
				if b != nil {
					w |= b[wIdx]
				}
				if (w & mask) != 0 {
					anySet = true
					break
				}
			}
			if anySet {
				bitIdx := my*16 + mx
				sum[bitIdx>>3] |= 1 << (uint(bitIdx) & 7)
			}
		}
	}
	return sum
}

// LonLatToGrid20 converts WGS84 (lon, lat) into continuous ZCell=20 Web Mercator grid coordinates.
func LonLatToGrid20(lon, lat float64) (fx, fy float64) {
	if lat > MaxMercatorLa {
		lat = MaxMercatorLa
	} else if lat < -MaxMercatorLa {
		lat = -MaxMercatorLa
	}
	for lon < -180.0 {
		lon += 360.0
	}
	for lon > 180.0 {
		lon -= 360.0
	}
	n := float64(GridDim)
	fx = (lon + 180.0) / 360.0 * n
	latRad := lat * math.Pi / 180.0
	fy = (1.0 - math.Log(math.Tan(latRad)+1.0/math.Cos(latRad))/math.Pi) * 0.5 * n
	if fx < 0 {
		fx = 0
	} else if fx >= n {
		fx = n - 1e-6
	}
	if fy < 0 {
		fy = 0
	} else if fy >= n {
		fy = n - 1e-6
	}
	return fx, fy
}

// Grid20ToChunkLocal splits global ZCell=20 coordinates into chunk and local [0..255] indices.
func Grid20ToChunkLocal(gx, gy int) (ChunkCoord, int, int) {
	if gx < 0 {
		gx = 0
	} else if gx >= GridDim {
		gx = GridDim - 1
	}
	if gy < 0 {
		gy = 0
	} else if gy >= GridDim {
		gy = GridDim - 1
	}
	return ChunkCoord{
		X: int32(gx >> ChunkShift),
		Y: int32(gy >> ChunkShift),
	}, gx & (ChunkDim - 1), gy & (ChunkDim - 1)
}

// ChunkCellAreaKm2 returns the true ground area (km²) of a single ZCell=20 square
// at the center latitude of chunkY.
func ChunkCellAreaKm2(chunkY int32) float64 {
	yNorm := (float64(chunkY) + 0.5) / float64(ChunkGridDim)
	latRad := math.Atan(math.Sinh(math.Pi * (1.0 - 2.0*yNorm)))
	cellSideM := (EarthCircumM / float64(GridDim)) * math.Cos(latRad)
	return (cellSideM * cellSideM) / 1e6
}

// NominalCellSizeMeters returns the ground side length (meters) of a ZCell=20 square at latDeg.
func NominalCellSizeMeters(latDeg float64) float64 {
	return (EarthCircumM / float64(GridDim)) * math.Cos(latDeg*math.Pi/180.0)
}

// HaversineMeters returns geodesic distance in meters between two WGS84 points.
func HaversineMeters(lat1, lon1, lat2, lon2 float64) float64 {
	const R = 6371000.0
	dLat := (lat2 - lat1) * math.Pi / 180.0
	dLon := (lon2 - lon1) * math.Pi / 180.0
	la1 := lat1 * math.Pi / 180.0
	la2 := lat2 * math.Pi / 180.0
	a := math.Sin(dLat/2)*math.Sin(dLat/2) + math.Cos(la1)*math.Cos(la2)*math.Sin(dLon/2)*math.Sin(dLon/2)
	if a < 0 {
		a = 0
	} else if a > 1 {
		a = 1
	}
	return 2 * R * math.Atan2(math.Sqrt(a), math.Sqrt(1-a))
}

// RasterizeSegmentSupercover visits every ZCell=20 grid square intersected by
// the continuous segment (fx0, fy0) -> (fx1, fy1) using 4-connected supercover DDA,
// expanded by Chebyshev radius (0 = centerline, 1 = 3x3 corridor).
func RasterizeSegmentSupercover(fx0, fy0, fx1, fy1 float64, radius int, visit func(gx, gy int)) {
	x0 := int(math.Floor(fx0))
	y0 := int(math.Floor(fy0))
	x1 := int(math.Floor(fx1))
	y1 := int(math.Floor(fy1))

	emitCell := func(cx, cy int) {
		if radius <= 0 {
			if cx >= 0 && cx < GridDim && cy >= 0 && cy < GridDim {
				visit(cx, cy)
			}
			return
		}
		for dy := -radius; dy <= radius; dy++ {
			ny := cy + dy
			if ny < 0 || ny >= GridDim {
				continue
			}
			for dx := -radius; dx <= radius; dx++ {
				nx := cx + dx
				if nx >= 0 && nx < GridDim {
					visit(nx, ny)
				}
			}
		}
	}

	emitCell(x0, y0)
	if x0 == x1 && y0 == y1 {
		return
	}

	dx := fx1 - fx0
	dy := fy1 - fy0
	stepX := 1
	if dx < 0 {
		stepX = -1
	}
	stepY := 1
	if dy < 0 {
		stepY = -1
	}

	tDeltaX := math.Inf(1)
	tMaxX := math.Inf(1)
	if dx != 0 {
		tDeltaX = math.Abs(1.0 / dx)
		if dx > 0 {
			tMaxX = (float64(x0+1) - fx0) / dx
		} else {
			tMaxX = (fx0 - float64(x0)) / (-dx)
		}
	}

	tDeltaY := math.Inf(1)
	tMaxY := math.Inf(1)
	if dy != 0 {
		tDeltaY = math.Abs(1.0 / dy)
		if dy > 0 {
			tMaxY = (float64(y0+1) - fy0) / dy
		} else {
			tMaxY = (fy0 - float64(y0)) / (-dy)
		}
	}

	cx, cy := x0, y0
	maxSteps := int(math.Abs(float64(x1-x0))+math.Abs(float64(y1-y0))) + 4
	for steps := 0; steps < maxSteps && (cx != x1 || cy != y1); steps++ {
		if math.Abs(tMaxX-tMaxY) < 1e-9 {
			// Corner hit: emit both orthogonal neighbors so the trace is strictly 4-connected.
			emitCell(cx+stepX, cy)
			emitCell(cx, cy+stepY)
			cx += stepX
			cy += stepY
			tMaxX += tDeltaX
			tMaxY += tDeltaY
			emitCell(cx, cy)
		} else if tMaxX < tMaxY {
			cx += stepX
			tMaxX += tDeltaX
			emitCell(cx, cy)
		} else {
			cy += stepY
			tMaxY += tDeltaY
			emitCell(cx, cy)
		}
	}
	if cx != x1 || cy != y1 {
		emitCell(x1, y1)
	}
}
