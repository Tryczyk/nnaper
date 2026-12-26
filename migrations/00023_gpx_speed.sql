-- +goose Up
-- Import GPX zapisywał prędkość 0 w każdym punkcie. Punkty bez żadnej telemetrii z dni, w których wszystkie mają 0,
-- dostają średnią prędkość od poprzedniego punktu (te same progi co internal/parser/gpx.go).
-- +goose StatementBegin
WITH bare AS (
    SELECT epoch_id, profile_id, timestamp, geom, speed_kmh,
        (timestamp AT TIME ZONE nnaper_tz())::date AS day
    FROM epochs
    WHERE timestamp IS NOT NULL
      AND hdop IS NULL AND num_satellites IS NULL AND fix_quality IS NULL AND g_x IS NULL
),
gpx_days AS (
    SELECT profile_id, day FROM bare GROUP BY profile_id, day HAVING max(speed_kmh) = 0 AND count(*) > 1
),
steps AS (
    SELECT b.epoch_id,
        ST_Distance(b.geom::geography, (LAG(b.geom) OVER w)::geography) AS dist_m,
        EXTRACT(EPOCH FROM b.timestamp - LAG(b.timestamp) OVER w) AS dt
    FROM bare b JOIN gpx_days USING (profile_id, day)
    WINDOW w AS (PARTITION BY b.profile_id ORDER BY b.timestamp)
),
speeds AS (
    SELECT epoch_id, dist_m / dt * 3.6 AS kmh FROM steps WHERE dt > 0 AND dt <= 300
)
UPDATE epochs e SET speed_kmh = round(s.kmh::numeric, 2)
FROM speeds s
WHERE e.epoch_id = s.epoch_id AND s.kmh BETWEEN 0.01 AND 1500;
-- +goose StatementEnd
UPDATE profiles SET stats_updated_at = NULL;

-- +goose Down
SELECT 1;
