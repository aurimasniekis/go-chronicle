// Package migrations embeds the database schema.
package migrations

import "embed"

// Files holds <version>_<name>.sql files.
//
//go:embed *.sql
var Files embed.FS
