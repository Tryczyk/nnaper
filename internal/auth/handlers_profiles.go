package auth

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"nnaper/internal/httpx"
)

func (s *Service) HandleListProfiles(w http.ResponseWriter, r *http.Request) {
	user, err := ResolveUser(r, s.pool)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd autoryzacji.", err)
		return
	}
	if user == nil {
		httpx.WriteError(w, http.StatusUnauthorized, "Wymagane logowanie.")
		return
	}

	rows, err := s.pool.Query(r.Context(), `
		SELECT
			p.profile_id::text,
			p.user_id::text,
			p.name,
			p.avatar_url,
			p.created_at,
			COALESCE(p.epochs_count, 0) AS epochs_count,
			COALESCE(p.days_count, 0) AS days_count
		FROM profiles p
		WHERE p.user_id = $1::uuid
		ORDER BY p.created_at ASC
	`, user.UserID)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd pobierania profili.", err)
		return
	}
	defer rows.Close()

	list := make([]Profile, 0)
	for rows.Next() {
		var p Profile
		var t time.Time
		if err := rows.Scan(&p.ProfileID, &p.UserID, &p.Name, &p.AvatarURL, &t, &p.EpochsCount, &p.DaysCount); err != nil {
			httpx.WriteError(w, http.StatusInternalServerError, "Błąd odczytu profili.", err)
			return
		}
		p.CreatedAt = t.UTC().Format(time.RFC3339)
		list = append(list, p)
	}
	if err := rows.Err(); err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd iteracji profili.", err)
		return
	}

	httpx.WriteJSON(w, http.StatusOK, list)
}

func (s *Service) HandleCreateProfile(w http.ResponseWriter, r *http.Request) {
	user, err := ResolveUser(r, s.pool)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd autoryzacji.", err)
		return
	}
	if user == nil {
		httpx.WriteError(w, http.StatusUnauthorized, "Wymagane logowanie.")
		return
	}

	type reqBody struct {
		Name string `json:"name"`
	}
	var req reqBody
	if err := httpx.DecodeJSON(w, r, &req, 32<<10); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "Nieprawidłowy JSON.")
		return
	}

	name := strings.TrimSpace(req.Name)
	if len(name) < 1 || len(name) > 64 {
		httpx.WriteError(w, http.StatusBadRequest, "Nazwa profilu musi mieć od 1 do 64 znaków.")
		return
	}

	var p Profile
	var t time.Time
	err = s.pool.QueryRow(r.Context(), `
		INSERT INTO profiles (user_id, name)
		VALUES ($1::uuid, $2)
		RETURNING profile_id::text, user_id::text, name, avatar_url, created_at
	`, user.UserID, name).Scan(&p.ProfileID, &p.UserID, &p.Name, &p.AvatarURL, &t)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			httpx.WriteError(w, http.StatusConflict, "Profil o takiej nazwie już istnieje.")
			return
		}
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd tworzenia profilu.", err)
		return
	}

	p.CreatedAt = t.UTC().Format(time.RFC3339)
	httpx.WriteJSON(w, http.StatusCreated, map[string]any{
		"status":  "ok",
		"profile": p,
	})
}

