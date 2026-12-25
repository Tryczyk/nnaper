package config

import (
	"bufio"
	"log"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

type Config struct {
	Port                   int
	DBURL                  string
	OSRMURL                string
	OSMPBFPath             string
	CORSOrigins            []string
	TrustedProxies         []string
	DataDir                string
	UploadDir              string
	HistoryFile            string
	MaxSpeedKMH            float64
	MatchChunkSize         int
	OSRMConcurrency        int
	OSMAutoUpdate          bool
	OSMPreferredHour       int
	OSMRetryIntervalMin    int
	OSMUpdateBaseURL       string
	CookieSecure           bool
	SessionTTLDays         int
	AdminBootstrapUsername string
	MaxUploadBytes         int64
	CanardAutoSync         bool
	CanardSyncBbox         string
	WindyWebcamsAPIKey     string
	AppTimezone            string
	GlobalHybridEnabled    bool
	GlobalGeocoderURL      string
	GlobalOSRMURL          string
	LocalRegionBbox        string
	LogFormat              string
	DiagnosticsToken       string
}

func LoadConfig() *Config {
	loadDotEnv(".env")

	port := 8000
	if pStr := os.Getenv("PORT"); pStr != "" {
		if p, err := strconv.Atoi(pStr); err == nil && p >= 1 && p <= 65535 {
			port = p
		} else {
			log.Printf("[CONFIG WARNING] Nieprawidłowa wartość PORT=%q, używam domyślnego %d", pStr, port)
		}
	} else if pStr := os.Getenv("API_PORT"); pStr != "" {
		if p, err := strconv.Atoi(pStr); err == nil && p >= 1 && p <= 65535 {
			port = p
		} else {
			log.Printf("[CONFIG WARNING] Nieprawidłowa wartość API_PORT=%q, używam domyślnego %d", pStr, port)
		}
	}

	dbURL := os.Getenv("DB_URL")
	if dbURL == "" {
		dbURL = "postgresql://nnaper:nnaper@localhost:5432/nnaper_db"
		log.Println("[CONFIG WARNING] DB_URL nie ustawione — używam domyślnych danych deweloperskich localhost.")
	} else if strings.Contains(dbURL, "://nnaper:nnaper@") {
		log.Println("[CONFIG WARNING] Wykryto domyślne hasło bazy danych ('nnaper'). Zmień je poza lokalnym środowiskiem.")
	}

	osrmURL := strings.TrimRight(os.Getenv("OSRM_URL"), "/")
	if osrmURL == "" {
		osrmURL = "http://localhost:5000"
	}

	corsRaw := os.Getenv("CORS_ORIGINS")
	var corsOrigins []string
	if corsRaw != "" {
		for _, o := range strings.Split(corsRaw, ",") {
			if trimmed := strings.TrimSpace(o); trimmed != "" {
				corsOrigins = append(corsOrigins, trimmed)
			}
		}
	}
	if len(corsOrigins) == 0 {
		corsOrigins = []string{
			"http://localhost:8080",
			"http://127.0.0.1:8080",
			"http://localhost:5173",
			"http://127.0.0.1:5173",
		}
	}

	allowMobileSchemes := strings.ToLower(strings.TrimSpace(os.Getenv("CORS_ALLOW_MOBILE_SCHEMES")))
	if allowMobileSchemes != "false" && allowMobileSchemes != "0" {
		mobileSchemes := []string{
			"capacitor://localhost",
			"https://localhost",
			"ionic://localhost",
		}
		for _, scheme := range mobileSchemes {
			exists := false
			for _, o := range corsOrigins {
				if o == scheme {
					exists = true
					break
				}
			}
			if !exists {
				corsOrigins = append(corsOrigins, scheme)
			}
		}
	}

	trustedRaw := strings.TrimSpace(os.Getenv("TRUSTED_PROXIES"))
	if trustedRaw == "" {
		trustedRaw = "127.0.0.1/32,::1/128,10.0.0.0/8,172.16.0.0/12,192.168.0.0/16"
	}
	var trustedProxies []string
	for _, entry := range strings.Split(trustedRaw, ",") {
		if trimmed := strings.TrimSpace(entry); trimmed != "" {
			trustedProxies = append(trustedProxies, trimmed)
		}
	}

	dataDir := os.Getenv("DATA_DIR")
	if dataDir == "" {
		dataDir = "data"
	}

	uploadDir := strings.TrimSpace(os.Getenv("UPLOAD_DIR"))
	if uploadDir == "" {
		uploadDir = filepath.Join(dataDir, "uploads")
	}
	historyFile := filepath.Join(dataDir, "parsed_history.json")

	maxSpeed := 1000.0
	if sStr := os.Getenv("MAX_SPEED_KMH"); sStr != "" {
		if s, err := strconv.ParseFloat(sStr, 64); err == nil && !math.IsNaN(s) && !math.IsInf(s, 0) && s > 0 && s <= 5000 {
			maxSpeed = s
		} else {
			log.Printf("[CONFIG WARNING] Nieprawidłowa wartość MAX_SPEED_KMH=%q, używam %.1f", sStr, maxSpeed)
		}
	}

	chunkSize := 100
	if cStr := os.Getenv("MATCH_CHUNK_SIZE"); cStr != "" {
		if c, err := strconv.Atoi(cStr); err == nil && c >= 2 && c <= 500 {
			chunkSize = c
		} else {
			log.Printf("[CONFIG WARNING] Nieprawidłowa wartość MATCH_CHUNK_SIZE=%q, używam %d", cStr, chunkSize)
		}
	}

	concurrency := 24
	if cStr := os.Getenv("OSRM_CONCURRENCY"); cStr != "" {
		if c, err := strconv.Atoi(cStr); err == nil && c >= 1 && c <= 64 {
			concurrency = c
		} else {
			log.Printf("[CONFIG WARNING] Nieprawidłowa wartość OSRM_CONCURRENCY=%q, używam %d", cStr, concurrency)
		}
	}

	uploadDir = ensureWritableDir(uploadDir, filepath.Join(os.TempDir(), "nnaper-uploads"))

	osmPbfPath := strings.TrimSpace(os.Getenv("OSM_PBF_PATH"))
	if osmPbfPath == "" {
		osmFileName := strings.TrimSpace(os.Getenv("OSM_FILE_NAME"))
		if osmFileName != "" {
			base := filepath.Base(osmFileName)
			if base != "" && base != "." && base != string(filepath.Separator) {
				osmPbfPath = filepath.Join("osm_data", base)
			}
		}
	}

	osmAutoUpdate := false
	if auStr := os.Getenv("OSM_AUTO_UPDATE"); auStr != "" {
		if val, err := strconv.ParseBool(auStr); err == nil {
			osmAutoUpdate = val
		}
	} else if auStr := os.Getenv("OSM_AUTO_UPDATE_ENABLED"); auStr != "" {
		if val, err := strconv.ParseBool(auStr); err == nil {
			osmAutoUpdate = val
		}
	}

	osmPreferredHour := 3
	if phStr := os.Getenv("OSM_PREFERRED_HOUR"); phStr != "" {
		if val, err := strconv.Atoi(phStr); err == nil && val >= 0 && val <= 23 {
			osmPreferredHour = val
		}
	}

	osmRetryMin := 15
	if rmStr := os.Getenv("OSM_RETRY_INTERVAL_MINUTES"); rmStr != "" {
		if val, err := strconv.Atoi(rmStr); err == nil && val > 0 && val <= 1440 {
			osmRetryMin = val
		}
	}

	osmUpdateBaseURL := strings.TrimSpace(os.Getenv("OSM_UPDATE_BASE_URL"))

	cookieSecure := false
	if csStr := os.Getenv("COOKIE_SECURE"); csStr != "" {
		if val, err := strconv.ParseBool(csStr); err == nil {
			cookieSecure = val
		}
	}

	sessionTTLDays := 30
	if ttlStr := os.Getenv("SESSION_TTL_DAYS"); ttlStr != "" {
		if val, err := strconv.Atoi(ttlStr); err == nil && val >= 1 && val <= 365 {
			sessionTTLDays = val
		}
	}

	adminBootstrap := strings.TrimSpace(os.Getenv("ADMIN_BOOTSTRAP_USERNAME"))

	maxUploadMB := int64(2048) // 2 GiB default cap
	if muStr := os.Getenv("MAX_UPLOAD_MB"); muStr != "" {
		if val, err := strconv.ParseInt(muStr, 10, 64); err == nil && val >= 1 && val <= 20480 {
			maxUploadMB = val
		}
	}

	canardAutoSync := true
	if csStr := os.Getenv("CANARD_AUTO_SYNC"); csStr != "" {
		if val, err := strconv.ParseBool(csStr); err == nil {
			canardAutoSync = val
		}
	}
	canardSyncBbox := strings.TrimSpace(os.Getenv("CANARD_SYNC_BBOX"))
	windyWebcamsKey := strings.TrimSpace(os.Getenv("WINDY_WEBCAMS_API_KEY"))
	appTimezone := strings.TrimSpace(os.Getenv("APP_TIMEZONE"))
	if appTimezone == "" {
		appTimezone = "Europe/Warsaw"
	}

	globalHybridEnabled := true
	if ghStr := strings.TrimSpace(os.Getenv("GLOBAL_HYBRID_ENABLED")); ghStr != "" {
		if val, err := strconv.ParseBool(ghStr); err == nil {
			globalHybridEnabled = val
		}
	}

	globalGeocoderURL := strings.TrimRight(strings.TrimSpace(os.Getenv("GLOBAL_GEOCODER_URL")), "/")
	if globalGeocoderURL == "" {
		globalGeocoderURL = "https://photon.komoot.io"
	}

	globalOSRMURL := strings.TrimRight(strings.TrimSpace(os.Getenv("GLOBAL_OSRM_URL")), "/")
	if globalOSRMURL == "" {
		globalOSRMURL = "https://router.project-osrm.org"
	}

	localRegionBbox := strings.TrimSpace(os.Getenv("LOCAL_REGION_BBOX"))
	if localRegionBbox != "" {
		if _, ok := ParseBbox4(localRegionBbox); !ok {
			log.Printf("[CONFIG WARNING] Nieprawidłowa wartość LOCAL_REGION_BBOX=%q — pomijam lokalny bbox (tryb globalny)", localRegionBbox)
			localRegionBbox = ""
		}
	}

	logFormat := strings.ToLower(strings.TrimSpace(os.Getenv("LOG_FORMAT")))
	if logFormat != "json" {
		logFormat = "text"
	}
	diagnosticsToken := strings.TrimSpace(os.Getenv("DIAGNOSTICS_TOKEN"))

	return &Config{
		Port:                   port,
		DBURL:                  dbURL,
		OSRMURL:                osrmURL,
		OSMPBFPath:             osmPbfPath,
		CORSOrigins:            corsOrigins,
		TrustedProxies:         trustedProxies,
		DataDir:                dataDir,
		UploadDir:              uploadDir,
		HistoryFile:            historyFile,
		MaxSpeedKMH:            maxSpeed,
		MatchChunkSize:         chunkSize,
		OSRMConcurrency:        concurrency,
		OSMAutoUpdate:          osmAutoUpdate,
		OSMPreferredHour:       osmPreferredHour,
		OSMRetryIntervalMin:    osmRetryMin,
		OSMUpdateBaseURL:       osmUpdateBaseURL,
		CookieSecure:           cookieSecure,
		SessionTTLDays:         sessionTTLDays,
		AdminBootstrapUsername: adminBootstrap,
		MaxUploadBytes:         maxUploadMB * 1024 * 1024,
		CanardAutoSync:         canardAutoSync,
		CanardSyncBbox:         canardSyncBbox,
		WindyWebcamsAPIKey:     windyWebcamsKey,
		AppTimezone:            appTimezone,
		GlobalHybridEnabled:    globalHybridEnabled,
		GlobalGeocoderURL:      globalGeocoderURL,
		GlobalOSRMURL:          globalOSRMURL,
		LocalRegionBbox:        localRegionBbox,
		LogFormat:              logFormat,
		DiagnosticsToken:       diagnosticsToken,
	}
}

// ParseBbox4 parsuje bbox w formacie "minLon,minLat,maxLon,maxLat".
func ParseBbox4(raw string) ([4]float64, bool) {
	var out [4]float64
	parts := strings.Split(strings.TrimSpace(raw), ",")
	if len(parts) != 4 {
		return out, false
	}
	for i := 0; i < 4; i++ {
		v, err := strconv.ParseFloat(strings.TrimSpace(parts[i]), 64)
		if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
			return out, false
		}
		out[i] = v
	}
	if out[0] < -180 || out[2] > 180 || out[1] < -90 || out[3] > 90 || out[0] >= out[2] || out[1] >= out[3] {
		return out, false
	}
	return out, true
}

