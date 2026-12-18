package osm

import (
	"context"
	"errors"
	"fmt"
	"log"
	"math"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"nnaper/internal/config"
	"nnaper/internal/httpx"
)

// UpdateStatus reprezentuje aktualny stan i metadane harmonogramu aktualizacji PBF.
type UpdateStatus struct {
	FileName             string     `json:"file_name"`
	FileSize             int64      `json:"file_size"`
	FileModTime          *time.Time `json:"file_mod_time,omitempty"`
	LastSuccessfulUpdate *time.Time `json:"last_successful_update"`
	LastAttemptAt        *time.Time `json:"last_attempt_at"`
	LastStatus           string     `json:"last_status"` // IDLE, RUNNING, SUCCESS, FAILED
	LastError            *string    `json:"last_error"`
	ConsecutiveFailures  int        `json:"consecutive_failures"`
	IsUpdating           bool       `json:"is_updating"`
	AutoUpdateEnabled    bool       `json:"auto_update_enabled"`
	PreferredHour        int        `json:"preferred_hour"`
	RetryIntervalMin     int        `json:"retry_interval_minutes"`
	UpdaterTool          string     `json:"updater_tool"`
	NextCheckReason      string     `json:"next_check_reason,omitempty"`
}

// Updater zarządza pobieraniem przyrostowych zmian do pliku .osm.pbf
// oraz realizuje harmonogram typu anacron (okno nocne + nadrabianie zaległości przy starcie/awarii).
type Updater struct {
	pool         *pgxpool.Pool
	cfg          *config.Config
	pbfPath      string
	tool         string
	onIndexed    func()
	lifecycleCtx context.Context
	mu           sync.Mutex
	isUpdating   bool
	wg           sync.WaitGroup
}

// NewUpdater tworzy instancję menedżera aktualizacji PBF.
func NewUpdater(pool *pgxpool.Pool, cfg *config.Config, onIndexed ...func()) *Updater {
	var hook func()
	if len(onIndexed) > 0 {
		hook = onIndexed[0]
	}
	return &Updater{
		pool:         pool,
		cfg:          cfg,
		pbfPath:      cfg.OSMPBFPath,
		tool:         DetectTool(),
		onIndexed:    hook,
		lifecycleCtx: context.Background(),
	}
}

// DetectTool sprawdza dostępne w systemie narzędzia do nakładania diffów OSM.
func DetectTool() string {
	if p, err := exec.LookPath("osmupdate"); err == nil && p != "" {
		return "osmupdate"
	}
	if p, err := exec.LookPath("pyosmium-up-to-date"); err == nil && p != "" {
		return "pyosmium-up-to-date"
	}
	return "none"
}

// GetStatus zwraca bieżący stan pliku i harmonogramu aktualizacji.
func (u *Updater) GetStatus(ctx context.Context) (UpdateStatus, error) {
	fileName := filepath.Base(u.pbfPath)
	var fileSize int64
	var modTime *time.Time

	if fi, err := os.Stat(u.pbfPath); err == nil {
		fileSize = fi.Size()
		mt := fi.ModTime()
		modTime = &mt
	}

	st := UpdateStatus{
		FileName:            fileName,
		FileSize:            fileSize,
		FileModTime:         modTime,
		LastStatus:          "IDLE",
		AutoUpdateEnabled:   u.cfg.OSMAutoUpdate,
		PreferredHour:       u.cfg.OSMPreferredHour,
		RetryIntervalMin:    u.cfg.OSMRetryIntervalMin,
		UpdaterTool:         u.tool,
		ConsecutiveFailures: 0,
	}

	u.mu.Lock()
	st.IsUpdating = u.isUpdating
	u.mu.Unlock()

	var lastSuccess, lastAttempt *time.Time
	var lastStatus string
	var lastError *string
	var failures int

	err := u.pool.QueryRow(ctx, `
		SELECT last_successful_update, last_attempt_at, last_status, last_error, consecutive_failures
		FROM osm_update_schedule
		WHERE file_name = $1
	`, fileName).Scan(&lastSuccess, &lastAttempt, &lastStatus, &lastError, &failures)

	if err != nil {
		if !errors.Is(err, pgx.ErrNoRows) {
			return st, fmt.Errorf("odczyt osm_update_schedule: %w", err)
		}
	} else {
		st.LastSuccessfulUpdate = lastSuccess
		st.LastAttemptAt = lastAttempt
		st.LastStatus = lastStatus
		st.LastError = lastError
		st.ConsecutiveFailures = failures
	}

	should, reason := ShouldRun(time.Now(), st)
	if should {
		st.NextCheckReason = "Kwalifikuje się do aktualizacji: " + reason
	} else {
		st.NextCheckReason = reason
	}

	return st, nil
}

