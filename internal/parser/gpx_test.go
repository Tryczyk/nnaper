package parser

import (
	"context"
	"math"
	"strings"
	"testing"

	"nnaper/internal/testdb"
	"nnaper/migrations"
)

func parseGPX(t *testing.T, body string) []*Epoch {
	t.Helper()
	var got []*Epoch
	doc := `<?xml version="1.0"?><gpx version="1.1" xmlns="http://www.topografix.com/GPX/1/1"
		xmlns:gpxtpx="http://www.garmin.com/xmlschemas/TrackPointExtension/v2" xmlns:osmand="https://osmand.net"><trk>` + body + `</trk></gpx>`
	if err := ParseGPXStream(strings.NewReader(doc), "p", int64(len(doc)), func(b []*Epoch) error {
		got = append(got, b...)
		return nil
	}, func(ProgressEvent) {}); err != nil {
		t.Fatal(err)
	}
	return got
}

func wantSpeeds(t *testing.T, got []*Epoch, want ...float64) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("got %d points, want %d", len(got), len(want))
	}
	for i := range want {
		if math.Abs(got[i].SpeedKmh-want[i]) > 0.2 {
			t.Errorf("point %d: speed %.2f, want %.2f", i, got[i].SpeedKmh, want[i])
		}
	}
}

func TestGPXSpeedFromFile(t *testing.T) {
	wantSpeeds(t, parseGPX(t, `<trkseg>
		<trkpt lat="54.1" lon="18.1"><speed>10</speed></trkpt>
		<trkpt lat="54.1" lon="18.1"><extensions><osmand:speed>20</osmand:speed></extensions></trkpt>
		<trkpt lat="54.1" lon="18.1"><extensions><gpxtpx:TrackPointExtension><gpxtpx:speed>5.5</gpxtpx:speed></gpxtpx:TrackPointExtension></extensions></trkpt>
		<trkpt lat="54.1" lon="18.1"><speed>brak</speed></trkpt>
		</trkseg>`), 36, 72, 19.8, 0)
}

func TestGPXSpeedFromPositions(t *testing.T) {
	// 0.001 degree of latitude is 111.2 m.
	wantSpeeds(t, parseGPX(t, `<trkseg>
		<trkpt lat="54.100" lon="18.1"><time>2026-01-01T10:00:00Z</time></trkpt>
		<trkpt lat="54.101" lon="18.1"><time>2026-01-01T10:00:10Z</time></trkpt>
		<trkpt lat="54.102" lon="18.1"><time>2026-01-01T10:20:10Z</time></trkpt>
		<trkpt lat="54.902" lon="18.1"><time>2026-01-01T10:20:11Z</time></trkpt>
		</trkseg><trkseg>
		<trkpt lat="54.903" lon="18.1"><time>2026-01-01T10:20:21Z</time></trkpt>
		<trkpt lat="54.904" lon="18.1"><time>2026-01-01T10:20:41Z</time></trkpt>
		</trkseg>`), 0, 40.03, 0, 0, 0, 20.02)
}

func TestGPXSpeedMigrationRepairsOldImports_DB(t *testing.T) {
	ctx := context.Background()
	pool := testdb.OpenIsolated(t)
	var profile string
	if err := pool.QueryRow(ctx, `INSERT INTO profiles (name) VALUES ('gpx-naprawa') RETURNING profile_id::text`).Scan(&profile); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO epochs (profile_id, timestamp, geom, speed_kmh, num_satellites)
		SELECT $1::uuid, d + i * interval '10 seconds', ST_SetSRID(ST_MakePoint(18.1, 54.1 + i * 0.001), 4326), v, sats
		FROM (VALUES
			('2026-01-01 10:00Z'::timestamptz, 0, NULL::smallint),
			('2026-01-02 10:00Z'::timestamptz, 0, 9::smallint)) AS s(d, v, sats), generate_series(0, 2) i`, profile); err != nil {
		t.Fatal(err)
	}
	body, err := migrationUp("00023_gpx_speed.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, body); err != nil {
		t.Fatal(err)
	}
	var speeds []float64
	if err := pool.QueryRow(ctx, `SELECT array_agg(speed_kmh::float8 ORDER BY timestamp) FROM epochs WHERE profile_id = $1::uuid`, profile).Scan(&speeds); err != nil {
		t.Fatal(err)
	}
	want := []float64{0, 40.07, 40.07, 0, 0, 0}
	for i := range want {
		if math.Abs(speeds[i]-want[i]) > 0.2 {
			t.Fatalf("speeds = %v, want %v", speeds, want)
		}
	}
}

func migrationUp(name string) (string, error) {
	raw, err := migrations.FS.ReadFile(name)
	if err != nil {
		return "", err
	}
	up, _, _ := strings.Cut(string(raw), "-- +goose Down")
	return up, nil
}
