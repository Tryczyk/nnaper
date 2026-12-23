package foggrid

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"sort"
)

const (
	mvtExtent = 4096
	fogR      = 6
	fogG      = 11
	fogB      = 23
	fogAlpha  = 190
)

// ScopeChunk holds the discovered cell masks for a single ZChunk block.
type ScopeChunk struct {
	Route      ChunkBits
	Enclosed   ChunkBits
	Summary16  [SummaryBytes]byte
	RouteCnt   int
	EncloseCnt int
}

func (sc *ScopeChunk) IsDiscovered(lx, ly int) bool {
	if sc == nil {
		return false
	}
	return sc.Route.Get(lx, ly) || sc.Enclosed.Get(lx, ly)
}

func (sc *ScopeChunk) IsMacro16Discovered(mx, my int) bool {
	if sc == nil {
		return false
	}
	bit := my*16 + mx
	return (sc.Summary16[bit>>3] & (1 << (uint(bit) & 7))) != 0
}

// GridSnapshot is an immutable in-memory view of a user's or profile's discovery grid.
type GridSnapshot struct {
	Chunks       map[ChunkCoord]*ScopeChunk
	RouteCells   int64
	EncloseCells int64
	RouteKm2     float64
	EnclosedKm2  float64
}

func (g *GridSnapshot) IsCellDiscovered(gx, gy int) bool {
	if g == nil || len(g.Chunks) == 0 || gy < 0 || gy >= GridDim {
		return false
	}
	for gx < 0 {
		gx += GridDim
	}
	for gx >= GridDim {
		gx -= GridDim
	}
	cc := ChunkCoord{X: int32(gx >> ChunkShift), Y: int32(gy >> ChunkShift)}
	sc := g.Chunks[cc]
	if sc == nil {
		return false
	}
	return sc.IsDiscovered(gx&(ChunkDim-1), gy&(ChunkDim-1))
}

// SampleTileFogGrid samples the undiscovered fog boolean grid for slippy tile (z, tx, ty)
// with a 1-cell margin [-1 .. n] on all four sides (stride = n+2).
func SampleTileFogGrid(snap *GridSnapshot, z, tx, ty int) (n int, padded []bool, allFog bool, allClear bool) {
	switch {
	case z >= 20:
		n = 1
	case z >= 12:
		n = 1 << (20 - z)
	case z >= 4:
		n = 256
	default:
		n = 1 << (z + 4)
	}

	stride := n + 2
	padded = make([]bool, stride*stride)
	for i := range padded {
		padded[i] = true
	}
	if snap == nil || len(snap.Chunks) == 0 {
		return n, padded, true, false
	}

	if z >= 20 {
		shift := uint(z - 20)
		for iy := -1; iy <= 1; iy++ {
			gy := (ty + iy) >> shift
			for ix := -1; ix <= 1; ix++ {
				gx := (tx + ix) >> shift
				if snap.IsCellDiscovered(gx, gy) {
					padded[(iy+1)*stride+(ix+1)] = false
				}
			}
		}
	} else if z >= 12 {
		baseGX := tx * n
		baseGY := ty * n
		for iy := -1; iy <= n; iy++ {
			gy := baseGY + iy
			for ix := -1; ix <= n; ix++ {
				gx := baseGX + ix
				if snap.IsCellDiscovered(gx, gy) {
					padded[(iy+1)*stride+(ix+1)] = false
				}
			}
		}
	} else if z >= 8 {
		sub := 1 << (12 - z)
		baseGX := tx * 256 * sub
		baseGY := ty * 256 * sub
		for iy := -1; iy <= n; iy++ {
			gy0 := baseGY + iy*sub
			if gy0 < 0 || gy0 >= GridDim {
				continue
			}
			cy := int32(gy0 >> ChunkShift)
			ly0 := gy0 & (ChunkDim - 1)
			for ix := -1; ix <= n; ix++ {
				gx0 := baseGX + ix*sub
				for gx0 < 0 {
					gx0 += GridDim
				}
				for gx0 >= GridDim {
					gx0 -= GridDim
				}
				cx := int32(gx0 >> ChunkShift)
				sc := snap.Chunks[ChunkCoord{X: cx, Y: cy}]
				if sc == nil {
					continue
				}
				lx0 := gx0 & (ChunkDim - 1)
				if sub == 16 {
					if sc.IsMacro16Discovered(lx0>>4, ly0>>4) {
						padded[(iy+1)*stride+(ix+1)] = false
					}
				} else if blockAnyDiscovered(sc, lx0, ly0, sub) {
					padded[(iy+1)*stride+(ix+1)] = false
				}
			}
		}
	} else {
		const macroGlobal = 1 << 16
		tileMacroSpan := macroGlobal >> uint(z)
		baseMX := tx * tileMacroSpan
		baseMY := ty * tileMacroSpan
		macroPerSample := tileMacroSpan / n
		if macroPerSample < 1 {
			macroPerSample = 1
		}
		minMY := baseMY - macroPerSample
		maxMY := baseMY + (n+1)*macroPerSample
		minCY := int32(max(0, minMY>>4))
		maxCY := int32(min(ChunkGridDim-1, maxMY>>4))

		for cc, sc := range snap.Chunks {
			if sc == nil || cc.Y < minCY || cc.Y > maxCY {
				continue
			}
			for my := 0; my < 16; my++ {
				gmy := int(cc.Y)*16 + my
				iy := floorDiv(gmy-baseMY, macroPerSample)
				if iy < -1 || iy > n {
					continue
				}
				for mx := 0; mx < 16; mx++ {
					if !sc.IsMacro16Discovered(mx, my) {
						continue
					}
					gmx := int(cc.X)*16 + mx
					ix := floorDiv(gmx-baseMX, macroPerSample)
					if ix >= -1 && ix <= n {
						padded[(iy+1)*stride+(ix+1)] = false
					}
				}
			}
		}
	}

	allFog = true
	allClear = true
	for _, f := range padded {
		if f {
			allClear = false
		} else {
			allFog = false
		}
		if !allFog && !allClear {
			break
		}
	}
	return n, padded, allFog, allClear
}

