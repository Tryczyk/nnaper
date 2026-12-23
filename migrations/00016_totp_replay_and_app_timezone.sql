-- +goose Up
-- Ostatni zużyty 30-sekundowy krok TOTP: ten sam kod nie może zostać użyty drugi raz.
ALTER TABLE users
    ADD COLUMN IF NOT EXISTS totp_last_step BIGINT NOT NULL DEFAULT 0;

-- Strefa czasowa, w której aplikacja dzieli ślady na dni i godziny (APP_TIMEZONE).
-- Pula połączeń ustawia nnaper.tz; bez tego ustawienia obowiązuje UTC.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION nnaper_tz() RETURNS text
LANGUAGE sql STABLE PARALLEL SAFE
AS $$ SELECT COALESCE(NULLIF(current_setting('nnaper.tz', true), ''), 'UTC') $$;
-- +goose StatementEnd

-- days_count i dystans liczone per dzień wymagają przeliczenia po zmianie granic doby.
UPDATE profiles SET stats_updated_at = NULL WHERE stats_updated_at IS NOT NULL;

-- +goose Down
DROP FUNCTION IF EXISTS nnaper_tz();
ALTER TABLE users DROP COLUMN IF EXISTS totp_last_step;
