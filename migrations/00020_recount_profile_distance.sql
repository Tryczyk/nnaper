-- +goose Up
-- Zapisane kilometry pomijały przejazdy bez dopasowania do dróg: przeliczy je pierwsze otwarcie statystyk.
UPDATE profiles SET stats_updated_at = NULL;

-- +goose Down
SELECT 1;
