package main

import (
	"context"
	"crypto/subtle"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"runtime"
	"runtime/pprof"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/go-chi/cors"
	"github.com/jackc/pgx/v5/pgxpool"

	"nnaper/internal/apptz"
	"nnaper/internal/auth"
	"nnaper/internal/badges"
	"nnaper/internal/canard"
	"nnaper/internal/config"
	"nnaper/internal/dates"
	"nnaper/internal/db"
	"nnaper/internal/discovery"
	"nnaper/internal/epochs"
	"nnaper/internal/export"
	"nnaper/internal/features"
	"nnaper/internal/foggrid"
	"nnaper/internal/httpx"
	"nnaper/internal/jobs"
	"nnaper/internal/live"
	"nnaper/internal/osm"
	"nnaper/internal/refuels"
	"nnaper/internal/routing"
	"nnaper/internal/saved"
	"nnaper/internal/share"
	"nnaper/internal/tiles"
)

func main() {
	log.Println("[NNAPER] Inicjalizacja serwera Go...")

	cfg := config.LoadConfig()
	if err := apptz.Set(cfg.AppTimezone); err != nil {
		log.Fatalf("[NNAPER FATAL] Nieprawidłowa strefa APP_TIMEZONE=%q: %v", cfg.AppTimezone, err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Połączenie z bazą PostgreSQL i automatyczne migracje schematu (goose)
	database, err := db.Connect(ctx, cfg.DBURL)
	if err != nil {
		log.Fatalf("[NNAPER FATAL] Nie można połączyć się z PostgreSQL: %v", err)
	}
	defer database.Close()
	log.Println("[NNAPER] Połączenie z PostgreSQL oraz migracje schematu zakończone pomyślnie.")

	if len(os.Args) > 1 {
		if err := runCommand(ctx, database.Pool, os.Args[1:]); err != nil {
			log.Printf("[NNAPER] %v", err)
			database.Close()
			os.Exit(1)
		}
		return
	}

	// Inicjalizacja serwisów domenowych
	tilesService := tiles.NewService(database.Pool)
	featuresService := features.NewService(database.Pool)
	fogGridService := foggrid.NewService(database.Pool)
	featuresService.SetFogGrid(fogGridService)
	go fogGridService.WarmUp(context.Background())
	routingService := routing.NewService(database.Pool, cfg.OSRMURL)
	osmService := osm.NewService(database.Pool)
	go osmService.WarmUpLayersCatalog(context.Background())
	if cfg.GlobalHybridEnabled {
		bbox, _ := config.ParseBbox4(cfg.LocalRegionBbox)
		routingService.ConfigureGlobalFallback(cfg.GlobalOSRMURL, bbox)
		osmService.ConfigureGlobalGeocoder(cfg.GlobalGeocoderURL)
	}

	invalidateAllUserCaches := func(userID string) {
		tilesService.ClearUserCache(userID)
		featuresService.ClearUserCache(userID)
		fogGridService.InvalidateUser(userID)
		routingService.InvalidateUserTraversed(userID)
	}
	invalidateOSMCaches := func() {
		routingService.InvalidateGraphCache()
		fogGridService.InvalidateOSM()
		go fogGridService.WarmUp(context.Background())
	}

	authService := auth.NewService(database.Pool, auth.ServiceOptions{
		CookieSecure:           cfg.CookieSecure,
		SessionTTL:             time.Duration(cfg.SessionTTLDays) * 24 * time.Hour,
		AdminBootstrapUsername: cfg.AdminBootstrapUsername,
		OnUserDataChanged:      invalidateAllUserCaches,
	})
	authService.EnsureBootstrapAdmin(ctx)

	datesService := dates.NewService(database.Pool)
	epochsService := epochs.NewService(database.Pool, tilesService, invalidateAllUserCaches)
	exportService := export.NewService(database.Pool)
	savedService := saved.NewService(database.Pool)
	refuelsService := refuels.NewService(database.Pool)
	shareService := share.NewService(database.Pool)
	jobsManager := jobs.NewManager(database.Pool, cfg, tilesService, invalidateAllUserCaches)
	osmUpdater := osm.NewUpdater(database.Pool, cfg, invalidateOSMCaches)
	badgesService := badges.NewService(database.Pool)
	discoveryService := discovery.NewService(database.Pool, cfg.OSMPBFPath)
	canardService := canard.NewService(database.Pool, cfg.CanardSyncBbox, nil)
	liveService := live.NewService(database.Pool, live.Options{
		WindyWebcamsAPIKey: cfg.WindyWebcamsAPIKey,
		OSRMURL:            cfg.OSRMURL,
	})

	var bgWG sync.WaitGroup

	// Asynchroniczne indeksowanie pliku .osm.pbf (infrastruktura, POI, adresy offline, graf dróg, granice)
	if cfg.OSMPBFPath != "" {
		bgWG.Add(1)
		go func() {
			defer bgWG.Done()
			if err := osm.EnsureIndexed(ctx, database.Pool, cfg.OSMPBFPath, invalidateOSMCaches); err != nil {
				log.Printf("[NNAPER OSM WARNING] Indeksowanie PBF: %v\n", err)
			}
		}()
	} else {
		log.Println("[NNAPER OSM] Tryb API-only (brak OSM_FILE_NAME/OSM_PBF_PATH) — pomijam indeksowanie PBF.")
	}

	// Inicjalizacja bazy CANARD (fotoradary, OPP, RedLight) oraz opcjonalna synchronizacja Overpass w tle
	canardService.StartAutoSync(ctx, cfg.CanardAutoSync)

	// Uruchomienie harmonogramu automatycznych aktualizacji przyrostowych PBF (anacron / catch-up / nocne)
	osmUpdater.StartScheduler(ctx)

	// Okresowa synchronizacja kolejek SOR z systemu TOPSOR (pacjent.gov.pl, co 5 minut)
	liveService.StartSORAutoSync(ctx, &bgWG)

	// Dopasowanie przejazdów z telefonu do dróg (OSRM), po zakończeniu przejazdu
	epochsService.StartMobileSnap(ctx, &bgWG, cfg.OSRMURL, cfg.OSRMConcurrency)

	// Okresowe czyszczenie wygasłych sesji użytkowników (co 1h)
	bgWG.Add(1)
	go func() {
		defer bgWG.Done()
		ticker := time.NewTicker(1 * time.Hour)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if deleted, err := auth.CleanupExpiredSessions(ctx, database.Pool); err == nil && deleted > 0 {
					log.Printf("[NNAPER AUTH] Usunięto %d wygasłych sesji użytkowników.", deleted)
				}
			}
		}
	}()

	// Limitery żądań (per-IP token bucket)
	authLimiter := httpx.NewRateLimiter(15, 10)
	routeLimiter := httpx.NewRateLimiter(30, 10)
	geocodeLimiter := httpx.NewRateLimiter(90, 30)
	liveLimiter := httpx.NewRateLimiter(180, 60)
	liveTileLimiter := httpx.NewRateLimiter(480, 120)
	refreshLimiter := httpx.NewRateLimiter(6, 3)
	uploadLimiter := httpx.NewRateLimiter(12, 4)
	telemetryLimiter := httpx.NewRateLimiter(60, 20)
	exportLimiter := httpx.NewRateLimiter(24, 10)

	appLogger := httpx.NewLogger(cfg.LogFormat)

	// Konfiguracja routera Chi
	r := chi.NewRouter()

	r.Use(middleware.RequestID)
	r.Use(httpx.TrustedRealIP(cfg.TrustedProxies))
	r.Use(httpx.SlogRequestLogger(appLogger))
	r.Use(middleware.Recoverer)

	// Konfiguracja CORS
	r.Use(cors.Handler(cors.Options{
		AllowedOrigins:   cfg.CORSOrigins,
		AllowedMethods:   []string{"GET", "POST", "PUT", "DELETE", "OPTIONS"},
		AllowedHeaders:   []string{"Accept", "Authorization", "Content-Type", "X-Filename", "X-CSRF-Token"},
		ExposedHeaders:   []string{"Link", "Content-Disposition", "X-Export-Total", "X-Export-Step"},
		AllowCredentials: true,
		MaxAge:           300,
	}))

	// Rejestracja endpointów API
	r.Route("/api", func(api chi.Router) {
		api.Use(auth.AuthMiddleware(database.Pool, false))
		api.Use(auth.CSRFMiddleware)

		// Endpointy publiczne i z opcjonalną autoryzacją (tryb Gościa/Demo bez historii innych użytkowników)
		api.Get("/health", func(w http.ResponseWriter, r *http.Request) {
			httpx.WriteJSON(w, http.StatusOK, map[string]string{"status": "ok"})
		})
		api.Get("/health/ready", func(w http.ResponseWriter, r *http.Request) {
			readyCtx, readyCancel := context.WithTimeout(r.Context(), 2*time.Second)
			defer readyCancel()
			if err := database.Pool.Ping(readyCtx); err != nil {
				httpx.WriteJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "degraded", "db": "error"})
				return
			}
			httpx.WriteJSON(w, http.StatusOK, map[string]string{"status": "ready", "db": "ok"})
		})
		api.Get("/internal/diagnostics", func(w http.ResponseWriter, r *http.Request) {
			if !authorizeDiagnosticsRequest(r, cfg.DiagnosticsToken) {
				httpx.WriteError(w, http.StatusForbidden, "Brak dostępu do diagnostyki wewnętrznej.")
				return
			}
			pgStat := database.Pool.Stat()
			tileEntries, tileBytes := tilesService.CacheStats()
			featEntries, featBytes := featuresService.CacheStats()
			httpx.WriteJSON(w, http.StatusOK, map[string]any{
				"status": "ok",
				"pg_pool": map[string]any{
					"acquire_count":  pgStat.AcquireCount(),
					"acquired_conns": pgStat.AcquiredConns(),
					"idle_conns":     pgStat.IdleConns(),
					"total_conns":    pgStat.TotalConns(),
					"max_conns":      pgStat.MaxConns(),
				},
				"caches": map[string]any{
					"routing": routingService.CacheStats(),
					"tiles": map[string]any{
						"entries": tileEntries,
						"bytes":   tileBytes,
					},
					"features": map[string]any{
						"entries": featEntries,
						"bytes":   featBytes,
					},
				},
				"parser_queue": jobsManager.QueueStats(),
				"memory":       memoryStats(),
			})
		})
		api.Get("/internal/heap", func(w http.ResponseWriter, r *http.Request) {
			if !authorizeDiagnosticsRequest(r, cfg.DiagnosticsToken) {
				httpx.WriteError(w, http.StatusForbidden, "Brak dostępu do diagnostyki wewnętrznej.")
				return
			}
			w.Header().Set("Content-Type", "application/octet-stream")
			runtime.GC()
			_ = pprof.Lookup("heap").WriteTo(w, 0)
		})
		api.With(authLimiter.Middleware).Post("/auth/register", authService.HandleRegister)
		api.With(authLimiter.Middleware).Post("/auth/login", authService.HandleLogin)

		// Presety, drzewo dat i kafelki
		api.Get("/presets", authService.HandleListPresets)
		api.Get("/dates-tree", datesService.HandleDatesTree)
		api.Get("/time-tree", datesService.HandleTimeTree)
		api.Get("/track/{z}/{x}/{y}.pbf", tilesService.HandleGetTrackTile)
		api.Get("/infrastructure/{z}/{x}/{y}.pbf", osmService.HandleGetInfrastructureTile)
		api.Get("/poi/{z}/{x}/{y}.pbf", osmService.HandleGetPOITile)
		api.Get("/poi/details", osmService.HandleGetPOIDetails)
		api.Get("/osm/layers-catalog", osmService.HandleGetLayersCatalog)

		// Status aktualizacji OSM oraz rejestru CANARD (fotoradary, OPP, RedLight)
		api.Get("/osm/update/status", osmUpdater.HandleGetStatus)
		api.Get("/canard/status", canardService.HandleStatus)

		// Warstwy na żywo (darmowe otwarte API: ADS-B samoloty + trasy + lotniska, AIS statki + porty, kamery, utrudnienia, radar, IMGW, GIOŚ, komunikacja & PKP)
		api.With(liveLimiter.Middleware).Get("/live/aircraft", liveService.HandleAircraft)
		api.With(liveLimiter.Middleware).Get("/live/aircraft/details", liveService.HandleAircraftDetails)
		api.With(liveLimiter.Middleware).Get("/live/aircraft-photo", liveService.HandleAircraftPhoto)
		api.With(liveLimiter.Middleware).Get("/live/airports", liveService.HandleAirports)
		api.With(liveLimiter.Middleware).Get("/live/ships", liveService.HandleShips)
		api.With(liveTileLimiter.Middleware).Get("/live/ships/tiles/{z}/{x}/{y}.pbf", liveService.HandleShipTile)
		api.With(liveLimiter.Middleware).Get("/live/ships/vessel/{mmsi}", liveService.HandleShipDetail)
		api.With(liveLimiter.Middleware).Get("/live/ships/vessel/{mmsi}/track", liveService.HandleShipTrack)
		api.With(liveLimiter.Middleware).Get("/live/ports", liveService.HandlePorts)
		api.With(liveLimiter.Middleware).Get("/live/cameras", liveService.HandleCameras)
		api.With(liveLimiter.Middleware).Get("/live/camera-image", liveService.HandleCameraImage)
		api.With(liveLimiter.Middleware).Get("/live/incidents", liveService.HandleIncidents)
		api.With(liveLimiter.Middleware).Get("/live/radar", liveService.HandleRadar)
		api.With(liveLimiter.Middleware).Get("/live/weather", liveService.HandleWeather)
		api.With(liveLimiter.Middleware).Get("/live/hydro", liveService.HandleHydro)
		api.With(liveLimiter.Middleware).Get("/live/satellites", liveService.HandleSatellites)
		api.With(liveLimiter.Middleware).Get("/live/clouds", liveService.HandleClouds)
		api.With(liveLimiter.Middleware).Get("/live/aurora", liveService.HandleAurora)
		api.With(liveLimiter.Middleware).Get("/live/wind", liveService.HandleWind)
		api.With(liveLimiter.Middleware).Get("/live/quakes", liveService.HandleQuakes)
		api.With(liveLimiter.Middleware).Get("/live/point-weather", liveService.HandlePointWeather)
		api.With(liveLimiter.Middleware).Get("/live/air-quality", liveService.HandleAirQuality)
		api.With(liveLimiter.Middleware).Get("/live/sor", liveService.HandleSOR)
		api.With(liveLimiter.Middleware).Get("/live/fuel-prices", liveService.HandleFuelPrices)
		api.With(liveLimiter.Middleware).Get("/live/transit", liveService.HandleTransit)
		api.With(liveLimiter.Middleware).Get("/live/transit/stops", liveService.HandleTransitStops)
		api.With(liveLimiter.Middleware).Get("/live/transit/departures", liveService.HandleTransitDepartures)
		api.With(liveLimiter.Middleware).Get("/live/transit/trip", liveService.HandleTransitTrip)
		api.With(liveLimiter.Middleware).Get("/live/transit/catalog", liveService.HandleTransitCatalog)

		// Lokalny serwis geokodowania i wyszukiwania adresów (100% offline, kompatybilny z Photon)
		api.With(geocodeLimiter.Middleware).Get("/geocode/api", osmService.HandleGeocodeSearch)
		api.With(geocodeLimiter.Middleware).Get("/geocode/api/", osmService.HandleGeocodeSearch)
		api.With(geocodeLimiter.Middleware).Get("/geocode/search", osmService.HandleGeocodeSearch)
		api.With(geocodeLimiter.Middleware).Get("/geocode/reverse", osmService.HandleGeocodeReverse)

		// Warstwy analityczne i chronione kafelki
		api.Get("/heatmap/tiles/{z}/{x}/{y}.png", featuresService.HandleGetHeatmapTile)
		api.Get("/heatmap/tiles/{z}/{x}/{y}.pbf", featuresService.HandleGetHeatmapVectorTile)
		api.Get("/heatmap/grid", featuresService.HandleGetHeatmapGrid)
		api.With(routeLimiter.Middleware).Post("/route/plan", routingService.HandlePlanRoute)
		api.With(routeLimiter.Middleware).Post("/route/briefing", liveService.HandleRouteBriefing)
		api.With(routeLimiter.Middleware).Post("/route/weather", liveService.HandleRouteWeather)
		api.With(geocodeLimiter.Middleware).Get("/public/share/{token}", shareService.HandleGetPublicShare)

		// Trasy chronione — wymagające aktywnej sesji (HttpOnly cookie + CSRF lub Authorization: Bearer)
		api.Group(func(protected chi.Router) {
			protected.Use(auth.RequireAuth(database.Pool))

			protected.Get("/fog/tiles/{z}/{x}/{y}.png", featuresService.HandleGetFogTile)
			protected.Get("/fog/tiles/{z}/{x}/{y}.pbf", featuresService.HandleGetFogVectorTile)
			protected.Get("/fog/stats", featuresService.HandleGetFogStats)

			// Profil i ustawienia konta
			protected.Get("/auth/me", authService.HandleMe)
			protected.Post("/auth/avatar", authService.HandleAvatar)
			protected.Delete("/auth/avatar", authService.HandleAvatar)
			protected.Post("/auth/logout", authService.HandleLogout)
			protected.With(authLimiter.Middleware).Post("/auth/password/change", authService.HandleChangePassword)
			protected.Post("/auth/2fa/setup", authService.Handle2FASetup)
			protected.Post("/auth/2fa/enable", authService.Handle2FAEnable)
			protected.With(authLimiter.Middleware).Post("/auth/2fa/disable", authService.Handle2FADisable)
			protected.Get("/auth/security-log", authService.HandleSecurityLog)
			protected.Get("/auth/sessions", authService.HandleListSessions)
			protected.Delete("/auth/sessions/{session_id}", authService.HandleRevokeSession)
			protected.Get("/auth/profiles", authService.HandleListProfiles)
			protected.Post("/auth/profiles", authService.HandleCreateProfile)
			protected.Delete("/auth/profiles/{profile_id}", authService.HandleDeleteProfile)
			protected.With(exportLimiter.Middleware).Get("/auth/account/export", authService.HandleExportAccount)
			protected.With(authLimiter.Middleware).Delete("/auth/account", authService.HandleDeleteAccount)
			protected.Get("/auth/settings", authService.HandleUpdateSettings)
			protected.Put("/auth/settings", authService.HandleUpdateSettings)
			protected.Post("/auth/settings", authService.HandleUpdateSettings)

			// Statystyki konta i zarządzanie presetami
			protected.Get("/stats", authService.HandleGetStats)
			protected.Post("/presets", authService.HandleSavePreset)
			protected.Delete("/presets/{preset_id}", authService.HandleDeletePreset)

			// Pamięć podręczna kafelków (wyłącznie POST, czyszczenie per użytkownik)
			protected.Post("/cache/clear", func(w http.ResponseWriter, r *http.Request) {
				if user := auth.UserFromContext(r.Context()); user != nil {
					invalidateAllUserCaches(user.UserID)
				}
				httpx.WriteJSON(w, http.StatusOK, map[string]string{"status": "cleared"})
			})

			// Ręczne wywołanie aktualizacji przyrostowych .osm.pbf oraz synchronizacji CANARD — wyłącznie dla administratora (RBAC)
			protected.With(auth.RequireAdmin()).Post("/osm/update/trigger", osmUpdater.HandleTriggerUpdate)
			protected.With(auth.RequireAdmin(), refreshLimiter.Middleware).Post("/canard/sync", canardService.HandleSync)
			protected.With(auth.RequireAdmin()).Post("/canard/import", canardService.HandleImport)

			// Punkty telemetryczne (epoki) — edycja manualna, batchowa, zaznaczanie ramką i playback
			protected.Get("/epoch/{epoch_id}", epochsService.HandleGetEpoch)
			protected.Put("/epoch/{epoch_id}", epochsService.HandleUpdateEpoch)
			protected.Delete("/epoch/{epoch_id}", epochsService.HandleDeleteEpoch)
			protected.Post("/epoch", epochsService.HandleCreateEpoch)
			protected.Delete("/epochs/day", epochsService.HandleDeleteEpochsDay)
			protected.Post("/epochs/delete-batch", epochsService.HandleDeleteEpochsBatch)
			protected.Post("/epochs/box-select", epochsService.HandleBoxSelectEpochs)
			protected.Post("/epochs/translate-batch", epochsService.HandleTranslateEpochsBatch)
			protected.Get("/playback-day", epochsService.HandlePlaybackDay)
			protected.Get("/trips", epochsService.HandleListTrips)
			protected.Get("/trips/summary", epochsService.HandleSummary)
			protected.Get("/stats/badges", badgesService.HandleBadges)
			protected.Delete("/trips", epochsService.HandleDeleteTrip)
			protected.With(telemetryLimiter.Middleware).Post("/v1/telemetry/ingest", epochsService.HandleMobileTelemetryIngest)

			// Eksport danych (używany w panelu Playback)
			protected.With(exportLimiter.Middleware).Get("/export-data", exportService.HandleExportData)

			// Import i parsowanie zadań w tle
			protected.With(uploadLimiter.Middleware).Post("/parser/upload", jobsManager.HandleUpload)
			protected.Get("/parser/jobs", jobsManager.HandleGetJobs)
			protected.Post("/parser/job/{job_id}/abort", jobsManager.HandleAbortJob)

			// Statystyki odkrycia (hierarchia 9 poziomów OSM)
			protected.Get("/discovery/overview", discoveryService.HandleOverview)
			protected.Get("/discovery/map-streets", discoveryService.HandleMapStreets)
			protected.Get("/discovery/units", discoveryService.HandleUnits)
			protected.Get("/discovery/search", discoveryService.HandleSearch)
			protected.With(exportLimiter.Middleware).Get("/discovery/export-segments", discoveryService.HandleExportVisitedSegments)
			protected.With(refreshLimiter.Middleware).Post("/discovery/refresh", discoveryService.HandleRefresh)

			// Ulubione miejsca i zapisane trasy użytkownika
			protected.Get("/refuels", refuelsService.HandleList)
			protected.Post("/refuels", refuelsService.HandleCreate)
			protected.Put("/refuels/{refuel_id}", refuelsService.HandleUpdate)
			protected.Delete("/refuels/{refuel_id}", refuelsService.HandleDelete)

			protected.Get("/saved/places", savedService.HandleListPlaces)
			protected.Post("/saved/places", savedService.HandleCreatePlace)
			protected.Delete("/saved/places/{place_id}", savedService.HandleDeletePlace)
			protected.Get("/saved/routes", savedService.HandleListRoutes)
			protected.Post("/saved/routes", savedService.HandleCreateRoute)
			protected.Delete("/saved/routes/{route_id}", savedService.HandleDeleteRoute)

			// Strefy prywatności i linki udostępniania (tylko do odczytu)
			protected.Get("/auth/privacy-zones", shareService.HandleListPrivacyZones)
			protected.Post("/auth/privacy-zones", shareService.HandleCreatePrivacyZone)
			protected.Delete("/auth/privacy-zones/{zone_id}", shareService.HandleDeletePrivacyZone)
			protected.Get("/share", shareService.HandleListShares)
			protected.Post("/share", shareService.HandleCreateShare)
			protected.Delete("/share/{share_id}", shareService.HandleRevokeShare)
		})
	})

	addr := fmt.Sprintf("0.0.0.0:%d", cfg.Port)
	srv := &http.Server{
		Addr:              addr,
		Handler:           r,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Minute,
		WriteTimeout:      30 * time.Minute,
		IdleTimeout:       120 * time.Second,
	}

	go func() {
		log.Printf("[NNAPER] Serwer API uruchomiony na http://%s\n", addr)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("[NNAPER FATAL] Błąd serwera HTTP: %v", err)
		}
	}()

	// Graceful shutdown: najpierw zatrzymujemy zadania tła i HTTP, na końcu zamykamy pulę DB
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit

	log.Println("[NNAPER] Zatrzymywanie serwera (graceful shutdown)...")
	cancel()

	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer shutdownCancel()

	if err := srv.Shutdown(shutdownCtx); err != nil {
		log.Printf("[NNAPER WARNING] Błąd zamykania serwera HTTP: %v\n", err)
	}

	jobsManager.Shutdown(10 * time.Second)
	osmUpdater.Wait(5 * time.Second)

	bgDone := make(chan struct{})
	go func() {
		bgWG.Wait()
		close(bgDone)
	}()
	select {
	case <-bgDone:
	case <-time.After(5 * time.Second):
		log.Println("[NNAPER WARNING] Timeout oczekiwania na zadania tła przed zamknięciem bazy.")
	}

	log.Println("[NNAPER] Serwer zatrzymany.")
}

