// Package migrations embeds the SQL migration files so the binary can migrate
// the database without needing the files on disk.
package migrations

import "embed"

// FS holds every *.sql file in this directory. Files are applied in lexical order.
//
//go:embed *.sql
var FS embed.FS
