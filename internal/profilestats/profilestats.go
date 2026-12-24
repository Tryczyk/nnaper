// Package profilestats keeps the cached statistics stored in the profiles table.
package profilestats

import (
	"context"

	"github.com/jackc/pgx/v5/pgxpool"
)

// DistanceSQL sums the driven kilometres of the rows in "filtered" (profile_id, timestamp, pt, geom_line).
// geom_line leads from a point to the next one, so where it is missing the straight step to the next point
// counts instead. Rides without road matching therefore add up with matched ones.
const DistanceSQL = `
			SELECT COALESCE(round((sum(CASE
				WHEN geom_line IS NOT NULL THEN ST_Length(geom_line::geography)
				WHEN step_m < 2000 THEN step_m
			END) / 1000.0)::numeric, 2), 0) AS km
			FROM (
				SELECT geom_line, ST_Distance(pt::geography, (LEAD(pt) OVER (
					PARTITION BY profile_id, (timestamp AT TIME ZONE nnaper_tz())::date ORDER BY timestamp
				))::geography) AS step_m
				FROM filtered
			) steps
		`

// Refresh recalculates and stores all cached statistics of one profile.
func Refresh(ctx context.Context, pool *pgxpool.Pool, profileID string) error {
	_, err := pool.Exec(ctx, `
		WITH filtered AS (
			SELECT
				e.profile_id,
				e.timestamp,
				e.geom AS pt_raw,
				COALESCE(e.geom_snapped, e.geom) AS pt,
				e.geom_snapped,
				e.geom_line,
				COALESCE(e.speed_kmh, 0) AS speed_kmh
			FROM epochs e
			WHERE e.profile_id = $1::uuid
		),
		distance AS (`+DistanceSQL+`),
		unique_cells AS (
			SELECT DISTINCT
				floor(ST_X(ST_Transform(geom_snapped, 3857)) / 25.0)::bigint AS cx,
				floor(ST_Y(ST_Transform(geom_snapped, 3857)) / 25.0)::bigint AS cy,
				cos(radians(ST_Y(geom_snapped))) AS lat_cos
			FROM filtered
			WHERE geom_snapped IS NOT NULL
			  AND ST_Y(geom_snapped) BETWEEN -85.0 AND 85.0
		),
		agg AS (
			SELECT
				count(*) AS epochs_count,
				count(DISTINCT (timestamp AT TIME ZONE nnaper_tz())::date) AS days_count,
				COALESCE(round(max(speed_kmh)::numeric, 2), 0) AS max_speed_kmh,
				COALESCE(round(avg(speed_kmh)::numeric, 2), 0) AS avg_speed_kmh,
				COALESCE((SELECT round((sum(0.025 * GREATEST(lat_cos, 0.1)))::numeric, 2) FROM unique_cells), 0) AS unique_km,
				round(min(ST_Y(pt_raw))::numeric, 6) AS min_lat,
				round(max(ST_Y(pt_raw))::numeric, 6) AS max_lat,
				round(min(ST_X(pt_raw))::numeric, 6) AS min_lon,
				round(max(ST_X(pt_raw))::numeric, 6) AS max_lon,
				(max(ARRAY[ST_Y(pt_raw), ST_X(pt_raw)]))[1] AS north_lat,
				(max(ARRAY[ST_Y(pt_raw), ST_X(pt_raw)]))[2] AS north_lon,
				(min(ARRAY[ST_Y(pt_raw), ST_X(pt_raw)]))[1] AS south_lat,
				(min(ARRAY[ST_Y(pt_raw), ST_X(pt_raw)]))[2] AS south_lon,
				(max(ARRAY[ST_X(pt_raw), ST_Y(pt_raw)]))[2] AS east_lat,
				(max(ARRAY[ST_X(pt_raw), ST_Y(pt_raw)]))[1] AS east_lon,
				(min(ARRAY[ST_X(pt_raw), ST_Y(pt_raw)]))[2] AS west_lat,
				(min(ARRAY[ST_X(pt_raw), ST_Y(pt_raw)]))[1] AS west_lon
			FROM filtered
		)
		UPDATE profiles p
		SET epochs_count = agg.epochs_count,
			days_count = agg.days_count,
			max_speed_kmh = agg.max_speed_kmh,
			avg_speed_kmh = agg.avg_speed_kmh,
			total_km = GREATEST(distance.km, agg.unique_km),
			unique_km = agg.unique_km,
			min_lat = agg.min_lat,
			max_lat = agg.max_lat,
			min_lon = agg.min_lon,
			max_lon = agg.max_lon,
			north_lat = agg.north_lat,
			north_lon = agg.north_lon,
			south_lat = agg.south_lat,
			south_lon = agg.south_lon,
			east_lat = agg.east_lat,
			east_lon = agg.east_lon,
			west_lat = agg.west_lat,
			west_lon = agg.west_lon,
			stats_updated_at = NOW()
		FROM agg, distance
		WHERE p.profile_id = $1::uuid;
	`, profileID)
	return err
}