func blockAnyDiscovered(sc *ScopeChunk, lx0, ly0, sub int) bool {
	wordOff := lx0 >> 6
	bitOff := uint(lx0 & 63)
	var mask uint64
	if sub >= 64 {
		mask = ^uint64(0)
	} else {
		mask = ((uint64(1) << uint(sub)) - 1) << bitOff
	}
	for dy := 0; dy < sub; dy++ {
		wIdx := (ly0+dy)*4 + wordOff
		if ((sc.Route[wIdx] | sc.Enclosed[wIdx]) & mask) != 0 {
			return true
		}
	}
	return false
}

func floorDiv(a, b int) int {
	if a >= 0 {
		return a / b
	}
	return (a - b + 1) / b
}

type intPt struct {
	X int
	Y int
}

type tracedRing struct {
	pts      []intPt
	area2    int64
	sampleX2 int
	sampleY2 int
}

// RenderTileMVT dissolves adjacent undiscovered 25 m grid cells into minimal
// OGC/MVT v2.1 polygons (exterior CW rings + interior CCW holes) and encodes
// an application/vnd.mapbox-vector-tile payload with source-layer "fog".
func RenderTileMVT(snap *GridSnapshot, z, tx, ty int) []byte {
	n, padded, allFog, allClear := SampleTileFogGrid(snap, z, tx, ty)
	if allClear {
		return []byte{}
	}
	step := mvtExtent / n
	if allFog {
		ext := []intPt{
			{-step, -step},
			{mvtExtent + step, -step},
			{mvtExtent + step, mvtExtent + step},
			{-step, mvtExtent + step},
		}
		return encodeMVTLayerFog([][][]intPt{{ext}})
	}

	polygons := dissolvePaddedGrid(n, step, padded)
	if len(polygons) == 0 {
		return []byte{}
	}
	return encodeMVTLayerFog(polygons)
}

