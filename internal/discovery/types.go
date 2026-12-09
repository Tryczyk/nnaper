package discovery

import (
	"math"
	"strings"
)

// Canonical level keys in exact order 1..9.
const (
	LevelWorld       = "world"
	LevelContinent   = "continent"
	LevelCountry     = "country"
	LevelVoivodeship = "voivodeship"
	LevelCounty      = "county"
	LevelCommune     = "commune"
	LevelLocality    = "locality"
	LevelDistrict    = "district"
	LevelStreet      = "street"
)

// LevelInfo describes one canonical level of the 9-level hierarchy.
type LevelInfo struct {
	Level string
	Label string
	Order int
}

var canonicalLevels = []LevelInfo{
	{Level: LevelWorld, Label: "Ziemia", Order: 1},
	{Level: LevelContinent, Label: "Kontynent", Order: 2},
	{Level: LevelCountry, Label: "Kraj", Order: 3},
	{Level: LevelVoivodeship, Label: "Województwo", Order: 4},
	{Level: LevelCounty, Label: "Powiat", Order: 5},
	{Level: LevelCommune, Label: "Gmina", Order: 6},
	{Level: LevelLocality, Label: "Miejscowość", Order: 7},
	{Level: LevelDistrict, Label: "Dzielnica", Order: 8},
	{Level: LevelStreet, Label: "Ulica", Order: 9},
}

var levelByKey = func() map[string]LevelInfo {
	m := make(map[string]LevelInfo, len(canonicalLevels))
	for _, li := range canonicalLevels {
		m[li.Level] = li
	}
	return m
}()

var adminLevelColumn = map[string]string{
	LevelWorld:       "world_id",
	LevelContinent:   "continent_id",
	LevelCountry:     "country_id",
	LevelVoivodeship: "voivodeship_id",
	LevelCounty:      "county_id",
	LevelCommune:     "commune_id",
	LevelLocality:    "locality_id",
	LevelDistrict:    "district_id",
}

// AllLevels returns a copy of all 9 canonical levels in order 1..9.
func AllLevels() []LevelInfo {
	out := make([]LevelInfo, len(canonicalLevels))
	copy(out, canonicalLevels)
	return out
}

// ParseLevel resolves a canonical level key (case-insensitive, trimmed).
func ParseLevel(raw string) (LevelInfo, bool) {
	li, ok := levelByKey[strings.ToLower(strings.TrimSpace(raw))]
	return li, ok
}

// NextLevel returns the next deeper level after the given order, if any.
func NextLevel(order int) (LevelInfo, bool) {
	if order < 1 || order >= len(canonicalLevels) {
		return LevelInfo{}, false
	}
	return canonicalLevels[order], true
}

// LevelColumn returns the denormalized FK column name on osm_road_edge_admin / osm_admin_units.
func LevelColumn(level string) (string, bool) {
	col, ok := adminLevelColumn[strings.ToLower(strings.TrimSpace(level))]
	return col, ok
}

// PassesNoiseGate applies the sub-edge noise gate (§5.1):
// discard if rawCoveredM < 5.0 AND rawCoveredM < edgeLengthM * 0.25.
func PassesNoiseGate(rawCoveredM, edgeLengthM float64) bool {
	if math.IsNaN(rawCoveredM) || math.IsInf(rawCoveredM, 0) || rawCoveredM <= 0 {
		return false
	}
	if math.IsNaN(edgeLengthM) || math.IsInf(edgeLengthM, 0) || edgeLengthM <= 0 {
		return false
	}
	if rawCoveredM < 5.0 && rawCoveredM < edgeLengthM*0.25 {
		return false
	}
	return true
}

// RoundMetric rounds positive metrics to 2 decimal places without collapsing tiny positive values to zero.
func RoundMetric(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) || v <= 0 {
		return 0
	}
	r := math.Round(v*100) / 100
	if r == 0 {
		return v
	}
	return r
}

// ClampCoveredLength ensures 0 <= covered <= total.
func ClampCoveredLength(covered, total float64) float64 {
	if math.IsNaN(total) || math.IsInf(total, 0) || total <= 0 {
		return 0
	}
	if math.IsNaN(covered) || math.IsInf(covered, 0) || covered <= 0 {
		return 0
	}
	if covered > total {
		covered = total
	}
	t := RoundMetric(total)
	c := RoundMetric(covered)
	if c > t {
		c = t
	}
	return c
}

// ClampCoveragePercent returns coverage percentage strictly within [0.0, 100.0] (0 when total <= 0).
func ClampCoveragePercent(covered, total float64) float64 {
	if math.IsNaN(total) || math.IsInf(total, 0) || total <= 0 {
		return 0
	}
	if math.IsNaN(covered) || math.IsInf(covered, 0) || covered <= 0 {
		return 0
	}
	pct := (covered / total) * 100.0
	if pct < 0 {
		return 0
	}
	if pct > 100 {
		return 100
	}
	r := math.Round(pct*100) / 100
	if r == 0 {
		r = math.Round(pct*10000) / 10000
		if r == 0 {
			r = pct
		}
	}
	if r < 0 {
		return 0
	}
	if r > 100 {
		return 100
	}
	return r
}

