package auth

import (
	"context"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// ErrUserNotFound is returned when no account matches the given username or e-mail.
var ErrUserNotFound = errors.New("nie znaleziono użytkownika")

// AdminResetPassword sets a random temporary password, revokes every session and optionally disables 2FA.
// It is reachable only from the server command line (`nnaper-server reset-password`).
func AdminResetPassword(ctx context.Context, pool *pgxpool.Pool, login string, disable2FA bool) (username, password string, err error) {
	password = GenerateToken()[:20]
	tx, err := pool.Begin(ctx)
	if err != nil {
		return "", "", err
	}
	defer tx.Rollback(ctx)

	var userID string
	err = tx.QueryRow(ctx, `
		UPDATE users SET password_hash = $1, updated_at = CURRENT_TIMESTAMP
		WHERE user_id = (
			SELECT user_id FROM users
			WHERE LOWER(username) = LOWER($2) OR LOWER(email) = LOWER($2)
			ORDER BY (LOWER(username) = LOWER($2)) DESC
			LIMIT 1
		)
		RETURNING user_id::text, username
	`, HashPassword(password), strings.TrimSpace(login)).Scan(&userID, &username)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", ErrUserNotFound
	}
	if err != nil {
		return "", "", err
	}
	if disable2FA {
		if _, err := tx.Exec(ctx, `
			UPDATE users SET totp_enabled = FALSE, totp_secret = NULL, totp_backup_hashes = '{}'::text[], totp_last_step = 0
			WHERE user_id = $1::uuid
		`, userID); err != nil {
			return "", "", err
		}
	}
	if _, err := tx.Exec(ctx, `DELETE FROM user_sessions WHERE user_id = $1::uuid`, userID); err != nil {
		return "", "", err
	}
	if err := tx.Commit(ctx); err != nil {
		return "", "", err
	}
	RecordSecurityEvent(ctx, pool, nil, userID, "password_reset_by_admin", map[string]any{"disabled_2fa": disable2FA})
	return username, password, nil
}