func dissolvePaddedGrid(n, step int, padded []bool) [][][]intPt {
	gDim := n + 2
	vStride := gDim + 1
	outEdges := make([]uint8, vStride*vStride)

	isFog := func(gx, gy int) bool {
		return padded[gy*gDim+gx]
	}

	for gy := 0; gy < gDim; gy++ {
		for gx := 0; gx < gDim; gx++ {
			if !isFog(gx, gy) {
				continue
			}
			if gy == 0 || !isFog(gx, gy-1) {
				outEdges[gy*vStride+gx] |= 1 << 0
			}
			if gx == gDim-1 || !isFog(gx+1, gy) {
				outEdges[gy*vStride+(gx+1)] |= 1 << 1
			}
			if gy == gDim-1 || !isFog(gx, gy+1) {
				outEdges[(gy+1)*vStride+(gx+1)] |= 1 << 2
			}
			if gx == 0 || !isFog(gx-1, gy) {
				outEdges[(gy+1)*vStride+gx] |= 1 << 3
			}
		}
	}

	dirDX := [4]int{1, 0, -1, 0}
	dirDY := [4]int{0, 1, 0, -1}
	fogCell2X := [4]int{1, -1, -1, 1}
	fogCell2Y := [4]int{1, 1, -1, -1}

	var exteriors []tracedRing
	var holes []tracedRing

	for startV := 0; startV < len(outEdges); startV++ {
		for outEdges[startV] != 0 {
			startDir := 0
			for (outEdges[startV] & (1 << uint(startDir))) == 0 {
				startDir++
			}
			outEdges[startV] &^= 1 << uint(startDir)

			sx := startV % vStride
			sy := startV / vStride
			sampleX2 := 2*sx + fogCell2X[startDir]
			sampleY2 := 2*sy + fogCell2Y[startDir]

			raw := make([]intPt, 0, 16)
			raw = append(raw, intPt{X: (sx - 1) * step, Y: (sy - 1) * step})

			curX := sx + dirDX[startDir]
			curY := sy + dirDY[startDir]
			inDir := startDir

			for {
				curV := curY*vStride + curX
				rightDir := (inDir + 1) & 3
				if curV == startV && (rightDir == startDir || outEdges[curV] == 0) {
					break
				}
				nextDir := -1
				for _, cand := range [3]int{rightDir, inDir, (inDir + 3) & 3} {
					if (outEdges[curV] & (1 << uint(cand))) != 0 {
						nextDir = cand
						break
					}
				}
				if nextDir < 0 {
					break
				}
				outEdges[curV] &^= 1 << uint(nextDir)
				if nextDir != inDir {
					raw = append(raw, intPt{X: (curX - 1) * step, Y: (curY - 1) * step})
				}
				curX += dirDX[nextDir]
				curY += dirDY[nextDir]
				inDir = nextDir
			}

			if len(raw) >= 3 {
				last := raw[len(raw)-1]
				first := raw[0]
				second := raw[1]
				if (last.X == first.X && first.X == second.X) || (last.Y == first.Y && first.Y == second.Y) {
					raw = raw[1:]
				}
			}
			if len(raw) < 3 {
				continue
			}

			var area2 int64
			for i := 0; i < len(raw); i++ {
				j := (i + 1) % len(raw)
				area2 += int64(raw[i].X)*int64(raw[j].Y) - int64(raw[j].X)*int64(raw[i].Y)
			}
			if area2 == 0 {
				continue
			}
			tr := tracedRing{
				pts:      raw,
				area2:    area2,
				sampleX2: (sampleX2 - 2) * step,
				sampleY2: (sampleY2 - 2) * step,
			}
			if area2 > 0 {
				exteriors = append(exteriors, tr)
			} else {
				holes = append(holes, tr)
			}
		}
	}

	if len(exteriors) == 0 {
		return nil
	}
	sort.Slice(exteriors, func(i, j int) bool {
		return exteriors[i].area2 < exteriors[j].area2
	})

	assigned := make([][][]intPt, len(exteriors))
	for i := range exteriors {
		assigned[i] = [][]intPt{exteriors[i].pts}
	}

	for _, h := range holes {
		px := h.sampleX2 / 2
		py := h.sampleY2 / 2
		for i := range exteriors {
			if exteriors[i].area2 <= -h.area2 {
				continue
			}
			if pointInOrthoRing(px, py, exteriors[i].pts) {
				assigned[i] = append(assigned[i], h.pts)
				break
			}
		}
	}
	return assigned
}

