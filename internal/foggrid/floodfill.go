package foggrid

import "math/bits"

// drivableLoader returns the public drivable road cells of the given chunks; chunks without roads may be left out.
type drivableLoader func([]ChunkCoord) (map[ChunkCoord]*ChunkBits, error)

// ComputeEnclosedMasks runs a 2-pass 4-connected flood-fill over the chunk window win.
//
// Pass 1 marks all non-route cells reachable from the window perimeter (and from
// exterior-connected empty chunks, skipped in O(1) without allocating 8 KB arrays).
//
// Pass 2 inspects every remaining enclosed 4-connected component C of non-route cells:
//   - If C contains ZERO uncovered public drivable OSM road cells,
//     every cell in C is marked visited_by_enclosure (enclosed_mask = 1).
//   - If C contains ANY uncovered public drivable OSM road cell, C stays unvisited.
func ComputeEnclosedMasks(
	routeChunks map[ChunkCoord]*ChunkBits,
	loadDrivable drivableLoader,
	win ChunkBox,
	prevEnclosed map[ChunkCoord]*ChunkBits,
	isPartialWindow bool,
) (map[ChunkCoord]*ChunkBits, error) {
	result := make(map[ChunkCoord]*ChunkBits)
	if len(routeChunks) == 0 || win.MaxX < win.MinX || win.MaxY < win.MinY {
		return result, nil
	}

	wChunks := int(win.MaxX - win.MinX + 1)
	hChunks := int(win.MaxY - win.MinY + 1)
	totalChunks := wChunks * hChunks
	if totalChunks <= 0 {
		return result, nil
	}

	chunkIndex := func(cx, cy int32) int {
		return int(cy-win.MinY)*wChunks + int(cx-win.MinX)
	}

	// Step 0: Chunk-level BFS to identify empty chunks connected to the exterior.
	emptyChunk := make([]bool, totalChunks)
	exteriorEmpty := make([]bool, totalChunks)
	chunkQueue := make([]int, 0, totalChunks)

	for cy := win.MinY; cy <= win.MaxY; cy++ {
		for cx := win.MinX; cx <= win.MaxX; cx++ {
			idx := chunkIndex(cx, cy)
			rc := routeChunks[ChunkCoord{X: cx, Y: cy}]
			if rc == nil || rc.IsEmpty() {
				emptyChunk[idx] = true
				onBorder := cx == win.MinX || cx == win.MaxX || cy == win.MinY || cy == win.MaxY
				if onBorder {
					if isPartialWindow {
						if pe := prevEnclosed[ChunkCoord{X: cx, Y: cy}]; pe != nil && !pe.IsEmpty() {
							continue
						}
					}
					exteriorEmpty[idx] = true
					chunkQueue = append(chunkQueue, idx)
				}
			}
		}
	}

	for head := 0; head < len(chunkQueue); head++ {
		idx := chunkQueue[head]
		lx := idx % wChunks
		ly := idx / wChunks
		neighbors := [4][2]int{{lx - 1, ly}, {lx + 1, ly}, {lx, ly - 1}, {lx, ly + 1}}
		for _, nb := range neighbors {
			if nb[0] < 0 || nb[0] >= wChunks || nb[1] < 0 || nb[1] >= hChunks {
				continue
			}
			nIdx := nb[1]*wChunks + nb[0]
			if emptyChunk[nIdx] && !exteriorEmpty[nIdx] {
				exteriorEmpty[nIdx] = true
				chunkQueue = append(chunkQueue, nIdx)
			}
		}
	}

	// Allocate visited bitplanes only for active (non-exteriorEmpty) chunks.
	extVisited := make([]*ChunkBits, totalChunks)
	compVisited := make([]*ChunkBits, totalChunks)
	var active []ChunkCoord
	for i := 0; i < totalChunks; i++ {
		if !exteriorEmpty[i] {
			extVisited[i] = &ChunkBits{}
			compVisited[i] = &ChunkBits{}
			active = append(active, ChunkCoord{X: win.MinX + int32(i%wChunks), Y: win.MinY + int32(i/wChunks)})
		}
	}
	drivable, err := loadDrivable(active)
	if err != nil {
		return nil, err
	}

	// Pack cell coordinates into uint64: (chunkIdx << 16) | (ly << 8) | lx
	queue := make([]uint64, 0, 16384)
	enqueueExt := func(cIdx, lx, ly int) {
		if exteriorEmpty[cIdx] {
			return
		}
		cx := win.MinX + int32(cIdx%wChunks)
		cy := win.MinY + int32(cIdx/wChunks)
		if rc := routeChunks[ChunkCoord{X: cx, Y: cy}]; rc != nil && rc.Get(lx, ly) {
			return
		}
		if extVisited[cIdx].Get(lx, ly) {
			return
		}
		extVisited[cIdx].Set(lx, ly)
		queue = append(queue, (uint64(cIdx)<<16)|(uint64(ly)<<8)|uint64(lx))
	}

	// Seed Pass 1 exterior flood-fill from window perimeter and adjacent exteriorEmpty chunks.
	for cy := win.MinY; cy <= win.MaxY; cy++ {
		for cx := win.MinX; cx <= win.MaxX; cx++ {
			cIdx := chunkIndex(cx, cy)
			if exteriorEmpty[cIdx] {
				continue
			}
			pe := prevEnclosed[ChunkCoord{X: cx, Y: cy}]
			seedBorderCell := func(lx, ly int, fromEmptyNeighbor bool) {
				if isPartialWindow && !fromEmptyNeighbor && pe != nil && pe.Get(lx, ly) {
					return
				}
				enqueueExt(cIdx, lx, ly)
			}

			// Top edge
			if cy == win.MinY {
				for lx := 0; lx < ChunkDim; lx++ {
					seedBorderCell(lx, 0, false)
				}
			} else if exteriorEmpty[chunkIndex(cx, cy-1)] {
				for lx := 0; lx < ChunkDim; lx++ {
					seedBorderCell(lx, 0, true)
				}
			}
			// Bottom edge
			if cy == win.MaxY {
				for lx := 0; lx < ChunkDim; lx++ {
					seedBorderCell(lx, ChunkDim-1, false)
				}
			} else if exteriorEmpty[chunkIndex(cx, cy+1)] {
				for lx := 0; lx < ChunkDim; lx++ {
					seedBorderCell(lx, ChunkDim-1, true)
				}
			}
			// Left edge
			if cx == win.MinX {
				for ly := 0; ly < ChunkDim; ly++ {
					seedBorderCell(0, ly, false)
				}
			} else if exteriorEmpty[chunkIndex(cx-1, cy)] {
				for ly := 0; ly < ChunkDim; ly++ {
					seedBorderCell(0, ly, true)
				}
			}
			// Right edge
			if cx == win.MaxX {
				for ly := 0; ly < ChunkDim; ly++ {
					seedBorderCell(ChunkDim-1, ly, false)
				}
			} else if exteriorEmpty[chunkIndex(cx+1, cy)] {
				for ly := 0; ly < ChunkDim; ly++ {
					seedBorderCell(ChunkDim-1, ly, true)
				}
			}
		}
	}

	stepNeighbor := func(cIdx, lx, ly, dx, dy int) (int, int, int, bool) {
		nx, ny := lx+dx, ly+dy
		if nx >= 0 && nx < ChunkDim && ny >= 0 && ny < ChunkDim {
			return cIdx, nx, ny, true
		}
		cx := cIdx % wChunks
		cy := cIdx / wChunks
		if nx < 0 {
			cx--
			nx = ChunkDim - 1
		} else if nx >= ChunkDim {
			cx++
			nx = 0
		}
		if ny < 0 {
			cy--
			ny = ChunkDim - 1
		} else if ny >= ChunkDim {
			cy++
			ny = 0
		}
		if cx < 0 || cx >= wChunks || cy < 0 || cy >= hChunks {
			return 0, 0, 0, false
		}
		return cy*wChunks + cx, nx, ny, true
	}

	// Pass 1: BFS exterior cells.
	for head := 0; head < len(queue); head++ {
		code := queue[head]
		cIdx := int(code >> 16)
		ly := int((code >> 8) & 0xFF)
		lx := int(code & 0xFF)

		for _, d := range [4][2]int{{-1, 0}, {1, 0}, {0, -1}, {0, 1}} {
			nIdx, nx, ny, ok := stepNeighbor(cIdx, lx, ly, d[0], d[1])
			if ok {
				enqueueExt(nIdx, nx, ny)
			}
		}
	}

	// Pass 2: Inspect each enclosed 4-connected component of non-route, non-exterior cells.
	compQueue := make([]uint64, 0, 4096)
	for cy := win.MinY; cy <= win.MaxY; cy++ {
		for cx := win.MinX; cx <= win.MaxX; cx++ {
			cIdx := chunkIndex(cx, cy)
			if exteriorEmpty[cIdx] {
				continue
			}
			rc := routeChunks[ChunkCoord{X: cx, Y: cy}]
			ev := extVisited[cIdx]
			cv := compVisited[cIdx]

			for wordIdx := 0; wordIdx < ChunkWords; wordIdx++ {
				var blocked uint64
				if rc != nil {
					blocked |= rc[wordIdx]
				}
				blocked |= ev[wordIdx] | cv[wordIdx]
				openMask := ^blocked
				for openMask != 0 {
					tz := bits.TrailingZeros64(openMask)
					openMask &^= 1 << uint(tz)
					cellIdx := (wordIdx << 6) + tz
					slx := cellIdx & (ChunkDim - 1)
					sly := cellIdx >> ChunkShift
					if cv.Get(slx, sly) {
						continue
					}

					compQueue = compQueue[:0]
					cv.Set(slx, sly)
					compQueue = append(compQueue, (uint64(cIdx)<<16)|(uint64(sly)<<8)|uint64(slx))

					hasUncoveredRoad := false
					for head := 0; head < len(compQueue); head++ {
						code := compQueue[head]
						curIdx := int(code >> 16)
						cly := int((code >> 8) & 0xFF)
						clx := int(code & 0xFF)

						cc := ChunkCoord{
							X: win.MinX + int32(curIdx%wChunks),
							Y: win.MinY + int32(curIdx/wChunks),
						}
						if !hasUncoveredRoad {
							if roads := drivable[cc]; roads != nil && roads.Get(clx, cly) {
								hasUncoveredRoad = true
							}
						}

						for _, d := range [4][2]int{{-1, 0}, {1, 0}, {0, -1}, {0, 1}} {
							nIdx, nx, ny, ok := stepNeighbor(curIdx, clx, cly, d[0], d[1])
							if !ok || exteriorEmpty[nIdx] {
								continue
							}
							if extVisited[nIdx].Get(nx, ny) || compVisited[nIdx].Get(nx, ny) {
								continue
							}
							ncc := ChunkCoord{
								X: win.MinX + int32(nIdx%wChunks),
								Y: win.MinY + int32(nIdx/wChunks),
							}
							if nrc := routeChunks[ncc]; nrc != nil && nrc.Get(nx, ny) {
								continue
							}
							compVisited[nIdx].Set(nx, ny)
							compQueue = append(compQueue, (uint64(nIdx)<<16)|(uint64(ny)<<8)|uint64(nx))
						}
					}

					if !hasUncoveredRoad {
						for _, code := range compQueue {
							curIdx := int(code >> 16)
							cly := int((code >> 8) & 0xFF)
							clx := int(code & 0xFF)
							cc := ChunkCoord{
								X: win.MinX + int32(curIdx%wChunks),
								Y: win.MinY + int32(curIdx/wChunks),
							}
							ec := result[cc]
							if ec == nil {
								ec = &ChunkBits{}
								result[cc] = ec
							}
							ec.Set(clx, cly)
						}
					}
				}
			}
		}
	}

	return result, nil
}
