package live

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
)

// gribField is one GRIB2 message decoded onto a regular grid: rows from north to south, columns eastwards from 0°.
type gribField struct {
	category, number int // discipline 0: category 2 (momentum) has 2 = eastward and 3 = northward wind
	cols, rows       int
	values           []float32
}

var errGRIB = errors.New("nieobsługiwany lub uszkodzony plik GRIB2")

// parseGRIB2 decodes the subset used by NOAA GFS files: a regular latitude/longitude grid
// packed with template 5.3 (complex packing with spatial differencing), without missing values.
func parseGRIB2(raw []byte) ([]gribField, error) {
	var fields []gribField
	for len(raw) >= 16 {
		if string(raw[:4]) != "GRIB" || raw[7] != 2 {
			return nil, errGRIB
		}
		size := binary.BigEndian.Uint64(raw[8:16])
		if size < 20 || size > uint64(len(raw)) {
			return nil, errGRIB
		}
		field, err := parseGRIBMessage(raw[16 : size-4])
		if err != nil {
			return nil, err
		}
		fields = append(fields, field)
		raw = raw[size:]
	}
	return fields, nil
}

func parseGRIBMessage(b []byte) (gribField, error) {
	var f gribField
	var packing, data []byte
	for len(b) >= 5 {
		size := binary.BigEndian.Uint32(b)
		if size < 5 || uint64(size) > uint64(len(b)) {
			return f, errGRIB
		}
		sec := b[:size]
		switch sec[4] {
		case 3:
			if len(sec) < 72 || binary.BigEndian.Uint16(sec[12:]) != 0 || sec[71] != 0 {
				return f, fmt.Errorf("%w: siatka", errGRIB)
			}
			f.cols = int(binary.BigEndian.Uint32(sec[30:]))
			f.rows = int(binary.BigEndian.Uint32(sec[34:]))
		case 4:
			if len(sec) < 11 {
				return f, errGRIB
			}
			f.category, f.number = int(sec[9]), int(sec[10])
		case 5:
			packing = sec
		case 6:
			if len(sec) < 6 || sec[5] != 255 {
				return f, fmt.Errorf("%w: maska braków", errGRIB)
			}
		case 7:
			data = sec[5:]
		}
		b = b[size:]
	}
	if f.cols <= 0 || f.rows <= 0 || f.cols*f.rows > 2_000_000 {
		return f, errGRIB
	}
	var err error
	f.values, err = unpackComplex(packing, data, f.cols*f.rows)
	return f, err
}

func unpackComplex(sec, data []byte, n int) ([]float32, error) {
	if len(sec) < 49 || binary.BigEndian.Uint16(sec[9:]) != 3 || int(binary.BigEndian.Uint32(sec[5:])) != n || sec[22] != 0 {
		return nil, fmt.Errorf("%w: pakowanie", errGRIB)
	}
	reference := float64(math.Float32frombits(binary.BigEndian.Uint32(sec[11:])))
	binScale := math.Ldexp(1, signMagnitude(uint64(binary.BigEndian.Uint16(sec[15:])), 16))
	decScale := math.Pow10(-signMagnitude(uint64(binary.BigEndian.Uint16(sec[17:])), 16))
	refBits := int(sec[19])
	groups := int(binary.BigEndian.Uint32(sec[31:]))
	widthRef, widthBits := int(sec[35]), int(sec[36])
	lengthRef, lengthStep := int(binary.BigEndian.Uint32(sec[37:])), int(sec[41])
	lastLength, lengthBits := int(binary.BigEndian.Uint32(sec[42:])), int(sec[46])
	order, extra := int(sec[47]), int(sec[48])*8
	if groups <= 0 || groups > n || order < 1 || order > 2 || extra == 0 || extra > 32 || refBits > 32 || widthBits > 16 || lengthBits > 32 {
		return nil, fmt.Errorf("%w: pakowanie", errGRIB)
	}

	r := bitReader{data: data}
	var first [2]int
	for i := range order {
		first[i] = signMagnitude(r.read(extra), extra)
	}
	minDiff := signMagnitude(r.read(extra), extra)
	column := func(bits int) []int {
		out := make([]int, groups)
		for i := range out {
			out[i] = int(r.read(bits))
		}
		r.align()
		return out
	}
	refs, widths, lengths := column(refBits), column(widthBits), column(lengthBits)

	ints := make([]int, 0, n)
	for g := range groups {
		width, length := widthRef+widths[g], lengthRef+lengths[g]*lengthStep
		if g == groups-1 {
			length = lastLength
		}
		if width > 32 || length < 0 || len(ints)+length > n {
			return nil, errGRIB
		}
		for range length {
			ints = append(ints, refs[g]+int(r.read(width)))
		}
	}
	if len(ints) != n || n <= order || r.overrun {
		return nil, errGRIB
	}

	copy(ints, first[:order])
	for i := order; i < n; i++ {
		if order == 1 {
			ints[i] += minDiff + ints[i-1]
		} else {
			ints[i] += minDiff + 2*ints[i-1] - ints[i-2]
		}
	}
	out := make([]float32, n)
	for i, v := range ints {
		out[i] = float32((reference + float64(v)*binScale) * decScale)
	}
	return out, nil
}

// signMagnitude reads GRIB's signed integers: the top bit is the sign, the rest is the value.
func signMagnitude(v uint64, bits int) int {
	sign := uint64(1) << (bits - 1)
	if v&sign != 0 {
		return -int(v &^ sign)
	}
	return int(v)
}

type bitReader struct {
	data    []byte
	pos     int // in bits
	overrun bool
}

func (r *bitReader) read(bits int) uint64 {
	if r.pos+bits > len(r.data)*8 {
		r.overrun = true
		return 0
	}
	var v uint64
	for bits > 0 {
		free := 8 - r.pos&7
		take := min(bits, free)
		chunk := uint64(r.data[r.pos>>3]) >> (free - take) & (1<<take - 1)
		v = v<<take | chunk
		r.pos += take
		bits -= take
	}
	return v
}

func (r *bitReader) align() { r.pos = (r.pos + 7) &^ 7 }