func pointInOrthoRing(px, py int, ring []intPt) bool {
	inside := false
	m := len(ring)
	for i, j := 0, m-1; i < m; j, i = i, i+1 {
		xi, yi := ring[i].X, ring[i].Y
		xj, yj := ring[j].X, ring[j].Y
		if (yi > py) != (yj > py) {
			xCross := xj + (py-yj)*(xi-xj)/(yi-yj)
			if px < xCross {
				inside = !inside
			}
		}
	}
	return inside
}

func encodeMVTLayerFog(polygons [][][]intPt) []byte {
	var layerBuf bytes.Buffer
	layerBuf.WriteByte(120)
	layerBuf.WriteByte(2)
	layerBuf.WriteByte(10)
	layerBuf.WriteByte(3)
	layerBuf.WriteString("fog")
	layerBuf.WriteByte(40)
	writeUvarint(&layerBuf, mvtExtent)

	var geomCmds []uint32
	var featBuf bytes.Buffer
	for idx, poly := range polygons {
		geomCmds = geomCmds[:0]
		cx, cy := 0, 0
		for _, ring := range poly {
			if len(ring) < 3 {
				continue
			}
			geomCmds = append(geomCmds, 9)
			geomCmds = append(geomCmds, zigzag32(ring[0].X-cx), zigzag32(ring[0].Y-cy))
			cx, cy = ring[0].X, ring[0].Y

			geomCmds = append(geomCmds, (uint32(len(ring)-1)<<3)|2)
			for i := 1; i < len(ring); i++ {
				geomCmds = append(geomCmds, zigzag32(ring[i].X-cx), zigzag32(ring[i].Y-cy))
				cx, cy = ring[i].X, ring[i].Y
			}
			geomCmds = append(geomCmds, 15)
		}
		if len(geomCmds) == 0 {
			continue
		}

		featBuf.Reset()
		featBuf.WriteByte(8)
		writeUvarint(&featBuf, uint64(idx+1))
		featBuf.WriteByte(24)
		featBuf.WriteByte(3)

		var packedGeom bytes.Buffer
		for _, cmd := range geomCmds {
			writeUvarint(&packedGeom, uint64(cmd))
		}
		featBuf.WriteByte(34)
		writeUvarint(&featBuf, uint64(packedGeom.Len()))
		featBuf.Write(packedGeom.Bytes())

		layerBuf.WriteByte(18)
		writeUvarint(&layerBuf, uint64(featBuf.Len()))
		layerBuf.Write(featBuf.Bytes())
	}

	var tileBuf bytes.Buffer
	tileBuf.WriteByte(26)
	writeUvarint(&tileBuf, uint64(layerBuf.Len()))
	tileBuf.Write(layerBuf.Bytes())
	return tileBuf.Bytes()
}

func zigzag32(n int) uint32 {
	v := int32(n)
	return uint32((v << 1) ^ (v >> 31))
}

func writeUvarint(buf *bytes.Buffer, v uint64) {
	for v >= 0x80 {
		buf.WriteByte(byte(v) | 0x80)
		v >>= 7
	}
	buf.WriteByte(byte(v))
}

// RenderTilePNG renders a backward-compatible 256x256 PNG fog tile directly from GridSnapshot.
func RenderTilePNG(snap *GridSnapshot, z, tx, ty int) ([]byte, error) {
	n, padded, _, _ := SampleTileFogGrid(snap, z, tx, ty)
	stride := n + 2
	img := image.NewNRGBA(image.Rect(0, 0, 256, 256))
	fogCol := color.NRGBA{R: fogR, G: fogG, B: fogB, A: fogAlpha}

	for py := 0; py < 256; py++ {
		iy := (py * n) >> 8
		rowOff := (iy + 1) * stride
		for px := 0; px < 256; px++ {
			ix := (px * n) >> 8
			if padded[rowOff+(ix+1)] {
				img.SetNRGBA(px, py, fogCol)
			}
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
