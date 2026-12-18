package saved

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"time"
)

const (
	MaxSavedPlacesPerUser = 100
	MaxSavedRoutesPerUser = 100
	MaxRouteWaypoints     = 25
	MaxAvoidPoints        = 50
)

var allowedPlaceIcons = map[string]bool{
	"home":    true,
	"work":    true,
	"star":    true,
	"pin":     true,
	"parking": true,
	"fuel":    true,
	"flag":    true,
}

type SavedPlace struct {
	PlaceID   string    `json:"place_id"`
	Name      string    `json:"name"`
	Label     string    `json:"label"`
	Icon      string    `json:"icon"`
	Address   string    `json:"address"`
	Lat       float64   `json:"lat"`
	Lon       float64   `json:"lon"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

type RouteWaypoint struct {
	Name        string  `json:"name"`
	DisplayName string  `json:"display_name,omitempty"`
	Lat         float64 `json:"lat"`
	Lon         float64 `json:"lon"`
}

type AvoidPointInput struct {
	Lon     float64 `json:"lon"`
	Lat     float64 `json:"lat"`
	RadiusM float64 `json:"radius_m"`
}

type SavedRoute struct {
	RouteID     string            `json:"route_id"`
	Name        string            `json:"name"`
	Waypoints   []RouteWaypoint   `json:"waypoints"`
	Preferences map[string]any    `json:"preferences"`
	AvoidPoints []AvoidPointInput `json:"avoid_points"`
	DistanceM   float64           `json:"distance_m"`
	DurationS   float64           `json:"duration_s"`
	CreatedAt   time.Time         `json:"created_at"`
	UpdatedAt   time.Time         `json:"updated_at"`
}

type CreatePlaceRequest struct {
	Name    string  `json:"name"`
	Label   string  `json:"label"`
	Icon    string  `json:"icon"`
	Address string  `json:"address"`
	Lat     float64 `json:"lat"`
	Lon     float64 `json:"lon"`
}

type CreateRouteRequest struct {
	Name        string            `json:"name"`
	Waypoints   []RouteWaypoint   `json:"waypoints"`
	Preferences map[string]any    `json:"preferences"`
	AvoidPoints []AvoidPointInput `json:"avoid_points"`
	DistanceM   float64           `json:"distance_m"`
	DurationS   float64           `json:"duration_s"`
}

func isValidLonLat(lon, lat float64) bool {
	return !math.IsNaN(lon) && !math.IsNaN(lat) &&
		!math.IsInf(lon, 0) && !math.IsInf(lat, 0) &&
		lat >= -90 && lat <= 90 && lon >= -180 && lon <= 180
}

func truncateRunes(s string, maxLen int) string {
	trimmed := strings.TrimSpace(s)
	runes := []rune(trimmed)
	if len(runes) > maxLen {
		return string(runes[:maxLen])
	}
	return trimmed
}

// ValidateCreatePlace normalizes and validates a saved-place payload.
func ValidateCreatePlace(req CreatePlaceRequest) (CreatePlaceRequest, string) {
	req.Name = truncateRunes(req.Name, 120)
	req.Label = truncateRunes(req.Label, 64)
	req.Address = truncateRunes(req.Address, 255)
	req.Icon = strings.ToLower(strings.TrimSpace(req.Icon))
	if req.Icon == "" {
		req.Icon = "pin"
	}
	if !allowedPlaceIcons[req.Icon] {
		return req, "Nieprawidłowa ikona miejsca (dozwolone: home, work, star, pin, parking, fuel, flag)."
	}
	if req.Name == "" {
		return req, "Nazwa miejsca jest wymagana."
	}
	if !isValidLonLat(req.Lon, req.Lat) || (req.Lon == 0 && req.Lat == 0) {
		return req, "Nieprawidłowe współrzędne geograficzne miejsca."
	}
	return req, ""
}

// ValidateCreateRoute normalizes and validates a saved-route payload.
func ValidateCreateRoute(req CreateRouteRequest) (CreateRouteRequest, []byte, []byte, []byte, string) {
	req.Name = truncateRunes(req.Name, 120)
	if req.Name == "" {
		return req, nil, nil, nil, "Nazwa trasy jest wymagana."
	}
	if len(req.Waypoints) < 2 || len(req.Waypoints) > MaxRouteWaypoints {
		return req, nil, nil, nil, fmt.Sprintf("Trasa musi zawierać od 2 do %d punktów.", MaxRouteWaypoints)
	}
	cleanWaypoints := make([]RouteWaypoint, 0, len(req.Waypoints))
	for i, wp := range req.Waypoints {
		if !isValidLonLat(wp.Lon, wp.Lat) || (wp.Lon == 0 && wp.Lat == 0) {
			return req, nil, nil, nil, fmt.Sprintf("Nieprawidłowe współrzędne punktu #%d.", i+1)
		}
		wp.Name = truncateRunes(wp.Name, 160)
		wp.DisplayName = truncateRunes(wp.DisplayName, 220)
		if wp.Name == "" && wp.DisplayName != "" {
			wp.Name = truncateRunes(wp.DisplayName, 160)
		}
		cleanWaypoints = append(cleanWaypoints, wp)
	}
	req.Waypoints = cleanWaypoints

	if len(req.AvoidPoints) > MaxAvoidPoints {
		return req, nil, nil, nil, fmt.Sprintf("Maksymalnie %d stref unikania.", MaxAvoidPoints)
	}
	cleanAvoid := make([]AvoidPointInput, 0, len(req.AvoidPoints))
	for _, ap := range req.AvoidPoints {
		if !isValidLonLat(ap.Lon, ap.Lat) || math.IsNaN(ap.RadiusM) || math.IsInf(ap.RadiusM, 0) || ap.RadiusM < 0 || ap.RadiusM > 50000 {
			return req, nil, nil, nil, "Nieprawidłowe parametry strefy unikania."
		}
		if ap.RadiusM == 0 {
			ap.RadiusM = 300
		}
		cleanAvoid = append(cleanAvoid, ap)
	}
	req.AvoidPoints = cleanAvoid

	if math.IsNaN(req.DistanceM) || math.IsInf(req.DistanceM, 0) || req.DistanceM < 0 {
		req.DistanceM = 0
	}
	if math.IsNaN(req.DurationS) || math.IsInf(req.DurationS, 0) || req.DurationS < 0 {
		req.DurationS = 0
	}
	if req.Preferences == nil {
		req.Preferences = map[string]any{}
	}

	wpJSON, err := json.Marshal(req.Waypoints)
	if err != nil {
		return req, nil, nil, nil, "Błąd serializacji punktów trasy."
	}
	prefJSON, err := json.Marshal(req.Preferences)
	if err != nil {
		return req, nil, nil, nil, "Błąd serializacji preferencji trasy."
	}
	avoidJSON, err := json.Marshal(req.AvoidPoints)
	if err != nil {
		return req, nil, nil, nil, "Błąd serializacji stref unikania."
	}
	return req, wpJSON, prefJSON, avoidJSON, ""
}
