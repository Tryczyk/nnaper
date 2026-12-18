package live

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"nnaper/internal/httpx"
	"sort"
	"strconv"
	"strings"
	"time"
)

type departureRow struct {
	Line           string `json:"line"`
	Headsign       string `json:"headsign"`
	VehicleKind    string `json:"vehicle_kind"`
	ScheduledTime  string `json:"scheduled_time"`
	EstimatedTime  string `json:"estimated_time"`
	InMinutes      int    `json:"in_minutes"`
	DelayMin       int    `json:"delay_min"`
	DelaySec       int    `json:"delay_sec,omitempty"`
	IsRealtime     bool   `json:"is_realtime"`
	TripID         string `json:"trip_id,omitempty"`
	FeedID         string `json:"feed_id"`
	VehicleCode    string `json:"vehicle_code,omitempty"`
	VehicleService string `json:"vehicle_service,omitempty"`
	Carrier        string `json:"carrier,omitempty"`
	estSortSec     int32
}

func parseJSONCode(raw json.RawMessage) string {
	s := strings.TrimSpace(string(raw))
	s = strings.Trim(s, `"`)
	s = strings.TrimSpace(s)
	if s == "" || s == "null" || s == "0" {
		return ""
	}
	return s
}

type gdyniaDelayInfo struct {
	DelaySec    int32
	IsRealtime  bool
	VehicleCode string
}

func (s *Service) fetchGdyniaStopDelays(ctx context.Context, stopID string) map[string]gdyniaDelayInfo {
	if s.gdyniaDelaysBase == "" || stopID == "" {
		return nil
	}
	var resp struct {
		Delay []struct {
			DelayInSeconds  int             `json:"delayInSeconds"`
			EstimatedTime   string          `json:"estimatedTime"`
			TheoreticalTime string          `json:"theoreticalTime"`
			Status          string          `json:"status"`
			RouteID         int             `json:"routeId"`
			TripID          int             `json:"tripId"`
			VehicleCode     json.RawMessage `json:"vehicleCode"`
		} `json:"delay"`
	}
	u := fmt.Sprintf("%s?stopId=%s", s.gdyniaDelaysBase, url.QueryEscape(stopID))
	if err := s.fetchJSON(ctx, u, nil, &resp); err != nil || len(resp.Delay) == 0 {
		return nil
	}
	out := make(map[string]gdyniaDelayInfo, len(resp.Delay)*2)
	for _, d := range resp.Delay {
		info := gdyniaDelayInfo{
			DelaySec:    int32(d.DelayInSeconds),
			IsRealtime:  strings.EqualFold(d.Status, "REALTIME"),
			VehicleCode: parseJSONCode(d.VehicleCode),
		}
		theo := strings.TrimSpace(d.TheoreticalTime)
		if theo == "" {
			continue
		}
		kExact := fmt.Sprintf("%d_%d_%s", d.RouteID, d.TripID, theo)
		out[kExact] = info
		kFallback := fmt.Sprintf("%d_%s", d.RouteID, theo)
		if _, exists := out[kFallback]; !exists {
			out[kFallback] = info
		}
	}
	return out
}

