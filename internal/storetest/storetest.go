// Package storetest opens migrated databases for tests.
package storetest

import (
	"context"
	"log/slog"
	"testing"

	"github.com/aurimasniekis/go-x/keyring"
	"github.com/aurimasniekis/go-x/sqlitedb"
	"github.com/aurimasniekis/go-x/sqlitedb/sqlitetest"

	"github.com/aurimasniekis/go-chronicle/internal/store"
)

//nolint:gochecknoglobals // one key for all test databases, so the template's keys open
var kek = keyring.GenerateKEK()

func wrapper() keyring.KeyWrapper {
	w, err := keyring.NewLocalWrapper(kek)
	if err != nil {
		panic(err)
	}
	return w
}

//nolint:gochecknoglobals // migrations run once per test binary
var template = sqlitetest.NewTemplate(func(ctx context.Context, db *sqlitedb.DB) error {
	_, err := store.New(ctx, db, wrapper(), slog.New(slog.DiscardHandler))
	return err
})

// Open returns an empty, migrated store that is closed with the test.
func Open(tb testing.TB) *store.Store {
	tb.Helper()
	s, err := store.New(tb.Context(), template.Open(tb), wrapper(), slog.New(slog.DiscardHandler))
	if err != nil {
		tb.Fatal(err)
	}
	return s
}