// runCommand obsługuje polecenia administracyjne uruchamiane z linii poleceń serwera.
func runCommand(ctx context.Context, pool *pgxpool.Pool, args []string) error {
	const usage = "użycie: nnaper-server reset-password [--disable-2fa] <nazwa użytkownika lub e-mail>"
	if args[0] != "reset-password" {
		return fmt.Errorf("nieznane polecenie %q; %s", args[0], usage)
	}
	fs := flag.NewFlagSet("reset-password", flag.ContinueOnError)
	disable2FA := fs.Bool("disable-2fa", false, "wyłącz także 2FA")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return errors.New(usage)
	}
	username, password, err := auth.AdminResetPassword(ctx, pool, fs.Arg(0), *disable2FA)
	if err != nil {
		return fmt.Errorf("reset hasła: %w", err)
	}
	fmt.Printf("Hasło tymczasowe użytkownika %s: %s\nWszystkie sesje zostały wylogowane. Zmień hasło po zalogowaniu.\n", username, password)
	return nil
}

// memoryStats reports the Go heap in MiB: in use, kept by the runtime and already returned to the system.
func memoryStats() map[string]any {
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return map[string]any{
		"heap_in_use_mb":   m.HeapInuse >> 20,
		"heap_idle_mb":     (m.HeapIdle - m.HeapReleased) >> 20,
		"heap_released_mb": m.HeapReleased >> 20,
		"goroutines":       runtime.NumGoroutine(),
	}
}

func authorizeDiagnosticsRequest(r *http.Request, expectedToken string) bool {
	if expectedToken != "" {
		provided := strings.TrimSpace(r.Header.Get("X-Diagnostics-Token"))
		if provided == "" {
			authHdr := strings.TrimSpace(r.Header.Get("Authorization"))
			if len(authHdr) > 7 && strings.EqualFold(authHdr[:7], "Bearer ") {
				provided = strings.TrimSpace(authHdr[7:])
			}
		}
		if len(provided) == 0 || len(provided) != len(expectedToken) {
			return false
		}
		return subtle.ConstantTimeCompare([]byte(provided), []byte(expectedToken)) == 1
	}

	if strings.TrimSpace(r.Header.Get("X-Forwarded-For")) != "" {
		return false
	}
	ip := net.ParseIP(httpx.ClientIP(r))
	return ip != nil && ip.IsLoopback()
}
