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

// setupTx names the transactions store.New runs on every open to install
// the auth and key tables. The template already holds those tables, so each
// run only re-checks them, but it still runs a few dozen DDL statements under
// the write lock: about 20ms in a race build, and far more when the machine is
// loaded. That is setup the test did not choose and cannot shorten, so the
// slow-transaction guard skips these names and keeps checking everything else.
//
//nolint:gochecknoglobals // constant list
var setupTx = []string{"sqlstore.install", "sqlkeystore.install"}

// Open returns an empty, migrated store that is closed with the test. A write
// that names no caller fails the test.
func Open(tb testing.TB, opts ...sqlitetest.Option) *store.Store {
	tb.Helper()
	return OpenLogged(tb, slog.New(slog.DiscardHandler), opts...)
}

// OpenLogged is Open with the store's log going to log.
func OpenLogged(tb testing.TB, log *slog.Logger, opts ...sqlitetest.Option) *store.Store {
	tb.Helper()
	opts = append([]sqlitetest.Option{sqlitetest.Exempt(setupTx...)}, opts...)
	s, err := store.New(tb.Context(), template.Open(tb, opts...), wrapper(), log)
	if err != nil {
		tb.Fatal(err)
	}
	s.Unnamed = func(change string) { tb.Errorf("the write %q names no caller", change) }
	return s
}