// CalculateBackoff wylicza interwał oczekiwania po kolejnych błędach (exponential backoff).
func CalculateBackoff(failures int, baseMinutes int) time.Duration {
	if baseMinutes <= 0 {
		baseMinutes = 15
	}
	if failures <= 1 {
		return time.Duration(baseMinutes) * time.Minute
	}
	exp := failures - 1
	if exp > 10 {
		exp = 10
	}
	multiplier := math.Pow(2, float64(exp))
	const maxMinutes = 120.0
	minutes := math.Min(float64(baseMinutes)*multiplier, maxMinutes)
	return time.Duration(minutes) * time.Minute
}

// ShouldRun podejmuje deterministyczną decyzję, czy w danej chwili należy wykonać aktualizację.
func ShouldRun(now time.Time, st UpdateStatus) (bool, string) {
	if st.IsUpdating {
		return false, "Aktualizacja jest już w toku"
	}
	if !st.AutoUpdateEnabled {
		return false, "Automatyczne aktualizacje są wyłączone w konfiguracji"
	}

	if st.LastSuccessfulUpdate == nil {
		if st.LastStatus == "FAILED" && st.LastAttemptAt != nil {
			backoff := CalculateBackoff(st.ConsecutiveFailures, st.RetryIntervalMin)
			if now.Sub(*st.LastAttemptAt) < backoff {
				return false, fmt.Sprintf("Oczekiwanie po błędzie (retry za %v)", (backoff - now.Sub(*st.LastAttemptAt)).Round(time.Second))
			}
		}
		return true, "Brak wcześniejszej aktualizacji (wymagany catch-up)"
	}

	timeSinceLastSuccess := now.Sub(*st.LastSuccessfulUpdate)
	if timeSinceLastSuccess >= 24*time.Hour {
		if st.LastStatus == "FAILED" && st.LastAttemptAt != nil {
			backoff := CalculateBackoff(st.ConsecutiveFailures, st.RetryIntervalMin)
			if now.Sub(*st.LastAttemptAt) < backoff {
				return false, fmt.Sprintf("Oczekiwanie po błędzie catch-up (retry za %v)", (backoff - now.Sub(*st.LastAttemptAt)).Round(time.Second))
			}
		}
		return true, fmt.Sprintf("Nadrabianie zaległej aktualizacji (od ostatniej minęło %.1f godz.)", timeSinceLastSuccess.Hours())
	}

	lastLocal := st.LastSuccessfulUpdate.In(now.Location())
	if now.Hour() == st.PreferredHour {
		y1, m1, d1 := lastLocal.Date()
		y2, m2, d2 := now.Date()
		if y1 == y2 && m1 == m2 && d1 == d2 {
			return false, "Dzisiejsza aktualizacja nocna została już pomyślnie zrealizowana"
		}
		if st.LastStatus == "FAILED" && st.LastAttemptAt != nil {
			backoff := CalculateBackoff(st.ConsecutiveFailures, st.RetryIntervalMin)
			if now.Sub(*st.LastAttemptAt) < backoff {
				return false, fmt.Sprintf("Oczekiwanie na ponowienie w oknie nocnym (retry za %v)", (backoff - now.Sub(*st.LastAttemptAt)).Round(time.Second))
			}
		}
		return true, fmt.Sprintf("Okno nocne (godzina %02d:00)", st.PreferredHour)
	}

	return false, fmt.Sprintf("Plik aktualny. Następne okno nocne o %02d:00 (ostatnia udana: %s)",
		st.PreferredHour, lastLocal.Format("2006-01-02 15:04"))
}

