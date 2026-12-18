package osm

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"nnaper/internal/cache"
	"nnaper/internal/httpx"
)

type globalGeocoder struct {
	baseURL string
	client  *http.Client
	limiter *httpx.RateLimiter
	cache   *cache.LRU[[]map[string]interface{}]
}

func newGlobalGeocoder(baseURL string) *globalGeocoder {
	cleaned := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if cleaned == "" {
		return nil
	}
	return &globalGeocoder{
		baseURL: cleaned,
		client: &http.Client{
			Timeout: 3500 * time.Millisecond,
		},
		limiter: httpx.NewRateLimiter(30, 10),
		cache: cache.NewLRU[[]map[string]interface{}](512, 8*1024*1024, 15*time.Minute, func(v []map[string]interface{}) int64 {
			return int64(len(v))*512 + 64
		}),
	}
}

// ConfigureGlobalGeocoder włącza opcjonalny globalny fallback geokodowania (kompatybilny z Photon).
func (s *Service) ConfigureGlobalGeocoder(baseURL string) {
	s.globalGeocoder = newGlobalGeocoder(baseURL)
}

func (g *globalGeocoder) search(ctx context.Context, query string, limit int) ([]map[string]interface{}, bool) {
	if g == nil || g.baseURL == "" {
		return nil, false
	}
	cleanQuery := strings.TrimSpace(query)
	if cleanQuery == "" {
		return nil, false
	}
	if limit <= 0 {
		limit = 20
	} else if limit > 50 {
		limit = 50
	}

	cacheKey := "search|" + strings.ToLower(cleanQuery) + "|" + strconv.Itoa(limit)
	if cached, ok := g.cache.Get(cacheKey); ok {
		return cached, true
	}

	if allowed, _ := g.limiter.Allow("global"); !allowed {
		return nil, false
	}

	endpoint := fmt.Sprintf("%s/api?q=%s&limit=%d", g.baseURL, url.QueryEscape(cleanQuery), limit)
	features, ok := g.fetchFeatureCollection(ctx, endpoint)
	if !ok {
		return nil, false
	}
	g.cache.Set(cacheKey, features)
	return features, true
}

func (g *globalGeocoder) reverse(ctx context.Context, lat, lon float64) ([]map[string]interface{}, bool) {
	if g == nil || g.baseURL == "" || !validWGS84(lat, lon) {
		return nil, false
	}
	cacheKey := fmt.Sprintf("rev|%.5f|%.5f", lat, lon)
	if cached, ok := g.cache.Get(cacheKey); ok {
		return cached, true
	}

	if allowed, _ := g.limiter.Allow("global"); !allowed {
		return nil, false
	}

	endpoint := fmt.Sprintf("%s/reverse?lat=%.6f&lon=%.6f", g.baseURL, lat, lon)
	features, ok := g.fetchFeatureCollection(ctx, endpoint)
	if !ok {
		return nil, false
	}
	if len(features) > 1 {
		features = features[:1]
	}
	g.cache.Set(cacheKey, features)
	return features, true
}

func (g *globalGeocoder) fetchFeatureCollection(ctx context.Context, endpoint string) ([]map[string]interface{}, bool) {
	reqCtx, cancel := context.WithTimeout(ctx, 3500*time.Millisecond)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, false
	}
	req.Header.Set("User-Agent", "NNAPER/1.0")
	req.Header.Set("Accept", "application/json")

	res, err := g.client.Do(req)
	if err != nil {
		return nil, false
	}
	defer res.Body.Close()

	if res.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 4096))
		return nil, false
	}

	var payload struct {
		Features []map[string]interface{} `json:"features"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 2<<20)).Decode(&payload); err != nil {
		return nil, false
	}

	out := make([]map[string]interface{}, 0, len(payload.Features))
	for _, raw := range payload.Features {
		if norm := normalizePhotonFeature(raw); norm != nil {
			out = append(out, norm)
		}
	}
	return out, true
}

func normalizePhotonFeature(raw map[string]interface{}) map[string]interface{} {
	if raw == nil {
		return nil
	}
	geom, _ := raw["geometry"].(map[string]interface{})
	if geom == nil {
		return nil
	}
	rawCoords, _ := geom["coordinates"].([]interface{})
	if len(rawCoords) < 2 {
		return nil
	}
	lon, okLon := rawCoords[0].(float64)
	lat, okLat := rawCoords[1].(float64)
	if !okLon || !okLat || !validWGS84(lat, lon) {
		return nil
	}

	props, _ := raw["properties"].(map[string]interface{})
	strProp := func(keys ...string) string {
		for _, k := range keys {
			if v, ok := props[k].(string); ok && strings.TrimSpace(v) != "" {
				return strings.TrimSpace(v)
			}
		}
		return ""
	}
	var osmID int64
	if v, ok := props["osm_id"].(float64); ok {
		osmID = int64(v)
	}

	city := strProp("city", "town", "village", "municipality", "county")
	placeType := strProp("osm_value", "type")

	return map[string]interface{}{
		"type": "Feature",
		"geometry": map[string]interface{}{
			"type":        "Point",
			"coordinates": []float64{lon, lat},
		},
		"properties": map[string]interface{}{
			"osm_id":      osmID,
			"osm_type":    strProp("osm_type"),
			"osm_value":   placeType,
			"type":        placeType,
			"name":        strProp("name"),
			"street":      strProp("street"),
			"housenumber": strProp("housenumber"),
			"city":        city,
			"postcode":    strProp("postcode"),
			"state":       strProp("state"),
			"country":     strProp("country"),
			"countrycode": strProp("countrycode"),
		},
	}
}

func featureDedupKey(feat map[string]interface{}) string {
	props, _ := feat["properties"].(map[string]interface{})
	name, _ := props["name"].(string)
	geom, _ := feat["geometry"].(map[string]interface{})
	coords, _ := geom["coordinates"].([]float64)
	var lon, lat float64
	if len(coords) >= 2 {
		lon, lat = coords[0], coords[1]
	} else if rawCoords, ok := geom["coordinates"].([]interface{}); ok && len(rawCoords) >= 2 {
		lon, _ = rawCoords[0].(float64)
		lat, _ = rawCoords[1].(float64)
	}
	rLat := math.Round(lat*10000) / 10000
	rLon := math.Round(lon*10000) / 10000
	return fmt.Sprintf("%s|%.4f|%.4f", strings.ToLower(strings.TrimSpace(name)), rLat, rLon)
}

func mergeAndDeduplicateFeatures(local []map[string]interface{}, global []map[string]interface{}, limit int) []map[string]interface{} {
	if limit <= 0 {
		limit = len(local) + len(global)
	}
	seen := make(map[string]struct{}, len(local)+len(global))
	merged := make([]map[string]interface{}, 0, len(local)+len(global))

	appendUnique := func(list []map[string]interface{}) {
		for _, f := range list {
			if len(merged) >= limit {
				return
			}
			key := featureDedupKey(f)
			if _, exists := seen[key]; exists {
				continue
			}
			seen[key] = struct{}{}
			merged = append(merged, f)
		}
	}

	appendUnique(local)
	appendUnique(global)
	return merged
}
