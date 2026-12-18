package live

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"nnaper/internal/httpx"
	"strconv"
	"strings"
	"sync"
	"time"
)

// HandleAircraftDetails aggregates flight route (adsbdb), aircraft metadata & photo (adsbdb/hexdb),
// and real flown ADS-B trajectory (OpenSky /tracks/all) for a selected aircraft.
func (s *Service) HandleAircraftDetails(w http.ResponseWriter, r *http.Request) {
	icao24 := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(r.URL.Query().Get("icao24")), "~"))
	if icao24 == "" {
		icao24 = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(r.URL.Query().Get("hex")), "~"))
	}
	callsign := strings.ToUpper(strings.TrimSpace(r.URL.Query().Get("callsign")))
	curLon, _ := strconv.ParseFloat(strings.TrimSpace(r.URL.Query().Get("lon")), 64)
	curLat, _ := strconv.ParseFloat(strings.TrimSpace(r.URL.Query().Get("lat")), 64)

	if icao24 == "" && callsign == "" {
		httpx.WriteError(w, http.StatusBadRequest, "Wymagany parametr icao24 lub callsign.")
		return
	}

	cacheKey := icao24 + "|" + callsign
	if cached, ok := s.aircraftDetailCache.Get(cacheKey); ok {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "public, max-age=120")
		_, _ = w.Write(cached)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	var (
		wg          sync.WaitGroup
		mu          sync.Mutex
		routeInfo   map[string]any
		originCoord [2]float64
		hasOrigin   bool
		destCoord   [2]float64
		hasDest     bool
		acInfo      map[string]any
		flownTrack  [][]float64
	)

	// 1. Flight Route (Origin -> Destination) via adsbdb.com (fallback hexdb.io + OurAirports)
	if callsign != "" && (s.adsbdbBase != "" || s.hexdbBase != "") {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if s.adsbdbBase != "" {
				var resp adsbdbRouteResp
				u := fmt.Sprintf("%s/callsign/%s", s.adsbdbBase, url.PathEscape(callsign))
				if err := s.fetchJSON(ctx, u, nil, &resp); err == nil && resp.Response.FlightRoute != nil {
					fr := resp.Response.FlightRoute
					info := map[string]any{
						"callsign":      fr.Callsign,
						"callsign_iata": fr.CallsignIATA,
					}
					if fr.Airline != nil {
						info["airline"] = fr.Airline.Name
						info["airline_iata"] = fr.Airline.IATA
					}
					if fr.Origin != nil && validLonLat(fr.Origin.Lon, fr.Origin.Lat) {
						info["origin"] = map[string]any{
							"icao":         fr.Origin.ICAO,
							"iata":         fr.Origin.IATA,
							"name":         fr.Origin.Name,
							"municipality": fr.Origin.Municipality,
							"country":      fr.Origin.Country,
							"lon":          fr.Origin.Lon,
							"lat":          fr.Origin.Lat,
						}
						mu.Lock()
						originCoord = [2]float64{fr.Origin.Lon, fr.Origin.Lat}
						hasOrigin = true
						mu.Unlock()
					}
					if fr.Destination != nil && validLonLat(fr.Destination.Lon, fr.Destination.Lat) {
						info["destination"] = map[string]any{
							"icao":         fr.Destination.ICAO,
							"iata":         fr.Destination.IATA,
							"name":         fr.Destination.Name,
							"municipality": fr.Destination.Municipality,
							"country":      fr.Destination.Country,
							"lon":          fr.Destination.Lon,
							"lat":          fr.Destination.Lat,
						}
						mu.Lock()
						destCoord = [2]float64{fr.Destination.Lon, fr.Destination.Lat}
						hasDest = true
						mu.Unlock()
					}
					mu.Lock()
					routeInfo = info
					mu.Unlock()
					return
				}
			}

			if s.hexdbBase != "" {
				var hr struct {
					Flight string `json:"flight"`
					Route  string `json:"route"`
				}
				u := fmt.Sprintf("%s/route/icao/%s", s.hexdbBase, url.PathEscape(callsign))
				if err := s.fetchJSON(ctx, u, nil, &hr); err == nil && strings.Contains(hr.Route, "-") {
					parts := strings.Split(strings.TrimSpace(hr.Route), "-")
					if len(parts) >= 2 {
						origICAO := strings.TrimSpace(parts[0])
						destICAO := strings.TrimSpace(parts[len(parts)-1])
						origApt, okO := s.lookupAirportByICAO(ctx, origICAO)
						destApt, okD := s.lookupAirportByICAO(ctx, destICAO)
						if okO || okD {
							info := map[string]any{
								"callsign": callsign,
							}
							if okO && validLonLat(origApt.Lon, origApt.Lat) {
								info["origin"] = map[string]any{
									"icao":         origApt.ICAO,
									"iata":         origApt.IATA,
									"name":         origApt.Name,
									"municipality": origApt.Municipality,
									"country":      origApt.Country,
									"lon":          origApt.Lon,
									"lat":          origApt.Lat,
								}
								mu.Lock()
								originCoord = [2]float64{origApt.Lon, origApt.Lat}
								hasOrigin = true
								mu.Unlock()
							}
							if okD && validLonLat(destApt.Lon, destApt.Lat) {
								info["destination"] = map[string]any{
									"icao":         destApt.ICAO,
									"iata":         destApt.IATA,
									"name":         destApt.Name,
									"municipality": destApt.Municipality,
									"country":      destApt.Country,
									"lon":          destApt.Lon,
									"lat":          destApt.Lat,
								}
								mu.Lock()
								destCoord = [2]float64{destApt.Lon, destApt.Lat}
								hasDest = true
								mu.Unlock()
							}
							mu.Lock()
							routeInfo = info
							mu.Unlock()
						}
					}
				}
			}
		}()
	}

	// 2. Aircraft Metadata & Photo via adsbdb.com (fallback hexdb.io)
	if icao24 != "" {
		wg.Add(1)
		go func() {
			defer wg.Done()
			info := map[string]any{}
			if s.adsbdbBase != "" {
				var resp adsbdbAircraftResp
				u := fmt.Sprintf("%s/aircraft/%s", s.adsbdbBase, url.PathEscape(strings.ToUpper(icao24)))
				if err := s.fetchJSON(ctx, u, nil, &resp); err == nil && resp.Response.Aircraft != nil {
					a := resp.Response.Aircraft
					info["registration"] = a.Registration
					info["manufacturer"] = a.Manufacturer
					info["type"] = a.Type
					info["icao_type"] = a.ICAOType
					info["owner"] = a.Owner
					info["owner_country"] = a.OwnerCountry
					photo := strings.TrimSpace(a.URLPhotoThumbnail)
					if photo == "" {
						photo = strings.TrimSpace(a.URLPhoto)
					}
					if isAllowedAircraftPhotoURL(photo) {
						info["photo_proxy_url"] = "/api/live/aircraft-photo?url=" + url.QueryEscape(photo)
					}
				}
			}
			if len(info) == 0 && s.hexdbBase != "" {
				var h hexdbAircraftResp
				u := fmt.Sprintf("%s/aircraft/%s", s.hexdbBase, url.PathEscape(strings.ToUpper(icao24)))
				if err := s.fetchJSON(ctx, u, nil, &h); err == nil && (h.Registration != "" || h.Type != "") {
					info["registration"] = h.Registration
					info["manufacturer"] = h.Manufacturer
					info["type"] = h.Type
					info["icao_type"] = h.ICAOTypeCode
					info["owner"] = h.Owners
				}
			}
			if len(info) > 0 {
				mu.Lock()
				acInfo = info
				mu.Unlock()
			}
		}()
	}

	// 3. Actual Flown ADS-B Trajectory via OpenSky Network /tracks/all
	if icao24 != "" && s.openSkyTrackURL != "" {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var tr openSkyTrackResp
			u := fmt.Sprintf("%s?icao24=%s&time=0", s.openSkyTrackURL, url.QueryEscape(icao24))
			if err := s.fetchJSON(ctx, u, nil, &tr); err == nil && len(tr.Path) >= 1 {
				pts := make([][]float64, 0, len(tr.Path))
				for _, wp := range tr.Path {
					if len(wp) < 3 {
						continue
					}
					lat, ok1 := wp[1].(float64)
					lon, ok2 := wp[2].(float64)
					if !ok1 || !ok2 || !validLonLat(lon, lat) {
						continue
					}
					pts = append(pts, []float64{math.Round(lon*1e5) / 1e5, math.Round(lat*1e5) / 1e5})
				}
				if len(pts) >= 1 {
					mu.Lock()
					flownTrack = pts
					mu.Unlock()
				}
			}
		}()
	}

	wg.Wait()

	// Fallback to server-recorded live ADS-B trail when OpenSky track is unavailable
	if len(flownTrack) < 2 && icao24 != "" {
		if rec := s.getRecordedAircraftTrail(icao24); len(rec) > len(flownTrack) {
			flownTrack = rec
		}
	}

	// Append current live coordinate to flown track if available
	if len(flownTrack) > 0 && validLonLat(curLon, curLat) {
		last := flownTrack[len(flownTrack)-1]
		if math.Abs(last[0]-curLon) > 0.002 || math.Abs(last[1]-curLat) > 0.002 {
			flownTrack = append(flownTrack, []float64{curLon, curLat})
		}
	}
	if len(flownTrack) < 2 {
		flownTrack = nil
	}

	// Build geodesic arcs for planned route
	var plannedArc [][]float64
	var originArc [][]float64
	if hasOrigin && hasDest {
		if validLonLat(curLon, curLat) {
			plannedArc = greatCircleArc(curLon, curLat, destCoord[0], destCoord[1], 32)
			if len(flownTrack) < 2 {
				originArc = greatCircleArc(originCoord[0], originCoord[1], curLon, curLat, 32)
			}
		} else {
			plannedArc = greatCircleArc(originCoord[0], originCoord[1], destCoord[0], destCoord[1], 40)
		}
	} else if hasDest && validLonLat(curLon, curLat) {
		plannedArc = greatCircleArc(curLon, curLat, destCoord[0], destCoord[1], 32)
	}

	payload := map[string]any{
		"icao24":        icao24,
		"callsign":      callsign,
		"route":         routeInfo,
		"aircraft":      acInfo,
		"flown_track":   flownTrack,
		"origin_arc":    originArc,
		"planned_arc":   plannedArc,
		"track_points":  len(flownTrack),
		"has_route":     routeInfo != nil,
		"has_live_path": len(flownTrack) >= 2,
	}

	encoded, err := json.Marshal(payload)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd serializacji szczegółów lotu.")
		return
	}
	if routeInfo != nil || len(flownTrack) >= 2 || acInfo != nil {
		s.aircraftDetailCache.Set(cacheKey, encoded)
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=120")
	_, _ = w.Write(encoded)
}
