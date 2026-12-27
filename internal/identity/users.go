package identity

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/aurimasniekis/go-x/apperr"
	"github.com/aurimasniekis/go-x/auth/password"
	"github.com/aurimasniekis/go-x/auth/rbac"
	"github.com/aurimasniekis/go-x/auth/session"
	"github.com/aurimasniekis/go-x/auth/token"
	"github.com/aurimasniekis/go-x/auth/webapi"
	"github.com/aurimasniekis/go-x/sqlitedb"
	"github.com/aurimasniekis/go-x/ulid"

	"github.com/aurimasniekis/go-chronicle/internal/store"
)

// User is an account as administrators see it.
type User struct {
	ID               string      `json:"id"`
	Username         string      `json:"username"`
	DisplayName      string      `json:"display_name"`
	Roles            []rbac.Role `json:"roles"`
	Disabled         bool        `json:"disabled"`
	HasPassword      bool        `json:"has_password"`
	TwoFactorEnabled bool        `json:"two_factor_enabled"`
	CreatedAt        time.Time   `json:"created_at"`
	UpdatedAt        time.Time   `json:"updated_at"`
}

var usernameRE = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)

// NormalizeUsername returns the stored form of a username.
func NormalizeUsername(s string) string { return strings.ToLower(strings.TrimSpace(s)) }

// ValidUsername checks a normalized username.
func ValidUsername(s string) error {
	if !usernameRE.MatchString(s) {
		return errors.New("must be 1 to 64 characters of a-z, 0-9, dot, dash and underscore, starting with a letter or digit")
	}
	return nil
}

// Users manages accounts. Sign-in itself is go-x auth/webapi.
type Users struct {
	store    *Store
	hasher   *password.Hasher
	sessions *session.Manager
	tokens   *token.Manager[webapi.TokenScope]
	engine   *rbac.Engine
	created  []Creations
	// stale holds a value while the grants wait to be read again.
	stale chan struct{}
}

// Creations are resources that are turned off when the account that created
// them is disabled or deleted.
type Creations interface {
	// DisableCreatedTx turns off what the user created and is on, each with
	// its audit entry, in tx. reason says what happened to the account.
	DisableCreatedTx(ctx context.Context, tx *sqlitedb.Tx, userID, reason string) error
}

// NewUsers returns the account service. created are turned off with the
// account that created them.
func NewUsers(st *Store, h *password.Hasher, s *session.Manager, t *token.Manager[webapi.TokenScope], e *rbac.Engine, created ...Creations) *Users {
	return &Users{store: st, hasher: h, sessions: s, tokens: t, engine: e, created: created, stale: make(chan struct{}, 1)}
}

func (s *Users) disableCreated(ctx context.Context, tx *sqlitedb.Tx, userID, reason string) error {
	for _, c := range s.created {
		if err := c.DisableCreatedTx(ctx, tx, userID, reason); err != nil {
			return err
		}
	}
	return nil
}

const userColumns = `u.id, u.username, u.display_name, u.disabled, u.password_hash <> '', u.totp_enabled, u.created_at, u.updated_at,
	coalesce((SELECT group_concat(role, ',' ORDER BY role) FROM user_roles WHERE user_id = u.id), '')`

func scanUser(scan func(...any) error) (User, error) {
	var u User
	var roles string
	var created, updated int64
	if err := scan(&u.ID, &u.Username, &u.DisplayName, &u.Disabled, &u.HasPassword, &u.TwoFactorEnabled, &created, &updated, &roles); err != nil {
		return u, err
	}
	u.CreatedAt, u.UpdatedAt, u.Roles = sqlitedb.FromMillis(created), sqlitedb.FromMillis(updated), []rbac.Role{}
	for _, r := range strings.FieldsFunc(roles, func(r rune) bool { return r == ',' }) {
		u.Roles = append(u.Roles, rbac.Role(r))
	}
	return u, nil
}

// List returns every user, by name.
func (s *Users) List(ctx context.Context) ([]User, error) {
	rows, err := s.store.db.Read().QueryContext(ctx, `SELECT `+userColumns+` FROM users u ORDER BY u.username`)
	return store.Collect(rows, err, func(r *sql.Rows) (User, error) { return scanUser(r.Scan) })
}

// Get returns one user.
func (s *Users) Get(ctx context.Context, id string) (User, error) {
	return getUser(ctx, s.store.db.Read(), id)
}

type querier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func getUser(ctx context.Context, q querier, id string) (User, error) {
	u, err := scanUser(q.QueryRowContext(ctx, `SELECT `+userColumns+` FROM users u WHERE u.id = ?`, id).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return u, apperr.New(apperr.CodeNotFound, "no such user")
	}
	return u, err
}