// Centroid represents a lon/lat point in WGS84.
type Centroid struct {
	Lon float64 `json:"lon"`
	Lat float64 `json:"lat"`
}

// OSMDatasetInfo describes the currently indexed OSM dataset.
type OSMDatasetInfo struct {
	FileName           string `json:"file_name"`
	Indexed            bool   `json:"indexed"`
	IndexingInProgress bool   `json:"indexing_in_progress"`
	AdminUnitsCount    int64  `json:"admin_units_count"`
	StreetsCount       int64  `json:"streets_count"`
	EdgesCount         int64  `json:"edges_count"`
}

// LevelOverview holds per-level summary metrics for GET /api/discovery/overview.
type LevelOverview struct {
	Level           string  `json:"level"`
	Label           string  `json:"label"`
	LevelOrder      int     `json:"level_order"`
	TotalUnits      int64   `json:"total_units"`
	VisitedUnits    int64   `json:"visited_units"`
	TotalLengthM    float64 `json:"total_length_m"`
	CoveredLengthM  float64 `json:"covered_length_m"`
	CoveragePercent float64 `json:"coverage_percent"`
	HasData         bool    `json:"has_data"`
	HasFullOSMData  bool    `json:"has_full_osm_data"`
}

// OverviewResponse is returned by GET /api/discovery/overview.
type OverviewResponse struct {
	ProfileID  string          `json:"profile_id"`
	OSMDataset OSMDatasetInfo  `json:"osm_dataset"`
	Levels     []LevelOverview `json:"levels"`
}

// UnitRef identifies an administrative unit in parent / breadcrumbs fields.
type UnitRef struct {
	UnitID     int64  `json:"unit_id"`
	Level      string `json:"level"`
	LevelLabel string `json:"level_label"`
	Name       string `json:"name"`
}

// UnitsSummary holds pre-filter totals for the selected scope in GET /api/discovery/units.
type UnitsSummary struct {
	TotalUnits      int64   `json:"total_units"`
	VisitedUnits    int64   `json:"visited_units"`
	TotalLengthM    float64 `json:"total_length_m"`
	CoveredLengthM  float64 `json:"covered_length_m"`
	CoveragePercent float64 `json:"coverage_percent"`
}

// DiscoveryItem represents one admin unit or street row in /api/discovery/units and /api/discovery/search.
type DiscoveryItem struct {
	ID                     int64     `json:"id"`
	UnitID                 *int64    `json:"unit_id"`
	StreetID               *int64    `json:"street_id"`
	Level                  string    `json:"level"`
	LevelLabel             string    `json:"level_label"`
	Name                   string    `json:"name"`
	ParentID               *int64    `json:"parent_id"`
	ParentName             *string   `json:"parent_name"`
	BreadcrumbsText        string    `json:"breadcrumbs_text"`
	TotalLengthM           float64   `json:"total_length_m"`
	CoveredLengthM         float64   `json:"covered_length_m"`
	CoveragePercent        float64   `json:"coverage_percent"`
	TotalStreetsCount      int64     `json:"total_streets_count"`
	VisitedStreetsCount    int64     `json:"visited_streets_count"`
	ChildUnitsCount        int64     `json:"child_units_count"`
	VisitedChildUnitsCount int64     `json:"visited_child_units_count"`
	IsVisited              bool      `json:"is_visited"`
	IsSynthetic            bool      `json:"is_synthetic"`
	HasFullOSMData         bool      `json:"has_full_osm_data"`
	Centroid               *Centroid `json:"centroid"`
	BBox                   []float64 `json:"bbox"`
	Wikidata               string    `json:"wikidata,omitempty"`
	RoadRef                string    `json:"road_ref,omitempty"`
}

// UnitsResponse is returned by GET /api/discovery/units.
type UnitsResponse struct {
	Level                   string          `json:"level"`
	LevelLabel              string          `json:"level_label"`
	Parent                  *UnitRef        `json:"parent"`
	Breadcrumbs             []UnitRef       `json:"breadcrumbs"`
	Summary                 UnitsSummary    `json:"summary"`
	NextLevel               *string         `json:"next_level"`
	NextLevelLabel          *string         `json:"next_level_label"`
	FallbackStreetAvailable bool            `json:"fallback_street_available"`
	EmptyReason             *string         `json:"empty_reason"`
	Items                   []DiscoveryItem `json:"items"`
	Total                   int64           `json:"total"`
	Limit                   int             `json:"limit"`
	Offset                  int             `json:"offset"`
}

// SearchResponse is returned by GET /api/discovery/search.
type SearchResponse struct {
	Q      string          `json:"q"`
	Level  string          `json:"level"`
	Total  int64           `json:"total"`
	Limit  int             `json:"limit"`
	Offset int             `json:"offset"`
	Items  []DiscoveryItem `json:"items"`
}

// RefreshResponse is returned by POST /api/discovery/refresh.
type RefreshResponse struct {
	Status            string `json:"status"`
	RefreshedProfiles int    `json:"refreshed_profiles"`
}
