package live

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"nnaper/internal/httpx"
	"strings"
	"time"
)

type adsbdbRouteResp struct {
	Response struct {
		FlightRoute *struct {
			Callsign     string `json:"callsign"`
			CallsignIATA string `json:"callsign_iata"`
			Airline      *struct {
				Name    string `json:"name"`
				ICAO    string `json:"icao"`
				IATA    string `json:"iata"`
				Country string `json:"country"`
			} `json:"airline"`
			Origin *struct {
				ICAO         string  `json:"icao_code"`
				IATA         string  `json:"iata_code"`
				Name         string  `json:"name"`
				Municipality string  `json:"municipality"`
				Country      string  `json:"country_iso_name"`
				Lat          float64 `json:"latitude"`
				Lon          float64 `json:"longitude"`
			} `json:"origin"`
			Destination *struct {
				ICAO         string  `json:"icao_code"`
				IATA         string  `json:"iata_code"`
				Name         string  `json:"name"`
				Municipality string  `json:"municipality"`
				Country      string  `json:"country_iso_name"`
				Lat          float64 `json:"latitude"`
				Lon          float64 `json:"longitude"`
			} `json:"destination"`
		} `json:"flightroute"`
	} `json:"response"`
}

type adsbdbAircraftResp struct {
	Response struct {
		Aircraft *struct {
			Type              string `json:"type"`
			ICAOType          string `json:"icao_type"`
			Manufacturer      string `json:"manufacturer"`
			Registration      string `json:"registration"`
			Owner             string `json:"registered_owner"`
			OwnerCountry      string `json:"registered_owner_country_name"`
			URLPhoto          string `json:"url_photo"`
			URLPhotoThumbnail string `json:"url_photo_thumbnail"`
		} `json:"aircraft"`
	} `json:"response"`
}

type hexdbAircraftResp struct {
	Registration string `json:"Registration"`
	Manufacturer string `json:"Manufacturer"`
	ICAOTypeCode string `json:"ICAOTypeCode"`
	Type         string `json:"Type"`
	Owners       string `json:"RegisteredOwners"`
}

type openSkyTrackResp struct {
	ICAO24    string  `json:"icao24"`
	Callsign  string  `json:"callsign"`
	StartTime float64 `json:"startTime"`
	EndTime   float64 `json:"endTime"`
	Path      [][]any `json:"path"`
}

var allowedAircraftPhotoHosts = map[string]bool{
	"image.airport-data.com": true,
	"airport-data.com":       true,
	"www.airport-data.com":   true,
}

func isAllowedAircraftPhotoURL(rawURL string) bool {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") {
		return false
	}
	return allowedAircraftPhotoHosts[strings.ToLower(u.Hostname())]
}

// HandleAircraftPhoto safely proxies allowlisted aircraft thumbnails from airport-data.com
// so they render under strict img-src 'self' CSP without leaking user IPs.
func (s *Service) HandleAircraftPhoto(w http.ResponseWriter, r *http.Request) {
	rawURL := strings.TrimSpace(r.URL.Query().Get("url"))
	if !isAllowedAircraftPhotoURL(rawURL) {
		httpx.WriteError(w, http.StatusForbidden, "Niedozwolony adres zdjęcia samolotu.")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "Nieprawidłowy URL zdjęcia.")
		return
	}
	req.Header.Set("User-Agent", defaultUserAgent)

	resp, err := s.httpClient.Do(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		if resp != nil {
			resp.Body.Close()
		}
		httpx.WriteError(w, http.StatusNotFound, "Zdjęcie niedostępne.")
		return
	}
	defer resp.Body.Close()

	ct := resp.Header.Get("Content-Type")
	if !strings.HasPrefix(strings.ToLower(ct), "image/") {
		httpx.WriteError(w, http.StatusBadGateway, "Nieprawidłowy format zdjęcia.")
		return
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil || len(data) == 0 {
		httpx.WriteError(w, http.StatusBadGateway, "Błąd odczytu zdjęcia.")
		return
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Cache-Control", "public, max-age=86400")
	_, _ = w.Write(data)
}
