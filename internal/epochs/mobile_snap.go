package epochs

import (
	"context"
	"errors"
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"nnaper/internal/parser"
)

const (
	mobileSnapInterval = time.Minute
	// Przejazd dopasowujemy w całości: dopiero po chwili bez nowych paczek, a bardzo długi co pół godziny.
	mobileSnapQuiet   = "2 minutes"
	mobileSnapMaxWait = "30 minutes"
	mobileSnapPage    = 2000
	// SnapBatch dzieli ślad na odcinki przy przerwie powyżej 15 s, więc tyle wystarczy na połączenie z sąsiednią paczką.
	mobileSnapContext = 15 * time.Second
	osrmMatchChunk    = 100
)

// enqueueMobileSnap records the time range of a batch that still has to be matched to roads.
func enqueueMobileSnap(ctx context.Context, tx pgx.Tx, profileID string, points []validatedMobilePoint) error {
	minTS, maxTS := points[0].ts, points[0].ts
	for _, p := range points[1:] {
		if p.ts.Before(minTS) {
			minTS = p.ts
		}
		if p.ts.After(maxTS) {
			maxTS = p.ts
		}
	}
	_, err := tx.Exec(ctx, `INSERT INTO mobile_snap_queue (profile_id, min_ts, max_ts) VALUES ($1::uuid, $2, $3)`, profileID, minTS, maxTS)
	return err
}