// ExecuteUpdate wykonuje pobranie różnic OSM, aplikuje je do pliku PBF i reindeksuje PostGIS.
func (u *Updater) ExecuteUpdate(ctx context.Context, force bool) error {
	u.mu.Lock()
	if u.isUpdating {
		u.mu.Unlock()
		return fmt.Errorf("inna aktualizacja jest już w toku")
	}
	u.isUpdating = true
	u.mu.Unlock()

	return u.runUpdateHeld(ctx, force)
}

func (u *Updater) runUpdateHeld(ctx context.Context, _ bool) error {
	defer func() {
		u.mu.Lock()
		u.isUpdating = false
		u.mu.Unlock()
	}()

	fileName := filepath.Base(u.pbfPath)
	log.Printf("[OSM UPDATER] Rozpoczynanie procesu aktualizacji przyrostowej dla %s...", fileName)

	_ = u.recordStatus(ctx, fileName, "RUNNING", nil)

	if _, err := os.Stat(u.pbfPath); err != nil {
		errStr := "plik bazowy PBF nie istnieje"
		_ = u.recordStatus(ctx, fileName, "FAILED", &errStr)
		return fmt.Errorf("%s (%s): %w", errStr, u.pbfPath, err)
	}

	tool := u.tool
	if tool == "none" {
		errStr := "brak narzędzia aktualizującego w PATH (wymagane osmupdate lub pyosmium-up-to-date)"
		_ = u.recordStatus(ctx, fileName, "FAILED", &errStr)
		return fmt.Errorf("%s", errStr)
	}

	updateBaseURL := strings.TrimSpace(u.cfg.OSMUpdateBaseURL)
	if updateBaseURL == "" {
		errStr := "brak skonfigurowanego OSM_UPDATE_BASE_URL"
		_ = u.recordStatus(ctx, fileName, "FAILED", &errStr)
		return fmt.Errorf("%s", errStr)
	}

	tmpPath := u.pbfPath + ".tmp"
	_ = os.Remove(tmpPath)

	var cmd *exec.Cmd
	if tool == "osmupdate" {
		args := []string{
			u.pbfPath,
			tmpPath,
			"--base-url=" + updateBaseURL,
			"--day",
			"--keep-tempfiles=0",
			"-v",
		}
		cmd = exec.CommandContext(ctx, "osmupdate", args...)
	} else {
		args := []string{"--server", updateBaseURL, "-o", tmpPath, u.pbfPath}
		cmd = exec.CommandContext(ctx, "pyosmium-up-to-date", args...)
	}

	output, err := cmd.CombinedOutput()
	outputStr := string(output)
	log.Printf("[OSM UPDATER] Wynik wykonania %s:\n%s", tool, outputStr)

	if err != nil {
		// Zapisujemy zwięzły komunikat (bez pełnego stderr CLI w publicznym statusie)
		errStr := fmt.Sprintf("aktualizacja %s zakończona błędem (%v)", tool, err)
		_ = u.recordStatus(ctx, fileName, "FAILED", &errStr)
		_ = os.Remove(tmpPath)
		return fmt.Errorf("%s", errStr)
	}

	lowerOut := strings.ToLower(outputStr)
	if strings.Contains(lowerOut, "already up to date") || strings.Contains(lowerOut, "up to date") {
		log.Printf("[OSM UPDATER] Plik %s jest już w najnowszej wersji.", fileName)
		_ = os.Remove(tmpPath)
		_ = u.recordStatus(ctx, fileName, "SUCCESS", nil)
		return nil
	}

	fi, statErr := os.Stat(tmpPath)
	if statErr != nil {
		if strings.Contains(lowerOut, "completed") || strings.Contains(lowerOut, "no new") {
			_ = u.recordStatus(ctx, fileName, "SUCCESS", nil)
			return nil
		}
		errStr := "plik wyjściowy aktualizacji nie powstał"
		_ = u.recordStatus(ctx, fileName, "FAILED", &errStr)
		return fmt.Errorf("%s", errStr)
	}
	if fi.Size() < 100*1024 {
		errStr := "plik wyjściowy aktualizacji jest zbyt mały (<100KB)"
		_ = u.recordStatus(ctx, fileName, "FAILED", &errStr)
		_ = os.Remove(tmpPath)
		return fmt.Errorf("%s", errStr)
	}

	backupPath := u.pbfPath + ".bak"
	_ = os.Remove(backupPath)
	if err := os.Rename(u.pbfPath, backupPath); err != nil {
		_ = os.Remove(tmpPath)
		errStr := "nie udało się utworzyć kopii zapasowej pliku PBF"
		_ = u.recordStatus(ctx, fileName, "FAILED", &errStr)
		return fmt.Errorf("%s: %w", errStr, err)
	}

	if err := os.Rename(tmpPath, u.pbfPath); err != nil {
		if rbErr := os.Rename(backupPath, u.pbfPath); rbErr != nil {
			log.Printf("[OSM UPDATER CRITICAL] Rollback pliku PBF nie powiódł się: %v", rbErr)
		}
		errStr := "nie udało się podmienić pliku PBF"
		_ = u.recordStatus(ctx, fileName, "FAILED", &errStr)
		return fmt.Errorf("%s: %w", errStr, err)
	}
	_ = os.Remove(backupPath)

	log.Printf("[OSM UPDATER] Pomyślnie zaktualizowano plik %s (nowy rozmiar: %.1f MB). Rozpoczynanie reindeksacji...",
		fileName, float64(fi.Size())/(1024*1024))

	reindexCtx, cancel := context.WithTimeout(ctx, 30*time.Minute)
	defer cancel()
	if err := EnsureIndexed(reindexCtx, u.pool, u.pbfPath, u.onIndexed); err != nil {
		errStr := "zaktualizowano PBF, ale reindeksacja PostGIS nie powiodła się"
		log.Printf("[OSM UPDATER WARNING] %s: %v", errStr, err)
		_ = u.recordStatus(ctx, fileName, "FAILED", &errStr)
		return fmt.Errorf("%s: %w", errStr, err)
	}

	log.Printf("[OSM UPDATER] Reindeksacja PostGIS zakończona sukcesem.")
	_ = u.recordStatus(ctx, fileName, "SUCCESS", nil)
	return nil
}