func loadDotEnv(path string) {
	file, err := os.Open(path)
	if err != nil {
		return
	}
	defer file.Close()

	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 0, 64*1024), 512*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if len(line) == 0 || strings.HasPrefix(line, "#") {
			continue
		}
		parts := strings.SplitN(line, "=", 2)
		if len(parts) != 2 {
			continue
		}
		k := strings.TrimSpace(parts[0])
		if k == "" {
			continue
		}
		rawVal := strings.TrimSpace(parts[1])
		v := parseDotEnvValue(rawVal)
		if _, exists := os.LookupEnv(k); !exists {
			if err := os.Setenv(k, v); err != nil {
				log.Printf("[CONFIG WARNING] Nie udało się ustawić zmiennej %q: %v", k, err)
			}
		}
	}
	if err := scanner.Err(); err != nil {
		log.Printf("[CONFIG WARNING] Błąd odczytu %s: %v", path, err)
	}
}

func parseDotEnvValue(raw string) string {
	if len(raw) >= 2 {
		if (raw[0] == '"' && raw[len(raw)-1] == '"') || (raw[0] == '\'' && raw[len(raw)-1] == '\'') {
			return raw[1 : len(raw)-1]
		}
	}
	// Strip inline comments for unquoted values (preceded by whitespace)
	if idx := strings.Index(raw, " #"); idx >= 0 {
		return strings.TrimSpace(raw[:idx])
	}
	return raw
}

func ensureWritableDir(dir, fallback string) string {
	if tryWritableDir(dir) {
		return dir
	}
	if fallback != "" && fallback != dir && tryWritableDir(fallback) {
		log.Printf("[CONFIG WARNING] Katalog %q nie jest zapisywalny, używam katalogu zastępczego %q", dir, fallback)
		return fallback
	}
	log.Printf("[CONFIG WARNING] Katalog uploadów %q nie jest zapisywalny (brak działającego katalogu zastępczego %q)", dir, fallback)
	return dir
}

func tryWritableDir(dir string) bool {
	if dir == "" {
		return false
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return false
	}
	f, err := os.CreateTemp(dir, ".nnaper-write-check-*")
	if err != nil {
		return false
	}
	name := f.Name()
	_ = f.Close()
	_ = os.Remove(name)
	return true
}
