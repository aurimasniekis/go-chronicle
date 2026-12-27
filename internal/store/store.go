// Package store opens Chronicle's SQLite database: schema, encryption keys,
// audit log, change feed and the outbox of Pulse publications.
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"

	_ "modernc.org/sqlite" // registers the "sqlite" driver

	"github.com/aurimasniekis/go-x/audit"
	"github.com/aurimasniekis/go-x/auditchain"
	"github.com/aurimasniekis/go-x/auth/rbac"
	"github.com/aurimasniekis/go-x/auth/sqlstore"
	"github.com/aurimasniekis/go-x/changefeed"
	"github.com/aurimasniekis/go-x/keyring"
	"github.com/aurimasniekis/go-x/outbox"
	"github.com/aurimasniekis/go-x/pubsub"
	"github.com/aurimasniekis/go-x/sqlitedb"
	"github.com/aurimasniekis/go-x/sqlkeystore"
	"github.com/aurimasniekis/go-x/sqlmigrate"

	"github.com/aurimasniekis/go-chronicle/migrations"
)

// snapshotsKept is how many copies from before a migration are kept.
const snapshotsKept = 3

// Key purposes. Each has its own key, so one never opens what another sealed.
const (
	KeySession  keyring.Purpose = "session"
	KeyAPIToken keyring.Purpose = "api-token"
	// KeyRecovery digests recovery codes. Rotating it invalidates them all.
	KeyRecovery keyring.Purpose = "recovery"
	KeyTOTP     keyring.Purpose = "totp"
	KeyAudit    keyring.Purpose = "audit"
	// KeySecret seals provider credentials, webhook secrets and the like.
	KeySecret keyring.Purpose = "secret"
	// KeyMCPToken digests the tokens of MCP clients.
	KeyMCPToken keyring.Purpose = "mcp-token"
)

// MCPTables are the go-x auth/sqlstore tables of MCP client tokens, apart
// from the tables of people's sessions and API tokens: a client token can
// never be read as a person's token.
//
//nolint:gochecknoglobals // read-only table names
var MCPTables = sqlstore.Tables{ //nolint:gosec // G101: table names, not credentials
	Sessions: "mcp_auth_sessions", APITokens: "mcp_auth_tokens", OIDCStates: "mcp_auth_oidc_states", LoginThrottle: "mcp_auth_throttle",
}

// Store is the database with everything a service needs to change it.
type Store struct {
	*sqlitedb.DB
	Keys  *keyring.Keyring
	Audit *audit.Recorder
	Chain *auditchain.Store
	// Changes wakes the readers of the change feed after a commit.
	Changes *pubsub.Bus[changefeed.Change]
	// Overrides are the settings the configuration fixes (see
	// settings.Overrides); the settings package owns the type.
	Overrides any
	// Authorize confirms that the caller of ctx may still make a write that
	// needs the permissions, reading through tx alone. It returns a *Refused
	// when not. Set it before serving; see ForCaller.
	Authorize func(ctx context.Context, tx *sqlitedb.Tx, need []rbac.Permission) error
	// Unnamed, when set, is told the name of each write refused with
	// ErrUnnamed; tests fail there. Set it before serving.
	Unnamed  func(change string)
	recorder *changefeed.Recorder
	// log gets the error of each write that names no caller.
	log *slog.Logger
}

// Open opens the database at path, creating it and its directory, and brings
// the schema up to date. It refuses a database another process has open and a
// key that did not create the stored keys.
func Open(ctx context.Context, path string, kek keyring.KeyWrapper, log *slog.Logger) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("create data directory: %w", err)
	}
	db, err := sqlitedb.Open(ctx, path, sqlitedb.WithLock(), sqlitedb.WithSynchronous(sqlitedb.SynchronousFull))
	if err != nil {
		return nil, fmt.Errorf("open database %s: %w", path, err)
	}
	s, err := New(ctx, db, kek, log)
	if err != nil {
		return nil, errors.Join(err, db.Close())
	}
	return s, nil
}

// New prepares an open database.
func New(ctx context.Context, db *sqlitedb.DB, kek keyring.KeyWrapper, log *slog.Logger) (*Store, error) {
	if err := migrate(ctx, db, log); err != nil {
		return nil, err
	}
	keys, err := keyring.Load(ctx, sqlkeystore.New(db), kek,
		[]keyring.Purpose{KeySession, KeyAPIToken, KeyRecovery, KeyTOTP, KeyAudit, KeySecret, KeyMCPToken})
	if err != nil {
		return nil, fmt.Errorf("load encryption keys: %w", err)
	}
	chain, err := auditchain.New(ctx, db, auditchain.WithSealer(keys.Sealer(KeyAudit)))
	if err != nil {
		return nil, fmt.Errorf("open audit log: %w", err)
	}
	bus := pubsub.New[changefeed.Change]()
	return &Store{
		DB: db, Keys: keys, Chain: chain, Audit: audit.New(chain, audit.WithLogger(log)),
		Changes: bus, recorder: changefeed.NewRecorder(bus), log: log,
	}, nil
}