func (u *Updater) recordStatus(ctx context.Context, fileName, status string, lastErr *string) error {
	now := time.Now().UTC()
	query := `
		INSERT INTO osm_update_schedule (file_name, last_successful_update, last_attempt_at, last_status, last_error, consecutive_failures, updated_at)
		VALUES (
			$1,
			CASE WHEN $3::text = 'SUCCESS' THEN $2 ELSE NULL END,
			$2,
			$3::varchar(32),
			$4,
			CASE WHEN $3::text = 'FAILED' THEN 1 ELSE 0 END,
			$2
		)
		ON CONFLICT (file_name) DO UPDATE SET
			last_attempt_at = EXCLUDED.last_attempt_at,
			last_status = EXCLUDED.last_status,
			last_error = EXCLUDED.last_error,
			consecutive_failures = CASE
				WHEN EXCLUDED.last_status = 'SUCCESS' THEN 0
				WHEN EXCLUDED.last_status = 'FAILED' THEN osm_update_schedule.consecutive_failures + 1
				ELSE osm_update_schedule.consecutive_failures
			END,
			last_successful_update = CASE
				WHEN EXCLUDED.last_status = 'SUCCESS' THEN EXCLUDED.last_attempt_at
				ELSE osm_update_schedule.last_successful_update
			END,
			updated_at = EXCLUDED.updated_at
	`
	_, err := u.pool.Exec(ctx, query, fileName, now, status, lastErr)
	return err
}