// Any reports whether an account exists.
func (s *Users) Any(ctx context.Context) (bool, error) {
	var n int
	err := s.store.db.Read().QueryRowContext(ctx, `SELECT count(*) FROM (SELECT 1 FROM users LIMIT 1)`).Scan(&n)
	return n > 0, err
}

// UserInput is what an administrator sets on an account.
type UserInput struct {
	Username    string
	DisplayName string
	Roles       []rbac.Role
	Disabled    bool
	// Password is set when not empty. Accounts without one sign in with SSO.
	Password string
}

func (s *Users) check(ctx context.Context, in *UserInput) (hash string, err error) {
	var v apperr.Validation
	in.Username, in.DisplayName = NormalizeUsername(in.Username), strings.TrimSpace(in.DisplayName)
	if err := ValidUsername(in.Username); err != nil {
		v.Add("username", "%s", err.Error())
	}
	v.Check(len(in.DisplayName) <= 200, "display_name", "must be at most 200 bytes")
	slices.Sort(in.Roles)
	in.Roles = slices.Compact(in.Roles)
	for _, r := range in.Roles {
		v.Check(ValidRole(r), "roles", "unknown role %q", r)
	}
	if in.Password != "" {
		var short *password.TooShortError
		var long *password.TooLongError
		switch hash, err = s.hasher.Hash(ctx, in.Password); {
		case errors.As(err, &short), errors.As(err, &long):
			v.Add("password", "%s", err.Error())
		case err != nil:
			return "", err
		}
	}
	return hash, v.Err()
}

func insertUser(ctx context.Context, tx *sqlitedb.Tx, u *User, hash string) error {
	id, err := ulid.NewPrefixed("usr")
	if err != nil {
		return err
	}
	now := tx.NowMillis()
	u.ID = id
	if _, err := tx.ExecContext(ctx, `INSERT INTO users (id, username, display_name, password_hash, disabled, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)`, id, u.Username, u.DisplayName, hash, u.Disabled, now, now); err != nil {
		if sqlitedb.IsConstraint(err) {
			return apperr.New(apperr.CodeAlreadyExists, "a user named %q exists", u.Username)
		}
		return err
	}
	return setRoles(ctx, tx, id, u.Roles)
}

func setRoles(ctx context.Context, tx *sqlitedb.Tx, id string, roles []rbac.Role) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM user_roles WHERE user_id = ?`, id); err != nil {
		return err
	}
	for _, r := range roles {
		if _, err := tx.ExecContext(ctx, `INSERT INTO user_roles (user_id, role) VALUES (?, ?)`, id, string(r)); err != nil {
			return err
		}
	}
	return nil
}

// keepAdmin fails when no enabled administrator would be left.
func keepAdmin(ctx context.Context, tx *sqlitedb.Tx) error {
	var n int
	err := tx.QueryRowContext(ctx, `SELECT count(*) FROM users u JOIN user_roles r ON r.user_id = u.id
		WHERE u.disabled = 0 AND r.role = ?`, string(RoleAdmin)).Scan(&n)
	if err == nil && n == 0 {
		return apperr.New(apperr.CodeConflict, "this is the last enabled administrator")
	}
	return err
}

func (s *Users) record(ctx context.Context, tx *sqlitedb.Tx, action string, u User, details map[string]any) error {
	return s.store.db.Record(ctx, tx, store.Change{Kind: "user", Action: action, ID: u.ID, Name: u.Username, Details: details})
}

// Create adds an account.
func (s *Users) Create(ctx context.Context, in UserInput) (User, error) {
	hash, err := s.check(ctx, &in)
	if err != nil {
		return User{}, err
	}
	var u User
	err = s.store.db.Tx(ctx, "user.create", func(tx *sqlitedb.Tx) error {
		n := User{Username: in.Username, DisplayName: in.DisplayName, Roles: in.Roles, Disabled: in.Disabled}
		if err := insertUser(ctx, tx, &n, hash); err != nil {
			return err
		}
		if u, err = getUser(ctx, tx, n.ID); err != nil {
			return err
		}
		return s.record(ctx, tx, "create", u, map[string]any{"roles": u.Roles})
	})
	if err != nil {
		return User{}, err
	}
	return u, s.reload(ctx)
}

// Update replaces what an administrator controls on an account. A new
// password or disabling the account ends its sessions and revokes its API
// tokens. Disabling it also turns off what it created; enabling it turns
// nothing on.
func (s *Users) Update(ctx context.Context, id string, in UserInput, match func(User) error) (User, error) {
	hash, err := s.check(ctx, &in)
	if err != nil {
		return User{}, err
	}
	var u User
	err = s.store.db.Tx(ctx, "user.update", func(tx *sqlitedb.Tx) error {
		cur, err := getUser(ctx, tx, id)
		if err != nil {
			return err
		}
		if err := match(cur); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE users SET username = ?, display_name = ?, disabled = ?, updated_at = ?,
			password_hash = CASE WHEN ? <> '' THEN ? ELSE password_hash END WHERE id = ?`,
			in.Username, in.DisplayName, in.Disabled, tx.NowMillis(), hash, hash, id); err != nil {
			if sqlitedb.IsConstraint(err) {
				return apperr.New(apperr.CodeAlreadyExists, "a user named %q exists", in.Username)
			}
			return err
		}
		if err := setRoles(ctx, tx, id, in.Roles); err != nil {
			return err
		}
		if err := keepAdmin(ctx, tx); err != nil {
			return err
		}
		if hash != "" || in.Disabled {
			if _, err := s.sessions.RevokeUserTx(ctx, tx, id, "", "changed by an administrator"); err != nil {
				return err
			}
		}
		var revoked int64
		// An account leaves the disabled state without tokens too.
		if hash != "" || in.Disabled || cur.Disabled {
			if revoked, err = s.tokens.RevokeOwnerTx(ctx, tx, id); err != nil {
				return err
			}
		}
		// Only when it becomes disabled: what someone turned on since stays on.
		if in.Disabled && !cur.Disabled {
			if err := s.disableCreated(ctx, tx, id, "account disabled"); err != nil {
				return err
			}
		}
		if u, err = getUser(ctx, tx, id); err != nil {
			return err
		}
		return s.record(ctx, tx, "update", u, map[string]any{
			"roles": u.Roles, "disabled": u.Disabled, "password_changed": hash != "", "tokens_revoked": revoked,
		})
	})
	if err != nil {
		return User{}, err
	}
	return u, s.reload(ctx)
}