func (s *Service) HandleDeleteProfile(w http.ResponseWriter, r *http.Request) {
	user, err := ResolveUser(r, s.pool)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd autoryzacji.", err)
		return
	}
	if user == nil {
		httpx.WriteError(w, http.StatusUnauthorized, "Wymagane logowanie.")
		return
	}

	profileID := strings.TrimSpace(chi.URLParam(r, "profile_id"))
	if !httpx.IsValidUUID(profileID) {
		httpx.WriteError(w, http.StatusBadRequest, "Nieprawidłowy identyfikator profilu.")
		return
	}

	ctx := r.Context()
	var ownerID string
	var unlinkErr error
	if user.Role == RoleAdmin {
		unlinkErr = s.pool.QueryRow(ctx, `
			UPDATE profiles SET user_id = NULL
			WHERE profile_id = $1::uuid AND user_id IS NOT NULL
			RETURNING COALESCE(
				(SELECT p2.user_id::text FROM profiles p2 WHERE p2.profile_id = $1::uuid),
				$2
			)
		`, profileID, user.UserID).Scan(&ownerID)
	} else {
		unlinkErr = s.pool.QueryRow(ctx, `
			UPDATE profiles SET user_id = NULL
			WHERE profile_id = $1::uuid AND user_id = $2::uuid
			RETURNING $2::text
		`, profileID, user.UserID).Scan(&ownerID)
	}

	if unlinkErr != nil {
		if errors.Is(unlinkErr, pgx.ErrNoRows) {
			var exists bool
			_ = s.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM profiles WHERE profile_id = $1::uuid)`, profileID).Scan(&exists)
			if !exists {
				httpx.WriteError(w, http.StatusNotFound, "Profil nie istnieje lub został już usunięty.")
			} else {
				httpx.WriteError(w, http.StatusForbidden, "Brak uprawnień do usunięcia tego profilu.")
			}
			return
		}
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd bazy danych podczas usuwania profilu.", unlinkErr)
		return
	}

	s.notifyDataChanged(ownerID)

	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"status":  "ok",
		"message": "Profil oraz powiązane z nim ślady zostały usunięte.",
	})

	// Asynchronicznie bezpiecznie usuwamy powiązane epoki i rekord profilu.
	go func(pID, affectedUserID string) {
		bgCtx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
		defer cancel()

		tx, err := s.pool.Begin(bgCtx)
		if err != nil {
			log.Printf("[DELETE PROFILE BG ERROR] Błąd rozpoczęcia transakcji dla profilu %s: %v", pID, err)
			return
		}
		defer tx.Rollback(bgCtx)

		if _, err := tx.Exec(bgCtx, `DELETE FROM epochs WHERE profile_id = $1::uuid`, pID); err != nil {
			log.Printf("[DELETE PROFILE BG ERROR] Błąd kasowania epochs dla profilu %s: %v", pID, err)
			return
		}
		if _, err := tx.Exec(bgCtx, `DELETE FROM profiles WHERE profile_id = $1::uuid`, pID); err != nil {
			log.Printf("[DELETE PROFILE BG ERROR] Błąd kasowania profilu %s: %v", pID, err)
			return
		}
		if err := tx.Commit(bgCtx); err != nil {
			log.Printf("[DELETE PROFILE BG ERROR] Błąd zatwierdzania usunięcia profilu %s: %v", pID, err)
			return
		}

		s.notifyDataChanged(affectedUserID)
		log.Printf("[DELETE PROFILE BG] Pomyślnie wyczyszczono dane profilu %s w tle.", pID)
	}(profileID, ownerID)
}

type LayerPreset struct {
	PresetID  string         `json:"preset_id"`
	Name      string         `json:"name"`
	IsDefault bool           `json:"is_default"`
	Config    map[string]any `json:"config"`
	CreatedAt string         `json:"created_at"`
}

func (s *Service) HandleListPresets(w http.ResponseWriter, r *http.Request) {
	user, err := ResolveUser(r, s.pool)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd autoryzacji.", err)
		return
	}

	list := make([]LayerPreset, 0)
	if user != nil {
		rows, err := s.pool.Query(r.Context(), `
			SELECT preset_id::text, name, config, created_at
			FROM layer_presets
			WHERE user_id = $1::uuid
			ORDER BY created_at ASC
		`, user.UserID)
		if err != nil {
			httpx.WriteError(w, http.StatusInternalServerError, "Błąd pobierania presetów.", err)
			return
		}
		defer rows.Close()
		for rows.Next() {
			var p LayerPreset
			var cfgRaw []byte
			var t time.Time
			if err := rows.Scan(&p.PresetID, &p.Name, &cfgRaw, &t); err != nil {
				httpx.WriteError(w, http.StatusInternalServerError, "Błąd odczytu presetu.", err)
				return
			}
			if err := json.Unmarshal(cfgRaw, &p.Config); err != nil || p.Config == nil {
				p.Config = map[string]any{}
			}
			p.CreatedAt = t.UTC().Format(time.RFC3339)
			list = append(list, p)
		}
		if err := rows.Err(); err != nil {
			httpx.WriteError(w, http.StatusInternalServerError, "Błąd odczytu presetów.", err)
			return
		}
	}

	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"presets": list,
	})
}

func (s *Service) HandleSavePreset(w http.ResponseWriter, r *http.Request) {
	user, err := ResolveUser(r, s.pool)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd autoryzacji.", err)
		return
	}
	if user == nil {
		httpx.WriteError(w, http.StatusUnauthorized, "Wymagane logowanie.")
		return
	}

	type reqBody struct {
		Name   string         `json:"name"`
		Config map[string]any `json:"config"`
	}
	var req reqBody
	if err := httpx.DecodeJSON(w, r, &req, 256<<10); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "Nieprawidłowy JSON.")
		return
	}
	name := strings.TrimSpace(req.Name)
	if len(name) < 1 || len(name) > 120 {
		httpx.WriteError(w, http.StatusBadRequest, "Nazwa presetu musi mieć od 1 do 120 znaków.")
		return
	}
	if req.Config == nil {
		req.Config = map[string]any{}
	}

	cfgBytes, err := json.Marshal(req.Config)
	if err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "Nieprawidłowa konfiguracja presetu.")
		return
	}

	var presetID string
	var createdAt time.Time
	err = s.pool.QueryRow(r.Context(), `
		INSERT INTO layer_presets (user_id, name, config)
		VALUES ($1::uuid, $2, $3::jsonb)
		ON CONFLICT (user_id, name) DO UPDATE
		SET config = EXCLUDED.config
		RETURNING preset_id::text, created_at
	`, user.UserID, name, string(cfgBytes)).Scan(&presetID, &createdAt)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd zapisu presetu.", err)
		return
	}

	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"status": "ok",
		"preset": LayerPreset{
			PresetID:  presetID,
			Name:      name,
			Config:    req.Config,
			CreatedAt: createdAt.UTC().Format(time.RFC3339),
		},
	})
}

func (s *Service) HandleDeletePreset(w http.ResponseWriter, r *http.Request) {
	user, err := ResolveUser(r, s.pool)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd autoryzacji.", err)
		return
	}
	if user == nil {
		httpx.WriteError(w, http.StatusUnauthorized, "Wymagane logowanie.")
		return
	}

	presetID := strings.TrimSpace(chi.URLParam(r, "preset_id"))
	if !httpx.IsValidUUID(presetID) {
		httpx.WriteError(w, http.StatusBadRequest, "Nieprawidłowy identyfikator presetu.")
		return
	}

	tag, err := s.pool.Exec(r.Context(), `DELETE FROM layer_presets WHERE preset_id = $1::uuid AND user_id = $2::uuid`, presetID, user.UserID)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "Błąd usuwania presetu.", err)
		return
	}
	if tag.RowsAffected() == 0 {
		httpx.WriteError(w, http.StatusNotFound, "Preset nie istnieje.")
		return
	}

	httpx.WriteJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}