// StartScheduler uruchamia w tle pętlę anacron sprawdzającą i wywołującą aktualizacje.
func (u *Updater) StartScheduler(ctx context.Context) {
	u.mu.Lock()
	u.lifecycleCtx = ctx
	u.mu.Unlock()

	if u.cfg == nil || !u.cfg.OSMAutoUpdate {
		log.Println("[OSM UPDATER] Automatyczne aktualizacje PBF są wyłączone (OSM_AUTO_UPDATE=false).")
		return
	}
	if u.tool == "none" {
		log.Println("[OSM UPDATER] Pomijanie automatycznego harmonogramu PBF (brak osmupdate/pyosmium-up-to-date w PATH).")
		return
	}

	u.wg.Add(1)
	go func() {
		defer u.wg.Done()
		log.Printf("[OSM UPDATER] Harmonogram uruchomiony (okno nocne: %02d:00, retry: %d min, auto: %t, tool: %s).",
			u.cfg.OSMPreferredHour, u.cfg.OSMRetryIntervalMin, u.cfg.OSMAutoUpdate, u.tool)

		select {
		case <-ctx.Done():
			return
		case <-time.After(10 * time.Second):
			u.checkAndRun(ctx)
		}

		ticker := time.NewTicker(2 * time.Minute)
		defer ticker.Stop()

		for {
			select {
			case <-ctx.Done():
				log.Println("[OSM UPDATER] Zatrzymano harmonogram aktualizacji.")
				return
			case <-ticker.C:
				u.checkAndRun(ctx)
			}
		}
	}()
}

// Wait czeka na zakończenie pętli harmonogramu oraz ewentualnych aktualizacji w tle.
func (u *Updater) Wait(timeout time.Duration) {
	done := make(chan struct{})
	go func() {
		u.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(timeout):
		log.Printf("[OSM UPDATER] Timeout (%v) oczekiwania na zakończenie zadań aktualizacji.", timeout)
	}
}

func (u *Updater) checkAndRun(ctx context.Context) {
	st, err := u.GetStatus(ctx)
	if err != nil {
		log.Printf("[OSM UPDATER WARNING] Pominięto sprawdzenie harmonogramu (błąd DB): %v", err)
		return
	}

	should, reason := ShouldRun(time.Now(), st)
	if !should {
		return
	}

	log.Printf("[OSM UPDATER] Wyzwalanie automatycznej aktualizacji PBF: %s", reason)
	if err := u.ExecuteUpdate(ctx, false); err != nil {
		log.Printf("[OSM UPDATER ERROR] Aktualizacja zakończona niepowodzeniem: %v", err)
	}
}

// HandleGetStatus zwraca aktualny status PBF i harmonogramu.
func (u *Updater) HandleGetStatus(w http.ResponseWriter, r *http.Request) {
	st, err := u.GetStatus(r.Context())
	if err != nil {
		log.Printf("[OSM UPDATER] Błąd pobierania statusu: %v", err)
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd pobierania statusu aktualizacji")
		return
	}
	httpx.WriteJSON(w, http.StatusOK, st)
}

// HandleTriggerUpdate uruchamia ręczną aktualizację PBF (wymaga middleware RequireAdmin).
func (u *Updater) HandleTriggerUpdate(w http.ResponseWriter, r *http.Request) {
	u.mu.Lock()
	if u.isUpdating {
		u.mu.Unlock()
		httpx.WriteJSON(w, http.StatusConflict, map[string]string{
			"status": "conflict",
			"detail": "Aktualizacja jest już w toku",
		})
		return
	}
	u.isUpdating = true
	baseCtx := u.lifecycleCtx
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	u.wg.Add(1)
	u.mu.Unlock()

	go func() {
		defer u.wg.Done()
		updateCtx, cancel := context.WithTimeout(baseCtx, 45*time.Minute)
		defer cancel()
		if err := u.runUpdateHeld(updateCtx, true); err != nil {
			log.Printf("[OSM UPDATER ERROR] Ręczna aktualizacja zakończona błędem: %v", err)
		}
	}()

	httpx.WriteJSON(w, http.StatusAccepted, map[string]string{
		"status":  "accepted",
		"message": "Rozpoczęto proces aktualizacji pliku PBF w tle",
	})
}
