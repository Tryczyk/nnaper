package live

import (
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	defaultSORPageURL      = "https://pacjent.gov.pl/szpitalny-oddzial-ratunkowy-sor"
	defaultSORDirectoryURL = "https://pacjent.gov.pl/sites/pacjent/files/dane/mapa-sor_21_0.json"
	defaultSORAPIBaseURL   = "https://pacjent.gov.pl/api/v1/datatopsor"
	sorSyncInterval        = 5 * time.Minute
	sorDirectoryTTL        = 6 * time.Hour
	sorAttributionSource   = "pacjent.gov.pl (TOPSOR, CC BY 3.0 PL)"
)

var (
	reDrupalSettings = regexp.MustCompile(`data-drupal-selector="drupal-settings-json">([^<]+)<`)
	reSORHoursMin    = regexp.MustCompile(`(\d+)\s*godz\.?\s*(?:(\d+)\s*min)?`)
	reSORMinutes     = regexp.MustCompile(`(\d+)\s*min`)
)

type sorHospitalMeta struct {
	SorKey         string
	BookNumber     string
	Name           string
	DepartmentName string
	City           string
	Street         string
	HouseNumber    string
	PostalCode     string
	Voivodeship    string
	County         string
	Phone          string
	Website        string
	Notes          string
	Lon            float64
	Lat            float64
}

type sorTriageStage struct {
	Name   string `json:"name"`
	Count  int    `json:"count"`
	Wait   string `json:"wait"`
	Color  string `json:"color"`
	Order  int    `json:"order"`
	WaitMn int    `json:"wait_min"`
}

type sorQueueSnapshot struct {
	TotalPatients    int
	WaitingForDoctor int
	MaxWaitMin       int
	WaitLabel        string
	WaitSeverity     string
	WaitColor        string
	Stages           []sorTriageStage
	DataAvailable    bool
	SourceTimestamp  *time.Time
}

type sorTopsorRawResponse struct {
	ResStatus int   `json:"resstatus"`
	Expecting int   `json:"expecting"`
	T         int64 `json:"t"`
	Data      []struct {
		Name  string `json:"name"`
		Count int    `json:"count"`
		Wait  string `json:"wait"`
	} `json:"data"`
}

func anyToString(v any) string {
	if v == nil {
		return ""
	}
	switch t := v.(type) {
	case string:
		return strings.TrimSpace(t)
	case float64:
		if t == float64(int64(t)) {
			return strconv.FormatInt(int64(t), 10)
		}
		return strconv.FormatFloat(t, 'f', -1, 64)
	case int:
		return strconv.Itoa(t)
	case int64:
		return strconv.FormatInt(t, 10)
	case json.Number:
		return strings.TrimSpace(t.String())
	default:
		return strings.TrimSpace(fmt.Sprintf("%v", t))
	}
}

func anyToFloat64(v any) (float64, bool) {
	if v == nil {
		return 0, false
	}
	switch t := v.(type) {
	case float64:
		return t, true
	case int:
		return float64(t), true
	case int64:
		return float64(t), true
	case json.Number:
		f, err := t.Float64()
		return f, err == nil
	case string:
		s := strings.ReplaceAll(strings.TrimSpace(t), ",", ".")
		if s == "" {
			return 0, false
		}
		f, err := strconv.ParseFloat(s, 64)
		return f, err == nil
	default:
		return 0, false
	}
}

func sorStageMeta(name string) (order int, color string) {
	switch strings.TrimSpace(name) {
	case "Rejestracja":
		return 1, "#94a3b8"
	case "Triaż":
		return 2, "#38bdf8"
	case "Priorytet najwyższy":
		return 3, "#ef4444"
	case "Priorytet wysoki":
		return 4, "#f97316"
	case "Priorytet średni":
		return 5, "#eab308"
	case "Priorytet niski":
		return 6, "#22c55e"
	case "Priorytet najniższy":
		return 7, "#3b82f6"
	default:
		return 99, "#94a3b8"
	}
}

// parseSORWaitMinutes parses Polish TOPSOR wait strings into approximate minutes.
// Returns (minutes, isOverThreshold, hasNumericValue).
func parseSORWaitMinutes(raw string) (int, bool, bool) {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" || s == "-" || s == "brak" || s == "brak danych" {
		return 0, false, false
	}
	if strings.Contains(s, "natychmiast") {
		return 0, false, true
	}
	isOver := strings.Contains(s, "powyżej") || strings.Contains(s, "powyzej") || strings.HasPrefix(s, ">")
	if m := reSORHoursMin.FindStringSubmatch(s); len(m) >= 2 {
		h, _ := strconv.Atoi(m[1])
		mins := 0
		if len(m) >= 3 && m[2] != "" {
			mins, _ = strconv.Atoi(m[2])
		}
		total := h*60 + mins
		if isOver {
			return total + 1, true, true
		}
		return total, false, true
	}
	if m := reSORMinutes.FindStringSubmatch(s); len(m) >= 2 {
		mins, _ := strconv.Atoi(m[1])
		if isOver {
			return mins + 1, true, true
		}
		return mins, false, true
	}
	if v, err := strconv.Atoi(s); err == nil && v >= 0 {
		return v, isOver, true
	}
	return 0, false, false
}

