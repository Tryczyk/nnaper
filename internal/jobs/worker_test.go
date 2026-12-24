package jobs

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"nnaper/internal/config"
	"nnaper/internal/parser"
	"nnaper/internal/testdb"
)

// Plik uszkodzony w połowie: zapisane paczki zostają, więc mapa i statystyki muszą się odświeżyć.
func TestInterruptedImportRefreshesData_DB(t *testing.T) {
	pool := testdb.Open(t)
	ctx := context.Background()
	var user, prof string
	if err := pool.QueryRow(ctx, `INSERT INTO users (username, password_hash) VALUES ($1, 'h') RETURNING user_id::text`, fmt.Sprintf("imp_%d", time.Now().UnixNano())).Scan(&user); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = pool.Exec(context.Background(), `DELETE FROM users WHERE user_id = $1::uuid`, user) })
	if err := pool.QueryRow(ctx, `INSERT INTO profiles (user_id, name) VALUES ($1::uuid, 'Auto') RETURNING profile_id::text`, user).Scan(&prof); err != nil {
		t.Fatal(err)
	}

	start := time.Date(2026, 5, 1, 10, 0, 0, 0, time.UTC)
	var gpx strings.Builder
	gpx.WriteString(`<gpx version="1.1"><trk><trkseg>`)
	for i := range 12000 {
		fmt.Fprintf(&gpx, `<trkpt lat="%.6f" lon="18.6"><time>%s</time></trkpt>`, 50+float64(i)*0.0001, start.Add(time.Duration(i)*time.Second).Format(time.RFC3339))
	}
	path := filepath.Join(t.TempDir(), "ride.gpx")
	if err := os.WriteFile(path, []byte(gpx.String()+`<trkpt lat="55" lon=`), 0o600); err != nil {
		t.Fatal(err)
	}

	changed := 0
	m := NewManager(pool, &config.Config{UploadDir: t.TempDir(), HistoryFile: filepath.Join(t.TempDir(), "h.json")}, nil, func(string) { changed++ })
	defer m.Shutdown(5 * time.Second)
	const jobID = "11111111-1111-4111-8111-111111111111"
	m.jobs[jobID] = &JobRecord{JobID: jobID, UserID: user, ProfileID: prof, Status: "queued"}
	m.wg.Add(1)
	m.runBackgroundJob(jobID, path, "ride.gpx", user, prof, "Auto", false, parser.NMEAFilterOptions{}, 1)

	var saved, cached int64
	var fresh bool
	if err := pool.QueryRow(ctx, `SELECT (SELECT COUNT(*) FROM epochs WHERE profile_id = $1::uuid), epochs_count, stats_updated_at IS NOT NULL FROM profiles WHERE profile_id = $1::uuid`, prof).Scan(&saved, &cached, &fresh); err != nil {
		t.Fatal(err)
	}
	job := m.jobs[jobID]
	if saved == 0 || cached != saved || !fresh || changed != 1 {
		t.Fatalf("saved=%d cached=%d fresh=%t changed=%d", saved, cached, fresh, changed)
	}
	if job.Status != "error" || job.Epochs != saved || !strings.Contains(job.Message, fmt.Sprint(saved)) {
		t.Fatalf("job: %+v", job)
	}
	if h := m.historyData[user]; len(h) != 0 {
		t.Fatalf("an interrupted file must not count as imported: %v", h)
	}
}