func (s *Service) HandleTransitDepartures(w http.ResponseWriter, r *http.Request) {
	feedID := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("feed")))
	stopID := strings.TrimSpace(r.URL.Query().Get("stop_id"))
	stopCode := strings.TrimSpace(r.URL.Query().Get("stop_code"))
	stopName := strings.TrimSpace(r.URL.Query().Get("name"))

	if feedID == "" || (stopID == "" && stopCode == "") {
		httpx.WriteError(w, http.StatusBadRequest, "Wymagane parametry feed oraz stop_id.")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	rows := make([]departureRow, 0, 15)
	boardSource := "Rozkład GTFS"
	nowW := warsawNow()

	// 1. Native Real-Time APIs (Gdańsk ZTM & Szczecin ZDiTM)
	if feedID == "gdansk" && s.gdanskDepBase != "" && stopID != "" {
		var resp struct {
			Departures []struct {
				RouteShortName  string          `json:"routeShortName"`
				Headsign        string          `json:"headsign"`
				EstimatedTime   string          `json:"estimatedTime"`
				TheoreticalTime string          `json:"theoreticalTime"`
				DelayInSeconds  int             `json:"delayInSeconds"`
				Status          string          `json:"status"`
				TripID          int             `json:"tripId"`
				VehicleCode     json.RawMessage `json:"vehicleCode"`
				VehicleService  string          `json:"vehicleService"`
			} `json:"departures"`
		}
		u := fmt.Sprintf("%s?stopId=%s", s.gdanskDepBase, url.QueryEscape(stopID))
		if err := s.fetchJSON(ctx, u, nil, &resp); err == nil && len(resp.Departures) > 0 {
			boardSource = "ZTM Gdańsk (Tablica na żywo)"
			loc := nowW.Location()
			for _, d := range resp.Departures {
				estT, err1 := time.Parse(time.RFC3339, d.EstimatedTime)
				theoT, err2 := time.Parse(time.RFC3339, d.TheoreticalTime)
				if err1 != nil {
					estT = theoT
				}
				if err2 != nil {
					theoT = estT
				}
				inMin := int(math.Round(time.Until(estT).Minutes()))
				if inMin < -1 {
					continue
				}
				if inMin < 0 {
					inMin = 0
				}
				vKind := "Autobus"
				if rn, err := strconv.Atoi(strings.TrimSpace(d.RouteShortName)); err == nil && rn >= 1 && rn <= 15 {
					vKind = "Tramwaj"
				}
				vCode := parseJSONCode(d.VehicleCode)
				carrier, _ := s.enrichTransitVehicleMeta("gdansk", vCode, "")
				rows = append(rows, departureRow{
					Line:           d.RouteShortName,
					Headsign:       d.Headsign,
					VehicleKind:    vKind,
					ScheduledTime:  theoT.In(loc).Format("15:04"),
					EstimatedTime:  estT.In(loc).Format("15:04"),
					InMinutes:      inMin,
					DelayMin:       int(math.Round(float64(d.DelayInSeconds) / 60.0)),
					DelaySec:       d.DelayInSeconds,
					IsRealtime:     strings.EqualFold(d.Status, "REALTIME"),
					TripID:         strconv.Itoa(d.TripID),
					FeedID:         "gdansk",
					VehicleCode:    vCode,
					VehicleService: strings.TrimSpace(d.VehicleService),
					Carrier:        carrier,
				})
				if len(rows) >= 15 {
					break
				}
			}
		}
	} else if feedID == "szczecin" && s.szczecinDepBase != "" && stopCode != "" {
		var resp struct {
			StopName   string `json:"stop_name"`
			Departures []struct {
				LineNumber    string  `json:"line_number"`
				Direction     string  `json:"direction"`
				TimeReal      *int    `json:"time_real"`
				TimeScheduled *string `json:"time_scheduled"`
			} `json:"departures"`
		}
		u := fmt.Sprintf("%s/%s", s.szczecinDepBase, url.PathEscape(stopCode))
		if err := s.fetchJSON(ctx, u, nil, &resp); err == nil && len(resp.Departures) > 0 {
			boardSource = "ZDiTM Szczecin (Tablica na żywo)"
			if resp.StopName != "" {
				stopName = resp.StopName
			}
			for _, d := range resp.Departures {
				inMin := 0
				isRT := false
				estClock := ""
				schedClock := ""
				if d.TimeReal != nil {
					inMin = *d.TimeReal
					isRT = true
					estClock = nowW.Add(time.Duration(inMin) * time.Minute).Format("15:04")
					schedClock = estClock
				} else if d.TimeScheduled != nil {
					schedClock = *d.TimeScheduled
					estClock = schedClock
					if sec, ok := parseGTFSSeconds(schedClock); ok {
						nowSec := int32(nowW.Hour()*3600 + nowW.Minute()*60 + nowW.Second())
						diff := int(sec-nowSec) / 60
						if diff < 0 {
							diff += 1440
						}
						inMin = diff
					}
				}
				vKind := "Autobus"
				if rn, err := strconv.Atoi(strings.TrimSpace(d.LineNumber)); err == nil && rn >= 1 && rn <= 12 {
					vKind = "Tramwaj"
				}
				rows = append(rows, departureRow{
					Line:          d.LineNumber,
					Headsign:      d.Direction,
					VehicleKind:   vKind,
					ScheduledTime: schedClock,
					EstimatedTime: estClock,
					InMinutes:     inMin,
					IsRealtime:    isRT,
					FeedID:        "szczecin",
				})
				if len(rows) >= 15 {
					break
				}
			}
		}
	}

	// 2. Universal GTFS Departure Engine (PKP nationwide + all Polish cities + Gdynia ZDiZ / Kraków RT delays + GTFS-RT fleet numbers)
	if len(rows) == 0 {
		loaded := s.gtfs.getLoaded(feedID)
		if loaded == nil {
			s.gtfs.triggerLoadAsync(feedID)
		} else if sIdx, ok := loaded.StopByID[stopID]; ok {
			if stopName == "" {
				stopName = loaded.Stops[sIdx].Name
			}
			boardSource = loaded.Spec.Name + " (Rozkład GTFS)"
			var rtDelays map[string]int32
			var gdyniaDelays map[string]gdyniaDelayInfo
			var liveFleetByTrip map[string]string

			rtCtx, rtCancel := context.WithTimeout(ctx, 3*time.Second)
			if feedID == "gdynia" {
				gdyniaDelays = s.fetchGdyniaStopDelays(rtCtx, stopID)
				if len(gdyniaDelays) > 0 {
					boardSource = "ZKM Gdynia (GTFS + ZDiZ na żywo)"
				}
			} else if feedID == "krakow_t" || feedID == "krakow_a" {
				rtDelays = s.fetchKrakowTripDelays(rtCtx, feedID)
				if len(rtDelays) > 0 {
					boardSource = loaded.Spec.Name + " (GTFS + Opóźnienia RT)"
				}
			}
			if feedID == "gdynia" || feedID == "krakow_t" || feedID == "krakow_a" || feedID == "krakow_m" || feedID == "poznan" || feedID == "torun" || feedID == "legnica" {
				if liveList := s.fetchLiveVehiclesForFeed(rtCtx, feedID); len(liveList) > 0 {
					liveFleetByTrip = make(map[string]string, len(liveList))
					for _, vf := range liveList {
						tid, _ := vf.Properties["trip_id"].(string)
						vc, _ := vf.Properties["vehicle_code"].(string)
						if tid != "" && vc != "" {
							liveFleetByTrip[tid] = vc
						}
					}
				}
			}
			rtCancel()

			nowSec := int32(nowW.Hour()*3600 + nowW.Minute()*60 + nowW.Second())
			lookback := int32(120)
			if len(gdyniaDelays) > 0 || len(rtDelays) > 0 {
				lookback = 900 // 15-min lookback so delayed buses still appear until they arrive
			}
			deps := loaded.StopDepartures[sIdx]
			startIdx := sort.Search(len(deps), func(i int) bool {
				return deps[i].DepSec >= nowSec-lookback
			})
			for i := startIdx; i < len(deps) && len(rows) < 25; i++ {
				ref := deps[i]
				tr := loaded.Trips[ref.TripIdx]
				rt := loaded.Routes[tr.RouteIdx]
				schedClock := formatGTFSClock(ref.DepSec)
				delaySec := int32(0)
				isRT := false
				vehicleCode := ""
				if rtDelays != nil {
					if d, hasD := rtDelays[tr.ID]; hasD {
						delaySec = d
						isRT = true
					}
				}
				if gdyniaDelays != nil {
					parts := strings.Split(tr.ID, "_")
					var matched gdyniaDelayInfo
					var okM bool
					if len(parts) >= 2 {
						matched, okM = gdyniaDelays[rt.ID+"_"+parts[1]+"_"+schedClock]
					}
					if !okM {
						matched, okM = gdyniaDelays[rt.ID+"_"+schedClock]
					}
					if okM {
						delaySec = matched.DelaySec
						isRT = matched.IsRealtime
						vehicleCode = matched.VehicleCode
					}
				}
				if vehicleCode == "" && liveFleetByTrip != nil {
					vehicleCode = liveFleetByTrip[tr.ID]
				}
				estSec := ref.DepSec + delaySec
				if estSec < nowSec-60 {
					continue
				}
				inMin := int(estSec-nowSec) / 60
				if inMin < 0 {
					inMin = 0
				}
				carrier, _ := s.enrichTransitVehicleMeta(feedID, vehicleCode, rt.ID)
				if carrier == "" && rt.AgencyName != "" && !strings.EqualFold(rt.AgencyName, loaded.Spec.Name) {
					carrier = rt.AgencyName
				}
				rows = append(rows, departureRow{
					Line:          rt.ShortName,
					Headsign:      tr.Headsign,
					VehicleKind:   gtfsVehicleKind(rt.RouteType, loaded.Spec.Kind),
					ScheduledTime: schedClock,
					EstimatedTime: formatGTFSClock(estSec),
					InMinutes:     inMin,
					DelayMin:      int(math.Round(float64(delaySec) / 60.0)),
					DelaySec:      int(delaySec),
					IsRealtime:    isRT,
					TripID:        tr.ID,
					FeedID:        feedID,
					VehicleCode:   vehicleCode,
					Carrier:       carrier,
					estSortSec:    estSec,
				})
			}
			sort.SliceStable(rows, func(i, j int) bool {
				return rows[i].estSortSec < rows[j].estSortSec
			})
			if len(rows) > 15 {
				rows = rows[:15]
			}
		}
	}

	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"feed_id":    feedID,
		"stop_id":    stopID,
		"stop_code":  stopCode,
		"stop_name":  stopName,
		"source":     boardSource,
		"updated_at": nowW.Format("15:04:05"),
		"count":      len(rows),
		"departures": rows,
	})
}