// classifySORWait maps max wait minutes to severity, hex color, and short badge.
func classifySORWait(maxWaitMin int, available bool) (severity string, color string, shortBadge string) {
	if !available || maxWaitMin < 0 {
		return "unknown", "#64748b", "b/d"
	}
	switch {
	case maxWaitMin <= 30:
		if maxWaitMin == 0 {
			return "low", "#10b981", "0m"
		}
		return "low", "#10b981", fmt.Sprintf("%dm", maxWaitMin)
	case maxWaitMin <= 60:
		return "moderate", "#eab308", fmt.Sprintf("%dm", maxWaitMin)
	case maxWaitMin <= 120:
		if maxWaitMin == 61 {
			return "high", "#f97316", ">1h"
		}
		return "high", "#f97316", fmt.Sprintf("%dm", maxWaitMin)
	case maxWaitMin <= 240:
		if maxWaitMin == 121 {
			return "very_high", "#ef4444", ">2h"
		}
		return "very_high", "#ef4444", fmt.Sprintf("%dh%02d", maxWaitMin/60, maxWaitMin%60)
	default:
		if maxWaitMin == 241 {
			return "extreme", "#a855f7", ">4h"
		}
		return "extreme", "#a855f7", fmt.Sprintf(">%dh", maxWaitMin/60)
	}
}

func parseTopsorSnapshot(raw sorTopsorRawResponse) sorQueueSnapshot {
	if raw.ResStatus != 0 && raw.ResStatus != http.StatusOK {
		return sorQueueSnapshot{
			MaxWaitMin:    -1,
			WaitLabel:     "Brak danych TOPSOR",
			WaitSeverity:  "unknown",
			WaitColor:     "#64748b",
			DataAvailable: false,
		}
	}
	if len(raw.Data) == 0 && raw.Expecting == 0 {
		return sorQueueSnapshot{
			MaxWaitMin:    -1,
			WaitLabel:     "Brak danych TOPSOR",
			WaitSeverity:  "unknown",
			WaitColor:     "#64748b",
			DataAvailable: false,
		}
	}

	stages := make([]sorTriageStage, 0, len(raw.Data))
	waitingForDoctor := 0
	maxWait := -1
	maxWaitText := ""

	for _, row := range raw.Data {
		ord, col := sorStageMeta(row.Name)
		mins, _, hasVal := parseSORWaitMinutes(row.Wait)
		waitMn := -1
		if hasVal {
			waitMn = mins
		}
		stages = append(stages, sorTriageStage{
			Name:   strings.TrimSpace(row.Name),
			Count:  row.Count,
			Wait:   strings.TrimSpace(row.Wait),
			Color:  col,
			Order:  ord,
			WaitMn: waitMn,
		})
		waitingForDoctor += row.Count
		if row.Count > 0 && hasVal {
			if mins > maxWait {
				maxWait = mins
				maxWaitText = strings.TrimSpace(row.Wait)
			}
		}
	}

	sort.Slice(stages, func(i, j int) bool {
		if stages[i].Order != stages[j].Order {
			return stages[i].Order < stages[j].Order
		}
		return stages[i].Name < stages[j].Name
	})

	if maxWait < 0 {
		maxWait = 0
		if waitingForDoctor == 0 {
			maxWaitText = "Brak oczekujących (0 min)"
		} else {
			maxWaitText = "Bez szacowanego czasu"
		}
	}

	sev, col, _ := classifySORWait(maxWait, true)
	var srcTS *time.Time
	if raw.T > 0 {
		t := time.Unix(raw.T, 0).UTC()
		srcTS = &t
	}
	return sorQueueSnapshot{
		TotalPatients:    raw.Expecting,
		WaitingForDoctor: waitingForDoctor,
		MaxWaitMin:       maxWait,
		WaitLabel:        maxWaitText,
		WaitSeverity:     sev,
		WaitColor:        col,
		Stages:           stages,
		DataAvailable:    true,
		SourceTimestamp:  srcTS,
	}
}

func parseSORDirectoryJSON(data []byte) ([]sorHospitalMeta, error) {
	var rawList []map[string]any
	if err := json.Unmarshal(data, &rawList); err != nil {
		return nil, err
	}
	out := make([]sorHospitalMeta, 0, len(rawList))
	seen := make(map[string]bool, len(rawList))
	for _, item := range rawList {
		lat, okLat := anyToFloat64(item["lat"])
		lng, okLng := anyToFloat64(item["lng"])
		if !okLat || !okLng || !validLonLat(lng, lat) {
			continue
		}
		book := anyToString(item["numer_ksiegi"])
		name := anyToString(item["nazwa_swd"])
		if book == "" && name == "" {
			continue
		}
		sorKey := fmt.Sprintf("%s|%.5f,%.5f", book, lng, lat)
		if seen[sorKey] {
			continue
		}
		seen[sorKey] = true

		dept := anyToString(item["nazwa_miejsca"])
		if dept == "" {
			dept = "Szpitalny Oddział Ratunkowy"
		}
		out = append(out, sorHospitalMeta{
			SorKey:         sorKey,
			BookNumber:     book,
			Name:           name,
			DepartmentName: dept,
			City:           anyToString(item["adr_lok_miejsc"]),
			Street:         anyToString(item["adr_lok_ulica"]),
			HouseNumber:    anyToString(item["adr_lok_nr_domu"]),
			PostalCode:     anyToString(item["adr_lok_kod_poczt"]),
			Voivodeship:    anyToString(item["Województwo"]),
			County:         anyToString(item["Powiat"]),
			Phone:          anyToString(item["telefon_rej"]),
			Website:        anyToString(item["strona_www_podmiotu"]),
			Notes:          anyToString(item["uwagi"]),
			Lon:            lng,
			Lat:            lat,
		})
	}
	return out, nil
}