func migrate(ctx context.Context, db *sqlitedb.DB, log *slog.Logger) error {
	return migrateTo(ctx, db, log, 0)
}

// migrateTo applies the migrations up to version upTo (0: all of them).
func migrateTo(ctx context.Context, db *sqlitedb.DB, log *slog.Logger, upTo int64) error {
	for _, in := range []struct {
		what    string
		install func() error
	}{
		{"auth", func() error { return sqlstore.Install(ctx, db) }},
		{"MCP token", func() error { return sqlstore.Install(ctx, db, sqlstore.WithTables(MCPTables)) }},
		{"outbox", func() error { return outbox.Install(ctx, db.Write()) }},
		{"key", func() error { return sqlkeystore.Install(ctx, db) }},
		{"change feed", func() error { return changefeed.Install(ctx, db.Write()) }},
		// Before the migrations: 0009 reads the audit log.
		{"audit", func() error { return auditchain.Install(ctx, db.Write()) }},
	} {
		if err := in.install(); err != nil {
			return fmt.Errorf("install %s tables: %w", in.what, err)
		}
	}
	migs, err := sqlmigrate.Load(migrations.Files)
	if err != nil {
		return fmt.Errorf("load migrations: %w", err)
	}
	if upTo > 0 {
		migs = slices.DeleteFunc(migs, func(m sqlmigrate.Migration) bool { return m.Version > upTo })
	}
	m, err := sqlmigrate.New(migs, sqlmigrate.WithLogger(log),
		sqlmigrate.WithSnapshots(filepath.Join(filepath.Dir(db.Path()), "snapshots"), snapshotsKept, db.Snapshot))
	if err != nil {
		return fmt.Errorf("prepare migrations: %w", err)
	}
	if _, err := m.Up(ctx, db.Write()); err != nil {
		return fmt.Errorf("migrate database: %w", err)
	}
	return nil
}

// Change describes one committed modification of a resource.
type Change struct {
	// Kind is the resource type, such as "task"; Action is "create",
	// "update", "delete" or a verb of the resource.
	Kind, Action string
	ID, Name     string
	Version      int64
	// Details go to the audit log. Never put secrets here.
	Details map[string]any
}

// Record writes the audit event of a change and tells watching browsers about
// it, both only if tx commits.
func (s *Store) Record(ctx context.Context, tx *sqlitedb.Tx, c Change) error {
	if err := s.Audit.RecordTx(ctx, tx, audit.Event{
		Action: c.Kind + "." + c.Action, Target: audit.Target{Kind: c.Kind, ID: c.ID, Name: c.Name}, Details: c.Details,
	}); err != nil {
		return err
	}
	return s.Notify(ctx, tx, c)
}

// Notify is Record without the audit event, for what Chronicle does by itself.
func (s *Store) Notify(ctx context.Context, tx *sqlitedb.Tx, c Change) error {
	action := c.Action
	switch action {
	case "create":
		action = changefeed.Created
	case "delete":
		action = changefeed.Deleted
	default:
		action = changefeed.Updated
	}
	_, err := s.recorder.Record(ctx, tx, changefeed.Change{Type: c.Kind, ID: c.ID, Action: action, Version: c.Version})
	return err
}

type actorKey struct{}

// WithActor makes a the one who is recorded for changes.
func WithActor(ctx context.Context, a audit.Actor) context.Context {
	return context.WithValue(audit.WithActor(ctx, a), actorKey{}, a)
}

// CreatorID is the ID of the user who acts in ctx, for "created by" columns.
// An API token acts for its owner. It is "" when no person acts.
func CreatorID(ctx context.Context) string {
	if a, _ := ctx.Value(actorKey{}).(audit.Actor); a.Kind == audit.KindUser {
		return a.ID
	}
	return ""
}

// Changed runs a conditional write and reports whether it changed exactly one
// row, which is how every compare-and-swap in Chronicle is done.
func Changed(ctx context.Context, tx *sqlitedb.Tx, query string, args ...any) (bool, error) {
	res, err := tx.ExecContext(ctx, query, args...)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// Collect reads every row with scan.
func Collect[T any](rows *sql.Rows, err error, scan func(*sql.Rows) (T, error)) ([]T, error) {
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []T{}
	for rows.Next() {
		v, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
