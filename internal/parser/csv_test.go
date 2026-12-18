package parser

import (
	"strings"
	"testing"
)

func TestParseCSVStreamWithFilters_FiltersTeleportSpikesAndNullIsland(t *testing.T) {
	csvData := strings.Join([]string{
		"timestamp,lat,lon",
		"2026-12-17T07:38:00Z,0.000000,0.000000",
		"2026-12-17T07:38:02Z,54.316650,18.583034",
		"2026-12-17T07:38:03Z,54.316626,0.000000",
		"2026-12-17T07:38:04Z,54.316602,18.582914",
		"2026-12-17T07:38:05Z,0.083333,0.000000",
		"2026-12-17T07:38:06Z,54.316560,18.582790",
	}, "\n")

	var got []*Epoch
	err := ParseCSVStreamWithFilters(
		strings.NewReader(csvData),
		"prof-1",
		DefaultNMEAFilterOptions(),
		int64(len(csvData)),
		func(batch []*Epoch) error {
			got = append(got, batch...)
			return nil
		},
		nil,
	)
	if err != nil {
		t.Fatalf("ParseCSVStreamWithFilters failed: %v", err)
	}

	if len(got) != 3 {
		t.Fatalf("expected 3 valid points, got %d", len(got))
	}
	if got[0].Lon < 18.0 || got[1].Lon < 18.0 || got[2].Lon < 18.0 {
		t.Fatalf("unexpected spike coordinate leaked into results: %+v", got)
	}
	if got[1].SpeedKmh <= 0 {
		t.Fatalf("expected positive computed SpeedKmh between valid points, got %.2f", got[1].SpeedKmh)
	}
}

func TestParseCSVStreamWithFilters_RecoversAfterGenuineRelock(t *testing.T) {
	csvData := strings.Join([]string{
		"timestamp,lat,lon",
		"2026-12-17T08:00:00Z,54.316650,18.583034",
		"2026-12-17T08:00:05Z,52.230000,21.010000",
		"2026-12-17T08:00:06Z,52.230100,21.010050",
		"2026-12-17T08:00:07Z,52.230200,21.010100",
	}, "\n")

	var got []*Epoch
	err := ParseCSVStreamWithFilters(
		strings.NewReader(csvData),
		"prof-1",
		DefaultNMEAFilterOptions(),
		int64(len(csvData)),
		func(batch []*Epoch) error {
			got = append(got, batch...)
			return nil
		},
		nil,
	)
	if err != nil {
		t.Fatalf("ParseCSVStreamWithFilters failed: %v", err)
	}

	// First point accepted; first jumped point sets pending; second consistent point confirms re-lock and accepts.
	if len(got) != 3 {
		t.Fatalf("expected 3 points after 2-point re-lock confirmation, got %d", len(got))
	}
	if got[2].Lat < 52.2 || got[2].Lat > 52.3 {
		t.Fatalf("expected re-locked position near Warsaw, got %.6f", got[2].Lat)
	}
}