// ResetTwoFactor turns a user's second factor off, for a lost device. The
// user's sessions end and their API tokens are revoked with it, and the reset
// is stored with its audit entry.
func (s *Users) ResetTwoFactor(ctx context.Context, id string) error {
	return s.store.db.Tx(ctx, "user.reset_two_factor", func(tx *sqlitedb.Tx) error {
		u, err := getUser(ctx, tx, id)
		if err != nil {
			return err
		}
		if err := disableTOTPTx(ctx, tx, id); err != nil {
			return err
		}
		if _, err := s.sessions.RevokeUserTx(ctx, tx, id, "", "two-factor reset by an administrator"); err != nil {
			return err
		}
		revoked, err := s.tokens.RevokeOwnerTx(ctx, tx, id)
		if err != nil {
			return err
		}
		return s.record(ctx, tx, "reset_two_factor", u, map[string]any{"tokens_revoked": revoked})
	})
}

// reload re-reads the grants once a change is stored. It runs even when the
// caller has gone: the change is already stored, and the grants must follow it.
// When it fails, Run tries again until the grants are read.
func (s *Users) reload(ctx context.Context) error {
	err := s.engine.Reload(context.WithoutCancel(ctx))
	if err != nil {
		select {
		case s.stale <- struct{}{}:
		default: // Run knows already
		}
	}
	return err
}

// How long Run waits after a failed reload, doubling up to the maximum.
const (
	reloadRetry    = 100 * time.Millisecond
	reloadRetryMax = 5 * time.Second
)

// Run reads the grants again after a failed reload, until it succeeds or ctx
// ends. Writes do not wait for it: they are checked against the stored roles
// (Store.Authorize).
func (s *Users) Run(ctx context.Context, log *slog.Logger) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.stale:
		}
		for wait := reloadRetry; ; wait = min(2*wait, reloadRetryMax) {
			err := s.engine.Reload(ctx)
			if err == nil {
				break
			}
			log.WarnContext(ctx, "reading the roles failed; trying again", "error", err, "wait", wait)
			select {
			case <-ctx.Done():
				return
			case <-time.After(wait):
			}
		}
	}
}

// Delete removes an account, ends its sessions, revokes its API tokens and
// turns off what it created.
func (s *Users) Delete(ctx context.Context, id string) error {
	err := s.store.db.Tx(ctx, "user.delete", func(tx *sqlitedb.Tx) error {
		u, err := getUser(ctx, tx, id)
		if err != nil {
			return err
		}
		if _, err := s.sessions.RevokeUserTx(ctx, tx, id, "", "account deleted"); err != nil {
			return err
		}
		revoked, err := s.tokens.RevokeOwnerTx(ctx, tx, id)
		if err != nil {
			return err
		}
		if err := s.disableCreated(ctx, tx, id, "account deleted"); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM users WHERE id = ?`, id); err != nil {
			return err
		}
		if err := keepAdmin(ctx, tx); err != nil {
			return err
		}
		return s.record(ctx, tx, "delete", u, map[string]any{"tokens_revoked": revoked})
	})
	if err != nil {
		return err
	}
	return s.reload(ctx)
}
