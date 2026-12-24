package osm

import (
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// turnRestriction says that a car arriving at viaNode by fromWay must not (or, with onlyTurn, must) leave by toWay.
type turnRestriction struct {
	fromWay, viaNode, toWay int64
	onlyTurn                bool
}

// parseTurnRestriction extracts car restrictions with a single via node. Restrictions with a via way and
// time-dependent ones (restriction:conditional) are not supported by the local graph and are skipped.
func parseTurnRestriction(r RelationData) []turnRestriction {
	if r.Tags["type"] != "restriction" {
		return nil
	}
	value := r.Tags["restriction"]
	for _, key := range []string{"restriction:motor_vehicle", "restriction:motorcar"} {
		if v := r.Tags[key]; v != "" {
			value = v
		}
	}
	onlyTurn := strings.HasPrefix(value, "only_")
	if !onlyTurn && !strings.HasPrefix(value, "no_") {
		return nil
	}
	for _, mode := range strings.Split(r.Tags["except"], ";") {
		switch strings.TrimSpace(mode) {
		case "motorcar", "motor_vehicle", "vehicle":
			return nil
		}
	}

	var from, to, via []int64
	for _, m := range r.Members {
		switch {
		case m.Role == "from" && m.Type == 1:
			from = append(from, m.ID)
		case m.Role == "to" && m.Type == 1:
			to = append(to, m.ID)
		case m.Role == "via" && m.Type == 0:
			via = append(via, m.ID)
		case m.Role == "via":
			return nil
		}
	}
	if len(via) != 1 {
		return nil
	}
	out := make([]turnRestriction, 0, len(from)*len(to))
	for _, f := range from {
		for _, t := range to {
			out = append(out, turnRestriction{fromWay: f, viaNode: via[0], toWay: t, onlyTurn: onlyTurn})
		}
	}
	return out
}

func replaceTurnRestrictions(ctx context.Context, tx pgx.Tx, list []turnRestriction) error {
	if _, err := tx.Exec(ctx, `TRUNCATE TABLE osm_turn_restrictions`); err != nil {
		return fmt.Errorf("czyszczenie osm_turn_restrictions: %w", err)
	}
	seen := make(map[turnRestriction]struct{}, len(list))
	rows := make([][]any, 0, len(list))
	for _, t := range list {
		if _, dup := seen[t]; dup {
			continue
		}
		seen[t] = struct{}{}
		rows = append(rows, []any{t.fromWay, t.viaNode, t.toWay, t.onlyTurn})
	}
	if _, err := tx.CopyFrom(ctx, pgx.Identifier{"osm_turn_restrictions"},
		[]string{"from_way", "via_node", "to_way", "only_turn"}, pgx.CopyFromRows(rows)); err != nil {
		return fmt.Errorf("zapis osm_turn_restrictions: %w", err)
	}
	return nil
}

// EnsureTurnRestrictionsBackfilled fills osm_turn_restrictions once for databases indexed before
// migration 00017, without re-importing the whole PBF.
func EnsureTurnRestrictionsBackfilled(ctx context.Context, pool *pgxpool.Pool, pbfPath string) error {
	if _, err := os.Stat(pbfPath); err != nil {
		return nil
	}
	fileName := filepath.Base(pbfPath)
	var done bool
	if err := pool.QueryRow(ctx, `SELECT turns_backfilled FROM osm_import_meta WHERE file_name = $1`, fileName).Scan(&done); err != nil {
		return fmt.Errorf("sprawdzanie turns_backfilled: %w", err)
	}
	if done {
		return nil
	}

	start := time.Now()
	var list []turnRestriction
	if err := ReadPBF(pbfPath, Callbacks{OnRelation: func(r RelationData) {
		list = append(list, parseTurnRestriction(r)...)
	}}); err != nil {
		return fmt.Errorf("odczyt zakazów skrętu z PBF: %w", err)
	}
	if err := runInTx(ctx, pool, func(ctx context.Context, tx pgx.Tx) error {
		if err := replaceTurnRestrictions(ctx, tx, list); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE osm_import_meta SET turns_backfilled = TRUE WHERE file_name = $1`, fileName)
		return err
	}); err != nil {
		return err
	}
	log.Printf("[OSM INDEXER] Wczytano %d zakazów/nakazów skrętu z %s w %v.", len(list), fileName, time.Since(start).Round(time.Millisecond))
	return nil
}
