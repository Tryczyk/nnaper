package migrations

import "embed"

// FS embeds all versioned SQL migrations for automatic startup execution via goose.
//
//go:embed *.sql
var FS embed.FS
