package live

import (
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type bitWriter struct {
	data []byte
	free int
}

func (w *bitWriter) write(v uint64, bits int) {
	for i := bits - 1; i >= 0; i-- {
		if w.free == 0 {
			w.data, w.free = append(w.data, 0), 8
		}
		w.free--
		w.data[len(w.data)-1] |= byte(v>>i&1) << w.free
	}
}

func signed(v, bits int) uint64 {
	if v < 0 {
		return 1<<(bits-1) | uint64(-v)
	}
	return uint64(v)
}

// gribMessage packs whole numbers of tenths the way NOAA does: template 5.3 with second-order differences.
func gribMessage(number byte, cols, rows int, tenths []int) []byte {
	const groupLen, width = 5, 12
	diffs := append([]int(nil), tenths...)
	minDiff := math.MaxInt
	for i := len(tenths) - 1; i >= 2; i-- {
		diffs[i] = tenths[i] - 2*tenths[i-1] + tenths[i-2]
		minDiff = min(minDiff, diffs[i])
	}
	for i := range diffs {
		diffs[i] -= minDiff
	}
	diffs[0], diffs[1] = 0, 0
	groups := (len(diffs) + groupLen - 1) / groupLen
	last := len(diffs) - (groups-1)*groupLen

	w := &bitWriter{}
	w.write(signed(tenths[0], 16), 16)
	w.write(signed(tenths[1], 16), 16)
	w.write(signed(minDiff, 16), 16)
	for range groups {
		w.write(0, 3) // group references
	}
	w.free = 0
	for range groups {
		w.write(2, 4) // widths above the reference width
	}
	w.free = 0
	for range groups {
		w.write(1, 2) // lengths above the reference length
	}
	w.free = 0
	for _, d := range diffs {
		w.write(uint64(d), width)
	}

	section := func(num byte, size int) []byte {
		b := make([]byte, size)
		binary.BigEndian.PutUint32(b, uint32(size))
		b[4] = num
		return b
	}
	grid := section(3, 72)
	binary.BigEndian.PutUint32(grid[30:], uint32(cols))
	binary.BigEndian.PutUint32(grid[34:], uint32(rows))
	product := section(4, 34)
	product[9], product[10] = 2, number
	pack := section(5, 49)
	binary.BigEndian.PutUint32(pack[5:], uint32(len(tenths)))
	binary.BigEndian.PutUint16(pack[9:], 3)
	binary.BigEndian.PutUint16(pack[17:], 1) // decimal scale: tenths
	pack[19] = 3
	binary.BigEndian.PutUint32(pack[31:], uint32(groups))
	pack[35], pack[36] = width-2, 4
	binary.BigEndian.PutUint32(pack[37:], groupLen-1)
	pack[41] = 1
	binary.BigEndian.PutUint32(pack[42:], uint32(last))
	pack[46], pack[47], pack[48] = 2, 2, 2
	bitmap := section(6, 6)
	bitmap[5] = 255
	data := append(section(7, 5), w.data...)
	binary.BigEndian.PutUint32(data, uint32(len(data)))

	msg := append([]byte("GRIB\x00\x00\x00\x02"), make([]byte, 8)...)
	for _, s := range [][]byte{grid, product, pack, bitmap, data} {
		msg = append(msg, s...)
	}
	msg = append(msg, "7777"...)
	binary.BigEndian.PutUint64(msg[8:], uint64(len(msg)))
	return msg
}

func TestWindReadsGRIBAndFallsBackToOlderRun(t *testing.T) {
	const cols, rows = 7, 4
	u, v := make([]int, cols*rows), make([]int, cols*rows)
	for i := range u {
		u[i] = int(120 * math.Sin(float64(i)))
		v[i] = 15 - 9*i
	}
	file := append(gribMessage(2, cols, rows, u), gribMessage(3, cols, rows, v)...)
	var asked []string
	src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.Query().Get("dir"))
		if len(asked) == 1 {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(file)
	}))
	defer src.Close()
	s := NewService(nil, Options{CacheDir: t.TempDir()})
	s.gfsURL = src.URL
	rec := httptest.NewRecorder()
	s.HandleWind(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	var got windData
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("%d %v %s", rec.Code, err, rec.Body)
	}
	if got.Cols != cols || got.Rows != rows || len(asked) != 2 || asked[0] == asked[1] {
		t.Fatalf("%dx%d after %v", got.Cols, got.Rows, asked)
	}
	if age := time.Until(got.ValidAt); age < -2*time.Hour || age > 2*time.Hour {
		t.Fatalf("wind is valid at %v", got.ValidAt)
	}
	for name, c := range map[string]struct {
		packed string
		want   []int
	}{"u": {got.U, u}, "v": {got.V, v}} {
		raw, err := base64.StdEncoding.DecodeString(c.packed)
		if err != nil || len(raw) != len(c.want) {
			t.Fatalf("%s: %d bytes, %v", name, len(raw), err)
		}
		for i, b := range raw {
			if ms := float64(int8(b)) * got.Step; math.Abs(ms-float64(c.want[i])/10) > got.Step/2+1e-6 {
				t.Fatalf("%s[%d] = %v m/s, want %v", name, i, ms, float64(c.want[i])/10)
			}
		}
	}
}

func TestGRIBRejectsDamagedFiles(t *testing.T) {
	good := gribMessage(2, 5, 2, []int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10})
	if _, err := parseGRIB2(good); err != nil {
		t.Fatal(err)
	}
	for name, raw := range map[string][]byte{
		"html":  []byte("<html>data file is not present</html>"),
		"short": good[:len(good)-30],
	} {
		if _, err := parseGRIB2(raw); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	// No single damaged byte may crash the server.
	for i := range good {
		bad := append([]byte(nil), good...)
		bad[i] ^= 0xff
		_, _ = parseGRIB2(bad)
	}
}

func TestQuakesJoinFeeds(t *testing.T) {
	const day = `{"features":[
		{"id":"a","properties":{"mag":3.1,"place":"5 km N of X","time":2000,"type":"earthquake","tsunami":0},"geometry":{"coordinates":[10,20,33]}},
		{"id":"b","properties":{"mag":5.0,"place":"Y","time":3000,"type":"earthquake","tsunami":1},"geometry":{"coordinates":[11,21,5]}},
		{"id":"boom","properties":{"mag":3.0,"place":"Z","time":4000,"type":"explosion"},"geometry":{"coordinates":[1,2,0]}}]}`
	const week = `{"features":[
		{"id":"b","properties":{"mag":5.0,"place":"Y","time":3000,"type":"earthquake"},"geometry":{"coordinates":[11,21,5]}},
		{"id":"c","properties":{"mag":6.2,"place":"W","time":1000,"type":"earthquake"},"geometry":{"coordinates":[12,22,600]}},
		{"id":"nomag","properties":{"mag":null,"time":5000,"type":"earthquake"},"geometry":{"coordinates":[1,2,0]}}]}`
	src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body := day
		if strings.Contains(r.URL.Path, "week") {
			body = week
		}
		_, _ = w.Write([]byte(body))
	}))
	defer src.Close()
	s := NewService(nil, Options{CacheDir: t.TempDir()})
	s.quakesBase = src.URL
	list, err := s.loadQuakes(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	ids := ""
	for _, q := range list {
		ids += q.ID
	}
	if ids != "bac" || !list[0].Tsunami || list[2].DepthKm != 600 {
		t.Fatalf("quakes = %s %+v", ids, list)
	}
}