// StartMobileSnap matches rides recorded by the phone to roads in the background, like imported files.
// Raw positions stay in epochs.geom. While OSRM is down the rides wait in the queue.
func (s *Service) StartMobileSnap(ctx context.Context, wg *sync.WaitGroup, osrmURL string, concurrency int) {
	osrm := parser.NewOSRMClient(osrmURL, concurrency)
	wg.Add(1)
	go func() {
		defer wg.Done()
		ticker := time.NewTicker(mobileSnapInterval)
		defer ticker.Stop()
		for {
			if err := s.snapPendingRides(ctx, osrm, concurrency); err != nil && ctx.Err() == nil {
				log.Printf("[NNAPER SNAP WARNING] Dopasowanie przejazdów z telefonu: %v", err)
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
}

type pendingRide struct {
	profileID, userID string
	queueIDs          []int64
	minTS, maxTS      time.Time
}

func (s *Service) snapPendingRides(ctx context.Context, osrm *parser.OSRMClient, concurrency int) error {
	rows, err := s.pool.Query(ctx, `
		SELECT q.profile_id::text, COALESCE(p.user_id::text, ''), array_agg(q.queue_id), MIN(q.min_ts), MAX(q.max_ts)
		FROM mobile_snap_queue q
		JOIN profiles p ON p.profile_id = q.profile_id
		GROUP BY q.profile_id, p.user_id
		HAVING MAX(q.created_at) < CURRENT_TIMESTAMP - $1::interval
		    OR MIN(q.created_at) < CURRENT_TIMESTAMP - $2::interval
	`, mobileSnapQuiet, mobileSnapMaxWait)
	if err != nil {
		return err
	}
	rides, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (pendingRide, error) {
		var r pendingRide
		err := row.Scan(&r.profileID, &r.userID, &r.queueIDs, &r.minTS, &r.maxTS)
		return r, err
	})
	if err != nil {
		return err
	}
	var errs []error
	for _, ride := range rides {
		if err := s.snapRide(ctx, osrm, concurrency, ride); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			// Błąd jednego profilu nie zatrzymuje pozostałych.
			errs = append(errs, fmt.Errorf("profil %s: %w", ride.profileID, err))
		}
	}
	return errors.Join(errs...)
}

type snapPoint struct {
	epoch            *parser.Epoch
	canSnap, canLine bool // nie nadpisujemy punktów już dopasowanych
}

func (s *Service) snapRide(ctx context.Context, osrm *parser.OSRMClient, concurrency int, ride pendingRide) error {
	from, to := ride.minTS.Add(-mobileSnapContext), ride.maxTS.Add(mobileSnapContext)
	changed := false
	for {
		page, err := s.loadSnapPage(ctx, ride.profileID, from, to)
		if err != nil {
			return err
		}
		if len(page) > 1 {
			// SnapBatch po cichu zostawia surowe punkty, gdy OSRM nie działa, a wtedy przejazd ma poczekać.
			if _, err := osrm.Nearest(ctx, page[0].epoch.Lon, page[0].epoch.Lat); err != nil {
				return fmt.Errorf("OSRM niedostępny: %w", err)
			}
			batch := make([]*parser.Epoch, len(page))
			for i, p := range page {
				batch[i] = p.epoch
			}
			osrm.SnapBatch(ctx, batch, osrmMatchChunk, concurrency, nil)
			if ctx.Err() != nil {
				return ctx.Err()
			}
			n, err := s.saveSnapPage(ctx, page)
			if err != nil {
				return err
			}
			changed = changed || n > 0
		}
		if len(page) < mobileSnapPage {
			break
		}
		// Ostatni punkt zaczyna następną stronę, żeby nie zgubić odcinka między nimi.
		from = *page[len(page)-1].epoch.Timestamp
	}
	if _, err := s.pool.Exec(ctx, `DELETE FROM mobile_snap_queue WHERE queue_id = ANY($1::bigint[])`, ride.queueIDs); err != nil {
		return err
	}
	if changed && ride.userID != "" {
		s.invalidateCaches(ride.userID)
	}
	return nil
}

// loadSnapPage reads only points sent by the phone: they keep the default satellites = '[]',
// while imported points have NULL or a list and were matched (or deliberately not) during import.
func (s *Service) loadSnapPage(ctx context.Context, profileID string, from, to time.Time) ([]snapPoint, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT epoch_id::text, timestamp, ST_X(geom), ST_Y(geom), COALESCE(speed_kmh, 0)::double precision,
		       ST_Equals(geom_snapped, geom), geom_line IS NULL
		FROM epochs
		WHERE profile_id = $1::uuid AND timestamp BETWEEN $2 AND $3
		  AND satellites = '[]'::jsonb AND geom_snapped IS NOT NULL
		ORDER BY timestamp
		LIMIT $4
	`, profileID, from, to, mobileSnapPage)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (snapPoint, error) {
		var ts time.Time
		p := snapPoint{epoch: &parser.Epoch{ProfileID: profileID}}
		err := row.Scan(&p.epoch.ID, &ts, &p.epoch.Lon, &p.epoch.Lat, &p.epoch.SpeedKmh, &p.canSnap, &p.canLine)
		p.epoch.Timestamp = &ts
		p.epoch.GeomWKT = parser.Point{Lon: p.epoch.Lon, Lat: p.epoch.Lat}.WKT()
		return p, err
	})
}

func (s *Service) saveSnapPage(ctx context.Context, page []snapPoint) (int64, error) {
	var ids, snapped, lines []string
	for _, p := range page {
		var pt, line string
		if p.canSnap && p.epoch.GeomSnapped != p.epoch.GeomWKT {
			pt = p.epoch.GeomSnapped
		}
		if p.canLine {
			line = p.epoch.GeomLine
		}
		if pt != "" || line != "" {
			ids, snapped, lines = append(ids, p.epoch.ID), append(snapped, pt), append(lines, line)
		}
	}
	if len(ids) == 0 {
		return 0, nil
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)
	// Wyzwalacz mgły dopisuje wtedy zmieniony odcinek zamiast budować całą mapę od nowa (migracja 00019).
	if _, err := tx.Exec(ctx, `SET LOCAL nnaper.snap_update = 'on'`); err != nil {
		return 0, err
	}
	// Warunek pomija punkty przesunięte ręcznie w trakcie dopasowywania.
	tag, err := tx.Exec(ctx, `
		UPDATE epochs e
		SET geom_snapped = COALESCE(ST_GeomFromEWKT(NULLIF(n.pt, '')), e.geom_snapped),
		    geom_line = COALESCE(e.geom_line, ST_GeomFromEWKT(NULLIF(n.line, '')))
		FROM unnest($1::uuid[], $2::text[], $3::text[]) AS n(id, pt, line)
		WHERE e.epoch_id = n.id AND (n.pt = '' OR (ST_Equals(e.geom_snapped, e.geom) AND ST_DWithin(e.geom, ST_GeomFromEWKT(NULLIF(n.pt, '')), 0.002)))
	`, ids, snapped, lines)
	if err != nil {
		return 0, err
	}
	if tag.RowsAffected() > 0 {
		if _, err := tx.Exec(ctx, `UPDATE profiles SET stats_updated_at = NULL WHERE profile_id = $1::uuid`, page[0].epoch.ProfileID); err != nil {
			return 0, err
		}
	}
	return tag.RowsAffected(), tx.Commit(ctx)
}
