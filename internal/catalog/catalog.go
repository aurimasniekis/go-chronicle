// Package catalog keeps the connected accounts and their calendars: what the
// providers list, and what administrators configure for each calendar
// (alias, MCP policy, restrictions, publishing, sync).
package catalog

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/aurimasniekis/go-x/apperr"
	"github.com/aurimasniekis/go-x/humakit"
	"github.com/aurimasniekis/go-x/sqlitedb"
	"github.com/aurimasniekis/go-x/ulid"

	"github.com/aurimasniekis/go-chronicle/internal/policy"
	"github.com/aurimasniekis/go-chronicle/internal/provider"
	"github.com/aurimasniekis/go-chronicle/internal/settings"
	"github.com/aurimasniekis/go-chronicle/internal/store"
)

// Account statuses.
const (
	StatusPending     = "pending"
	StatusOK          = "ok"
	StatusError       = "error"
	StatusNeedsReauth = "needs_reauth"
)

// Account is a connection to a provider.
type Account struct {
	ID              string        `json:"id"`
	Slug            string        `json:"slug"`
	Provider        string        `json:"provider" enum:"google,caldav"`
	Name            string        `json:"name"`
	Identity        string        `json:"identity" doc:"The provider's name for the account: the Google address or the CalDAV principal"`
	Email           string        `json:"email" doc:"Calendar address of the account, used to recognize its own attendee entry"`
	Config          AccountConfig `json:"config"`
	CredentialsHint string        `json:"credentials_hint" doc:"What is stored, never the secret itself"`
	Enabled         bool          `json:"enabled"`
	Status          string        `json:"status" enum:"pending,ok,error,needs_reauth"`
	LastError       string        `json:"last_error"`
	LastSyncAt      time.Time     `json:"last_sync_at"`
	Calendars       int           `json:"calendars"`
	// Policy and Restrictions apply to every calendar of the account that
	// does not override them, those discovered later included.
	Policy       policy.Access       `json:"policy" enum:"hidden,availability_only,read_only,approval_required,auto_approve" doc:"MCP policy of the account's calendars that do not override it"`
	Restrictions policy.Restrictions `json:"restrictions"`
	// GoogleClient names the OAuth client that issued a Google account's
	// refresh token; the token works only with that client.
	GoogleClient string    `json:"google_client,omitempty" doc:"Name of the Google OAuth client that authorized the account (Google accounts only)"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
	Version      int64     `json:"version"`
	// ETag is the tag to send as If-Match when changing this version.
	humakit.ETagField
}

// VersionOf is the ETag source.
func (a Account) VersionOf() any { return a.Version }

// AccountConfig is the non-secret configuration of an account.
type AccountConfig struct {
	// URL, Username and Home are CalDAV's.
	URL      string `json:"url,omitempty"`
	Username string `json:"username,omitempty"`
	Home     string `json:"home,omitempty"`
	// Write is true when a Google account granted write access.
	Write  bool     `json:"write,omitempty"`
	Scopes []string `json:"scopes,omitempty"`
}

// Publishing says what a calendar publishes to Pulse and webhooks.
type Publishing struct {
	Enabled bool `json:"enabled"`
	// Privacy is busy (times only), basic (title, times, location, status)
	// or full (everything the calendar shows, attendees included).
	Privacy string `json:"privacy" enum:"busy,basic,full"`
	// Events are the event actions published; empty: all.
	Events        []string      `json:"events" doc:"Event actions published: created, updated, deleted, cancelled, rescheduled, upcoming, started, ended. Empty: all"`
	Notifications Notifications `json:"notifications"`
}

// Notifications are the timed events of upcoming occurrences.
type Notifications struct {
	// OffsetsMinutes publish upcoming events this many minutes before start.
	OffsetsMinutes []int `json:"offsets_minutes" doc:"Minutes before the start at which an upcoming event is published, such as [15, 60]"`
	AtStart        bool  `json:"at_start"`
	AtEnd          bool  `json:"at_end"`
}

// Privacy levels.
const (
	PrivacyBusy  = "busy"
	PrivacyBasic = "basic"
	PrivacyFull  = "full"
)

// PrivacyRank orders privacy levels from least to most revealing.
func PrivacyRank(p string) int {
	return slices.Index([]string{PrivacyBusy, PrivacyBasic, PrivacyFull}, p)
}

// EventActions are the actions of published event changes.
//
//nolint:gochecknoglobals // read-only table
var EventActions = []string{"created", "updated", "deleted", "cancelled", "rescheduled", "upcoming", "started", "ended"}

func defaultPublishing() Publishing {
	return Publishing{Privacy: PrivacyBasic, Events: []string{}, Notifications: Notifications{OffsetsMinutes: []int{}}}
}

// Publishes reports whether the calendar publishes the action.
func (p Publishing) Publishes(action string) bool {
	return p.Enabled && (len(p.Events) == 0 || slices.Contains(p.Events, action))
}

// SyncState is how synchronization of a calendar is going.
type SyncState struct {
	Status         string    `json:"status" enum:"pending,syncing,ok,error,disabled"`
	InitialDone    bool      `json:"initial_done"`
	LastSyncAt     time.Time `json:"last_sync_at"`
	LastAttemptAt  time.Time `json:"last_attempt_at"`
	LastFullSyncAt time.Time `json:"last_full_sync_at"`
	NextSyncAt     time.Time `json:"next_sync_at"`
	Failures       int       `json:"failures"`
	LastError      string    `json:"last_error"`
	Events         int       `json:"events"`
	LastDurationMS int64     `json:"last_duration_ms"`
	Stale          bool      `json:"stale" doc:"No successful synchronization for longer than the configured limit"`
}

// Calendar is one calendar of an account.
type Calendar struct {
	ID            string `json:"id"`
	AccountID     string `json:"account_id"`
	AccountName   string `json:"account_name"`
	AccountSlug   string `json:"account_slug"`
	Provider      string `json:"provider" enum:"google,caldav"`
	ProviderID    string `json:"provider_id"`
	Name          string `json:"name" doc:"Display name, or the provider's name when none is set"`
	ProviderName  string `json:"provider_name"`
	DisplayName   string `json:"display_name"`
	Alias         string `json:"alias" doc:"Stable short name clients and subjects use"`
	Description   string `json:"description"`
	Color         string `json:"color" doc:"Effective color"`
	ColorOverride string `json:"color_override"`
	ProviderColor string `json:"provider_color"`
	Timezone      string `json:"timezone" doc:"Effective IANA zone: the override, else the provider's; empty: the owner's zone"`
	// ProviderTimezone is the provider's zone; TimezoneOverride an
	// administrator's, which the provider never changes.
	ProviderTimezone string                `json:"provider_timezone"`
	TimezoneOverride string                `json:"timezone_override"`
	AccessRole       string                `json:"access_role"`
	Capabilities     provider.Capabilities `json:"capabilities"`
	Primary          bool                  `json:"primary"`
	Removed          bool                  `json:"removed" doc:"The provider no longer lists the calendar"`
	SyncEnabled      bool                  `json:"sync_enabled"`
	Visible          bool                  `json:"visible" doc:"Shown in the calendar views"`
	Policy           policy.Access         `json:"policy" enum:"hidden,availability_only,read_only,approval_required,auto_approve" doc:"Effective MCP policy: the calendar's own, or its account's"`
	Restrictions     policy.Restrictions   `json:"restrictions" doc:"Effective restrictions: the calendar's own, or its account's"`
	PolicySource     string                `json:"policy_source" enum:"account,calendar" doc:"Whose policy and restrictions apply: the account's, or the calendar's own"`
	Publishing       Publishing            `json:"publishing"`
	Sync             SyncState             `json:"sync"`
	AccountActive    bool                  `json:"account_active"`
	CreatedAt        time.Time             `json:"created_at"`
	UpdatedAt        time.Time             `json:"updated_at"`
	Version          int64                 `json:"version"`
	// ETag is the tag to send as If-Match when changing this version.
	humakit.ETagField
}

// VersionOf is the ETag source.
func (c Calendar) VersionOf() any { return c.Version }

// Active reports whether the calendar is synchronized and usable.
func (c Calendar) Active() bool { return c.SyncEnabled && !c.Removed && c.AccountActive }

// Writable reports whether Chronicle can change events of the calendar.
func (c Calendar) Writable() bool { return c.Capabilities.Write }

// PolicyView is what the policy evaluator needs.
func (c Calendar) PolicyView() policy.Calendar {
	return policy.Calendar{Policy: c.Policy, Restrictions: c.Restrictions, Active: c.Active(), Writable: c.Writable()}
}

// Ref is the calendar's name for people and clients: its alias, else its ID.
func (c Calendar) Ref() string {
	if c.Alias != "" {
		return c.Alias
	}
	return c.ID
}

// Location returns the calendar's zone, def when it has none.
func (c Calendar) Location(def *time.Location) *time.Location {
	if c.Timezone != "" {
		if loc, err := time.LoadLocation(c.Timezone); err == nil {
			return loc
		}
	}
	return def
}

// Catalog reads and changes accounts and calendars.
type Catalog struct {
	st *store.Store
	// Changed is called after a commit that changed calendars, so caches
	// (providers, sync schedule) refresh. Nil: nothing.
	Changed func(accountID string)
}

// New returns the catalog of st.
func New(st *store.Store) *Catalog { return &Catalog{st: st} }

func (c *Catalog) changed(tx *sqlitedb.Tx, accountID string) {
	if c.Changed != nil {
		tx.AfterCommit(func() { c.Changed(accountID) })
	}
}

const accountCols = `a.id, a.slug, a.provider, a.name, a.identity, a.email, a.config, a.credentials_hint, a.enabled, a.status,
	a.last_error, a.last_sync_at, a.created_at, a.updated_at, a.version,
	(SELECT COUNT(*) FROM calendars c WHERE c.account_id = a.id AND c.removed = 0), a.policy, a.restrictions, a.google_client`

func scanAccount(r interface{ Scan(...any) error }) (Account, error) {
	var a Account
	var cfg, pol, restr string
	var lastSync, created, updated int64
	err := r.Scan(&a.ID, &a.Slug, &a.Provider, &a.Name, &a.Identity, &a.Email, &cfg, &a.CredentialsHint, &a.Enabled, &a.Status,
		&a.LastError, &lastSync, &created, &updated, &a.Version, &a.Calendars, &pol, &restr, &a.GoogleClient)
	if err != nil {
		return a, err
	}
	a.Policy = policy.Access(pol)
	a.Restrictions, _ = policy.ParseRestrictions(restr)
	_ = json.Unmarshal([]byte(cfg), &a.Config)
	a.LastSyncAt, a.CreatedAt, a.UpdatedAt = millis(lastSync), sqlitedb.FromMillis(created), sqlitedb.FromMillis(updated)
	return a, nil
}

func millis(ms int64) time.Time {
	if ms == 0 {
		return time.Time{}
	}
	return sqlitedb.FromMillis(ms)
}

// Accounts lists every account.
func (c *Catalog) Accounts(ctx context.Context) ([]Account, error) {
	rows, err := c.st.Read().QueryContext(ctx, `SELECT `+accountCols+` FROM accounts a ORDER BY a.name, a.id`)
	return store.Collect(rows, err, func(r *sql.Rows) (Account, error) { return scanAccount(r) })
}

// Account reads an account by ID or slug.
func (c *Catalog) Account(ctx context.Context, ref string) (Account, error) {
	return c.account(ctx, c.st.Read(), ref)
}

func (c *Catalog) account(ctx context.Context, q settings.Querier, ref string) (Account, error) {
	a, err := scanAccount(q.QueryRowContext(ctx, `SELECT `+accountCols+` FROM accounts a WHERE a.id = ? OR a.slug = ?`, ref, ref))
	if errors.Is(err, sql.ErrNoRows) {
		return a, apperr.New(apperr.CodeNotFound, "account %q not found", ref)
	}
	return a, err
}

func credsContext(accountID string) []byte { return []byte("account:" + accountID) }

// Credentials returns the opened credentials of an account.
func (c *Catalog) Credentials(ctx context.Context, accountID string) ([]byte, error) {
	var sealed []byte
	if err := c.st.Read().QueryRowContext(ctx, `SELECT credentials FROM accounts WHERE id = ?`, accountID).Scan(&sealed); err != nil {
		return nil, err
	}
	if len(sealed) == 0 {
		return nil, nil
	}
	return c.st.Keys.Open(store.KeySecret, credsContext(accountID), sealed)
}

// NewAccount is a new connection.
type NewAccount struct {
	Provider    string
	Name        string
	Identity    string
	Email       string
	Config      AccountConfig
	Credentials []byte
	Hint        string
	// GoogleClient names the OAuth client that issued a Google account's
	// credentials (default: settings.DefaultGoogleClient); ignored for
	// other providers.
	GoogleClient string
}

// googleClient is the client name stored for a new or reconnected account.
func (in NewAccount) googleClient() string {
	switch {
	case in.Provider != provider.Google:
		return ""
	case in.GoogleClient == "":
		return settings.DefaultGoogleClient
	}
	return in.GoogleClient
}

// details are the audit details of a new account.
func (in NewAccount) details() map[string]any {
	d := map[string]any{"provider": in.Provider, "identity": auditIdentity(in.Provider, in.Identity, in.Config)}
	if gc := in.googleClient(); gc != "" {
		d["google_client"] = gc
	}
	return d
}

// auditIdentity is how the audit log names an account. A CalDAV identity ends
// in the path of the calendar home, so the log has the user name and the
// server's host.
func auditIdentity(kind, identity string, cfg AccountConfig) string {
	if kind != provider.CalDAV {
		return identity
	}
	u, err := url.Parse(cfg.URL)
	if err != nil {
		return cfg.Username
	}
	return cfg.Username + "@" + u.Host
}

var slugRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,62}$`)

// ValidSlug reports whether s may be a slug or alias: lowercase letters,
// digits, - and _, as Pulse subjects allow.
func ValidSlug(s string) bool { return slugRe.MatchString(s) }

// Slugify turns a name into a slug candidate.
func Slugify(s string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(s) {
		switch {
		case r >= 'a' && r <= 'z' || r >= '0' && r <= '9':
			b.WriteRune(r)
			dash = false
		case r == '@' || r == '.' || r == ' ' || r == '-' || r == '_' || r == '/':
			if !dash && b.Len() > 0 {
				b.WriteByte('-')
				dash = true
			}
		}
	}
	out := strings.Trim(b.String(), "-")
	if len(out) > 40 {
		out = strings.Trim(out[:40], "-")
	}
	if out == "" {
		out = "calendar"
	}
	return out
}

// unique returns base, or base-2, base-3... not taken in table.column.
func unique(ctx context.Context, tx *sqlitedb.Tx, table, column, base, exceptID string) (string, error) {
	cand := base
	for i := 2; ; i++ {
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+table+` WHERE `+column+` = ? AND id != ?`, cand, exceptID).Scan(&n); err != nil {
			return "", err
		}
		if n == 0 {
			return cand, nil
		}
		cand = base + "-" + strconv.Itoa(i)
	}
}

// CreateAccount stores a new account, or updates the credentials of the
// account with the same provider and identity (a reconnect).
func (c *Catalog) CreateAccount(ctx context.Context, in NewAccount) (Account, bool, error) {
	u, err := c.UpsertAccount(ctx, in)
	return u.Account, u.Created, err
}

// Upserted is the outcome of UpsertAccount.
type Upserted struct {
	Account Account
	Created bool
	// Superseded are the credentials a reconnect replaced when they were
	// issued by another Google OAuth client, for the caller to revoke once
	// the change is stored. Nil otherwise: a token of the same client is
	// left alone, as revoking it could end the new one's grant too.
	Superseded []byte
}

// UpsertAccount is CreateAccount that also returns the credentials a
// reconnect through another Google client replaced.
func (c *Catalog) UpsertAccount(ctx context.Context, in NewAccount) (Upserted, error) {
	var id string
	var superseded []byte
	created := false
	err := c.st.Tx(ctx, "account.create", func(tx *sqlitedb.Tx) error {
		superseded = nil
		cfg, _ := json.Marshal(in.Config)
		now := tx.NowMillis()
		err := tx.QueryRowContext(ctx, `SELECT id FROM accounts WHERE provider = ? AND identity = ? AND identity != ''`, in.Provider, in.Identity).Scan(&id)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			created = true
			if id, err = ulid.NewPrefixed("acc"); err != nil {
				return err
			}
			slug, err := unique(ctx, tx, "accounts", "slug", Slugify(in.Name), id)
			if err != nil {
				return err
			}
			sealed, err := c.st.Keys.Seal(store.KeySecret, credsContext(id), in.Credentials)
			if err != nil {
				return err
			}
			// A new account hides its calendars from clients (policy hidden)
			// and starts with the default restrictions.
			defaults, err := settings.Get[settings.Approvals](ctx, tx)
			if err != nil {
				return err
			}
			restr, _ := json.Marshal(defaults.DefaultRestrictions)
			if _, err := tx.ExecContext(ctx, `INSERT INTO accounts (id, slug, provider, name, identity, email, config, credentials, credentials_hint,
				status, policy, restrictions, google_client, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, 'pending', 'hidden', ?, ?, ?, ?)`,
				id, slug, in.Provider, in.Name, in.Identity, in.Email, string(cfg), sealed, in.Hint, string(restr), in.googleClient(), now, now); err != nil {
				return err
			}
			return c.st.Record(ctx, tx, store.Change{Kind: "account", Action: "create", ID: id, Name: in.Name, Version: 1,
				Details: in.details()})
		case err != nil:
			return err
		}
		var prevClient string
		var prevCreds []byte
		if err := tx.QueryRowContext(ctx, `SELECT google_client, credentials FROM accounts WHERE id = ?`, id).Scan(&prevClient, &prevCreds); err != nil {
			return err
		}
		sealed, err := c.st.Keys.Seal(store.KeySecret, credsContext(id), in.Credentials)
		if err != nil {
			return err
		}
		// The new credentials come from the client they were issued by.
		if _, err := tx.ExecContext(ctx, `UPDATE accounts SET credentials = ?, credentials_hint = ?, config = ?, email = CASE WHEN ? != '' THEN ? ELSE email END,
			google_client = ?, status = 'pending', last_error = '', updated_at = ?, version = version + 1 WHERE id = ?`,
			sealed, in.Hint, string(cfg), in.Email, in.Email, in.googleClient(), now, id); err != nil {
			return err
		}
		c.changed(tx, id)
		details := map[string]any{"provider": in.Provider, "identity": auditIdentity(in.Provider, in.Identity, in.Config)}
		if next := in.googleClient(); next != prevClient {
			details["google_client"] = map[string]any{"from": prevClient, "to": next}
			if in.Provider == provider.Google && len(prevCreds) > 0 {
				if superseded, err = c.st.Keys.Open(store.KeySecret, credsContext(id), prevCreds); err != nil {
					return err
				}
			}
		}
		return c.st.Record(ctx, tx, store.Change{Kind: "account", Action: "reconnect", ID: id, Name: in.Name, Details: details})
	})
	if err != nil {
		return Upserted{}, err
	}
	a, err := c.Account(ctx, id)
	return Upserted{Account: a, Created: created, Superseded: superseded}, err
}

// AccountsUsingGoogleClient counts the accounts whose credentials were
// issued by the named Google OAuth client.
func (c *Catalog) AccountsUsingGoogleClient(ctx context.Context, name string) (int, error) {
	var n int
	err := c.st.Read().QueryRowContext(ctx, `SELECT COUNT(*) FROM accounts WHERE google_client = ? AND google_client != ''`, name).Scan(&n)
	return n, err
}

// AccountUpdate changes an account.
type AccountUpdate struct {
	Name    string
	Email   string
	Enabled bool
	// Config and Credentials replace the stored ones when not nil.
	Config      *AccountConfig
	Credentials []byte
	Hint        string
}

// UpdateAccount changes an account; check sees the current one.
func (c *Catalog) UpdateAccount(ctx context.Context, id string, in AccountUpdate, check func(Account) error) (Account, error) {
	cur, err := c.Account(ctx, id)
	if err != nil {
		return cur, err
	}
	if check != nil {
		if err := check(cur); err != nil {
			return cur, err
		}
	}
	var v apperr.Validation
	v.Check(strings.TrimSpace(in.Name) != "", "name", "must not be empty")
	if err := v.Err(); err != nil {
		return cur, err
	}
	var next Account
	err = c.st.Tx(ctx, "account.update", func(tx *sqlitedb.Tx) error {
		cfg := cur.Config
		if in.Config != nil {
			cfg = *in.Config
		}
		raw, _ := json.Marshal(cfg)
		ok, err := store.Changed(ctx, tx, `UPDATE accounts SET name = ?, email = ?, enabled = ?, config = ?, updated_at = ?, version = version + 1
			WHERE id = ? AND version = ?`, strings.TrimSpace(in.Name), strings.TrimSpace(in.Email), in.Enabled, string(raw), tx.NowMillis(), cur.ID, cur.Version)
		if err != nil {
			return err
		}
		if !ok {
			return apperr.New(apperr.CodeConflict, "the account changed meanwhile; reload and try again")
		}
		details := map[string]any{"enabled": in.Enabled}
		if in.Credentials != nil {
			sealed, err := c.st.Keys.Seal(store.KeySecret, credsContext(cur.ID), in.Credentials)
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `UPDATE accounts SET credentials = ?, credentials_hint = ?, status = 'pending', last_error = '' WHERE id = ?`,
				sealed, in.Hint, cur.ID); err != nil {
				return err
			}
			details["credentials"] = "replaced"
		}
		c.changed(tx, cur.ID)
		if err := c.st.Record(ctx, tx, store.Change{Kind: "account", Action: "update", ID: cur.ID, Name: in.Name, Version: cur.Version + 1, Details: details}); err != nil {
			return err
		}
		// Read here: a failing read can't turn a stored change into an error.
		next, err = c.account(ctx, tx, cur.ID)
		return err
	})
	if err != nil {
		return cur, err
	}
	return next, nil
}

// SetAccountStatus records the health of an account. It is not audited:
// Chronicle does it by itself.
func (c *Catalog) SetAccountStatus(ctx context.Context, id, status, lastError string, synced bool) error {
	return c.st.Tx(ctx, "account.status", func(tx *sqlitedb.Tx) error {
		q := `UPDATE accounts SET status = ?, last_error = ?, last_attempt_at = ?`
		args := []any{status, lastError, tx.NowMillis()}
		if synced {
			q += `, last_sync_at = ?`
			args = append(args, tx.NowMillis())
		}
		ok, err := store.Changed(ctx, tx, q+` WHERE id = ? AND (status != ? OR last_error != ? OR ?)`, append(args, id, status, lastError, synced)...)
		if err != nil || !ok {
			return err
		}
		return c.st.Notify(ctx, tx, store.Change{Kind: "account", Action: "status", ID: id})
	})
}

// DeleteAccount removes an account with its calendars and events. Pending
// proposals on its calendars are withdrawn first.
func (c *Catalog) DeleteAccount(ctx context.Context, id string) error {
	cur, err := c.Account(ctx, id)
	if err != nil {
		return err
	}
	return c.st.Tx(ctx, "account.delete", func(tx *sqlitedb.Tx) error {
		if _, err := tx.ExecContext(ctx, `UPDATE proposals SET status = 'withdrawn', decision_reason = 'the account was removed', updated_at = ?, version = version + 1
			WHERE status IN ('pending', 'approved') AND calendar_id IN (SELECT id FROM calendars WHERE account_id = ?)`, tx.NowMillis(), cur.ID); err != nil {
			return err
		}
		// The proposals of the calendars go with them, history included.
		if _, err := tx.ExecContext(ctx, `DELETE FROM proposals WHERE calendar_id IN (SELECT id FROM calendars WHERE account_id = ?)
			OR target_calendar_id IN (SELECT id FROM calendars WHERE account_id = ?)`, cur.ID, cur.ID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM accounts WHERE id = ?`, cur.ID); err != nil {
			return err
		}
		c.changed(tx, cur.ID)
		return c.st.Record(ctx, tx, store.Change{Kind: "account", Action: "delete", ID: cur.ID, Name: cur.Name,
			Details: map[string]any{"provider": cur.Provider, "identity": auditIdentity(cur.Provider, cur.Identity, cur.Config)}})
	})
}

const calendarCols = `c.id, c.account_id, a.name, a.slug, a.provider, c.provider_id, c.provider_name, c.display_name, COALESCE(c.alias, ''),
	c.description, c.color, c.color_override, c.timezone, c.timezone_override, c.access_role, c.capabilities, c.is_primary, c.removed, c.sync_enabled, c.visible,
	CASE WHEN c.policy_override = 1 THEN c.policy ELSE a.policy END, CASE WHEN c.policy_override = 1 THEN c.restrictions ELSE a.restrictions END, c.policy_override,
	c.publishing, c.created_at, c.updated_at, c.version, a.enabled,
	COALESCE(s.status, 'pending'), COALESCE(s.initial_done, 0), COALESCE(s.last_sync_at, 0), COALESCE(s.last_attempt_at, 0),
	COALESCE(s.last_full_sync_at, 0), COALESCE(s.next_sync_at, 0), COALESCE(s.failures, 0), COALESCE(s.last_error, ''),
	COALESCE(s.events_count, 0), COALESCE(s.last_duration_ms, 0)`

const calendarFrom = ` FROM calendars c JOIN accounts a ON a.id = c.account_id LEFT JOIN calendar_sync_state s ON s.calendar_id = c.id`

func scanCalendar(r interface{ Scan(...any) error }) (Calendar, error) {
	var c Calendar
	var caps, restr, pub, pol string
	var override bool
	var created, updated, lastSync, lastAttempt, lastFull, next int64
	err := r.Scan(&c.ID, &c.AccountID, &c.AccountName, &c.AccountSlug, &c.Provider, &c.ProviderID, &c.ProviderName, &c.DisplayName, &c.Alias,
		&c.Description, &c.ProviderColor, &c.ColorOverride, &c.ProviderTimezone, &c.TimezoneOverride, &c.AccessRole, &caps, &c.Primary, &c.Removed, &c.SyncEnabled, &c.Visible,
		&pol, &restr, &override, &pub, &created, &updated, &c.Version, &c.AccountActive,
		&c.Sync.Status, &c.Sync.InitialDone, &lastSync, &lastAttempt, &lastFull, &next, &c.Sync.Failures, &c.Sync.LastError,
		&c.Sync.Events, &c.Sync.LastDurationMS)
	if err != nil {
		return c, err
	}
	c.Policy = policy.Access(pol)
	c.PolicySource = PolicyFromAccount
	if override {
		c.PolicySource = PolicyFromCalendar
	}
	_ = json.Unmarshal([]byte(caps), &c.Capabilities)
	c.Restrictions, _ = policy.ParseRestrictions(restr)
	c.Publishing = defaultPublishing()
	_ = json.Unmarshal([]byte(pub), &c.Publishing)
	if c.Publishing.Events == nil {
		c.Publishing.Events = []string{}
	}
	if c.Publishing.Notifications.OffsetsMinutes == nil {
		c.Publishing.Notifications.OffsetsMinutes = []int{}
	}
	c.CreatedAt, c.UpdatedAt = sqlitedb.FromMillis(created), sqlitedb.FromMillis(updated)
	c.Sync.LastSyncAt, c.Sync.LastAttemptAt, c.Sync.LastFullSyncAt, c.Sync.NextSyncAt = millis(lastSync), millis(lastAttempt), millis(lastFull), millis(next)
	c.Name = c.DisplayName
	if c.Name == "" {
		c.Name = c.ProviderName
	}
	c.Timezone = cmp.Or(c.TimezoneOverride, c.ProviderTimezone)
	c.Color = c.ColorOverride
	if c.Color == "" {
		c.Color = c.ProviderColor
	}
	if c.Color == "" {
		c.Color = "#6366F1"
	}
	if !c.SyncEnabled || !c.AccountActive {
		c.Sync.Status = "disabled"
	}
	return c, nil
}

// CalendarFilter narrows Calendars.
type CalendarFilter struct {
	AccountID string
	// Active only: synchronized, listed and with an enabled account.
	Active bool
	IDs    []string
}

// reader reads rows: the database, or a transaction.
type reader interface {
	settings.Querier
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

// Calendars lists calendars.
func (c *Catalog) Calendars(ctx context.Context, f CalendarFilter) ([]Calendar, error) {
	return c.calendars(ctx, c.st.Read(), f)
}

func (c *Catalog) calendars(ctx context.Context, q reader, f CalendarFilter) ([]Calendar, error) {
	query := `SELECT ` + calendarCols + calendarFrom + ` WHERE 1 = 1`
	var args []any
	if f.AccountID != "" {
		query += ` AND c.account_id = ?`
		args = append(args, f.AccountID)
	}
	if f.Active {
		query += ` AND c.sync_enabled = 1 AND c.removed = 0 AND a.enabled = 1`
	}
	if len(f.IDs) > 0 {
		query += ` AND c.id IN (` + strings.TrimSuffix(strings.Repeat("?,", len(f.IDs)), ",") + `)`
		for _, id := range f.IDs {
			args = append(args, id)
		}
	}
	query += ` ORDER BY a.name, c.is_primary DESC, COALESCE(NULLIF(c.display_name, ''), c.provider_name), c.id`
	rows, err := q.QueryContext(ctx, query, args...)
	list, err := store.Collect(rows, err, func(r *sql.Rows) (Calendar, error) { return scanCalendar(r) })
	if err != nil {
		return nil, err
	}
	stale, err := staleAfter(ctx, q)
	if err != nil {
		return nil, err
	}
	for i := range list {
		list[i].Sync.Stale = isStale(list[i], stale)
	}
	return list, nil
}

func staleAfter(ctx context.Context, q settings.Querier) (time.Duration, error) {
	s, err := settings.Get[settings.Sync](ctx, q)
	return time.Duration(s.StaleMinutes) * time.Minute, err
}

func isStale(c Calendar, after time.Duration) bool {
	if !c.Active() {
		return false
	}
	return c.Sync.LastSyncAt.IsZero() && c.Sync.Failures > 0 || !c.Sync.LastSyncAt.IsZero() && time.Since(c.Sync.LastSyncAt) > after
}

// Calendar reads a calendar by ID or alias.
func (c *Catalog) Calendar(ctx context.Context, ref string) (Calendar, error) {
	return c.calendar(ctx, c.st.Read(), ref, `c.id = ?1 OR c.alias = ?1`)
}

// CalendarTx reads a calendar by ID, as stored in tx.
func (c *Catalog) CalendarTx(ctx context.Context, tx *sqlitedb.Tx, id string) (Calendar, error) {
	return c.calendar(ctx, tx, id, `c.id = ?1`)
}

func (c *Catalog) calendar(ctx context.Context, q settings.Querier, ref, where string) (Calendar, error) {
	cal, err := scanCalendar(q.QueryRowContext(ctx, `SELECT `+calendarCols+calendarFrom+` WHERE `+where, ref))
	if errors.Is(err, sql.ErrNoRows) {
		return cal, apperr.New(apperr.CodeNotFound, "calendar %q not found", ref)
	}
	if err != nil {
		return cal, err
	}
	stale, err := staleAfter(ctx, q)
	cal.Sync.Stale = isStale(cal, stale)
	return cal, err
}

// Discovered records what the provider lists for an account: new
// calendars follow the account's MCP policy and the clients' grants of the
// account, are unpublished and synchronized; calendars no longer listed are
// marked removed. It returns the IDs of new calendars.
func (c *Catalog) Discovered(ctx context.Context, accountID string, infos []provider.CalendarInfo) ([]string, error) {
	var added []string
	err := c.st.Tx(ctx, "calendars.discover", func(tx *sqlitedb.Tx) error {
		defaults, err := settings.Get[settings.Approvals](ctx, tx)
		if err != nil {
			return err
		}
		restr, _ := json.Marshal(defaults.DefaultRestrictions)
		pub, _ := json.Marshal(defaultPublishing())
		now := tx.NowMillis()
		seen := map[string]bool{}
		for _, in := range infos {
			seen[in.ProviderID] = true
			caps, _ := json.Marshal(in.Capabilities)
			var id string
			err := tx.QueryRowContext(ctx, `SELECT id FROM calendars WHERE account_id = ? AND provider_id = ?`, accountID, in.ProviderID).Scan(&id)
			if errors.Is(err, sql.ErrNoRows) {
				if id, err = ulid.NewPrefixed("cal"); err != nil {
					return err
				}
				alias, err := unique(ctx, tx, "calendars", "alias", Slugify(in.Name), id)
				if err != nil {
					return err
				}
				if _, err := tx.ExecContext(ctx, `INSERT INTO calendars (id, account_id, provider_id, provider_name, alias, description, color, timezone,
					access_role, capabilities, is_primary, sync_enabled, policy, restrictions, publishing, created_at, updated_at)
					VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 1, 'hidden', ?, ?, ?, ?)`,
					id, accountID, in.ProviderID, in.Name, alias, in.Description, in.Color, in.Timezone, in.AccessRole, string(caps), in.Primary,
					string(restr), string(pub), now, now); err != nil {
					return err
				}
				if _, err := tx.ExecContext(ctx, `INSERT INTO calendar_sync_state (calendar_id, request) VALUES (?, 1)`, id); err != nil {
					return err
				}
				added = append(added, id)
				if err := c.st.Notify(ctx, tx, store.Change{Kind: "calendar", Action: "create", ID: id}); err != nil {
					return err
				}
				continue
			} else if err != nil {
				return err
			}
			ok, err := store.Changed(ctx, tx, `UPDATE calendars SET provider_name = ?, description = ?, color = ?, timezone = ?, access_role = ?,
				capabilities = ?, is_primary = ?, removed = 0, updated_at = ?, version = version + 1
				WHERE id = ? AND (provider_name != ? OR description != ? OR color != ? OR timezone != ? OR access_role != ? OR capabilities != ?
				OR is_primary != ? OR removed != 0)`,
				in.Name, in.Description, in.Color, in.Timezone, in.AccessRole, string(caps), in.Primary, now,
				id, in.Name, in.Description, in.Color, in.Timezone, in.AccessRole, string(caps), in.Primary)
			if err != nil {
				return err
			}
			if ok {
				if err := c.st.Notify(ctx, tx, store.Change{Kind: "calendar", Action: "update", ID: id}); err != nil {
					return err
				}
			}
		}
		rows, err := tx.QueryContext(ctx, `SELECT id, provider_id FROM calendars WHERE account_id = ? AND removed = 0`, accountID)
		gone, err := store.Collect(rows, err, func(r *sql.Rows) ([2]string, error) {
			var v [2]string
			return v, r.Scan(&v[0], &v[1])
		})
		if err != nil {
			return err
		}
		for _, g := range gone {
			if seen[g[1]] {
				continue
			}
			if _, err := tx.ExecContext(ctx, `UPDATE calendars SET removed = 1, updated_at = ?, version = version + 1 WHERE id = ?`, now, g[0]); err != nil {
				return err
			}
			if err := c.st.Record(ctx, tx, store.Change{Kind: "calendar", Action: "removed", ID: g[0],
				Details: map[string]any{"reason": "the provider no longer lists the calendar"}}); err != nil {
				return err
			}
		}
		c.changed(tx, accountID)
		return nil
	})
	return added, err
}

// CalendarUpdate is what administrators set on a calendar.
type CalendarUpdate struct {
	DisplayName      string `json:"display_name" maxLength:"200"`
	Alias            string `json:"alias" maxLength:"63" doc:"Lowercase letters, digits, - and _"`
	ColorOverride    string `json:"color_override" doc:"#rrggbb, or empty for the provider's color"`
	TimezoneOverride string `json:"timezone_override" doc:"IANA zone, or empty for the provider's"`
	SyncEnabled      bool   `json:"sync_enabled"`
	Visible          bool   `json:"visible"`
	// PolicySource "account" makes the calendar follow its account's policy
	// and restrictions, ignoring Policy and Restrictions; "calendar" (also
	// when empty) sets its own.
	PolicySource string              `json:"policy_source,omitempty" enum:"account,calendar" doc:"account: follow the account's policy and restrictions (policy and restrictions are then ignored); calendar, the default: use the ones given"`
	Policy       policy.Access       `json:"policy,omitempty" enum:"hidden,availability_only,read_only,approval_required,auto_approve"`
	Restrictions policy.Restrictions `json:"restrictions"`
	Publishing   Publishing          `json:"publishing"`
}

// Where a calendar's policy comes from.
const (
	PolicyFromAccount  = "account"
	PolicyFromCalendar = "calendar"
)

var colorRe = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

// Validate checks an update.
func (u *CalendarUpdate) Validate() error {
	var v apperr.Validation
	u.Alias = strings.TrimSpace(u.Alias)
	v.Check(ValidSlug(u.Alias), "alias", "must be 1-63 lowercase letters, digits, - or _, starting with a letter or digit")
	v.Check(u.ColorOverride == "" || colorRe.MatchString(u.ColorOverride), "color_override", "must be #rrggbb")
	u.TimezoneOverride = strings.TrimSpace(u.TimezoneOverride)
	if u.TimezoneOverride != "" {
		_, err := time.LoadLocation(u.TimezoneOverride)
		v.Check(err == nil, "timezone_override", "%q is not an IANA time zone such as Europe/Vilnius", u.TimezoneOverride)
	}
	if u.PolicySource == "" {
		u.PolicySource = PolicyFromCalendar
	}
	v.Check(u.PolicySource == PolicyFromAccount || u.PolicySource == PolicyFromCalendar, "policy_source", "must be account or calendar")
	if u.PolicySource == PolicyFromCalendar {
		v.Check(u.Policy.Valid(), "policy", "must be one of %v", policy.Levels)
		if err := u.Restrictions.Validate(); err != nil {
			v.Check(false, "restrictions", "%s", err.Error())
		}
	}
	v.Check(PrivacyRank(u.Publishing.Privacy) >= 0, "publishing.privacy", "must be busy, basic or full")
	for _, e := range u.Publishing.Events {
		v.Check(slices.Contains(EventActions, e), "publishing.events", "%q is not one of %v", e, EventActions)
	}
	for _, m := range u.Publishing.Notifications.OffsetsMinutes {
		v.Check(m > 0 && m <= 7*24*60, "publishing.notifications.offsets_minutes", "must be between 1 and 10080 minutes")
	}
	v.Check(len(u.Publishing.Notifications.OffsetsMinutes) <= 5, "publishing.notifications.offsets_minutes", "at most 5 offsets")
	if u.Publishing.Events == nil {
		u.Publishing.Events = []string{}
	}
	if u.Publishing.Notifications.OffsetsMinutes == nil {
		u.Publishing.Notifications.OffsetsMinutes = []int{}
	}
	if u.Restrictions.HiddenFields == nil {
		u.Restrictions.HiddenFields = []string{}
	}
	slices.Sort(u.Publishing.Notifications.OffsetsMinutes)
	u.Publishing.Notifications.OffsetsMinutes = slices.Compact(u.Publishing.Notifications.OffsetsMinutes)
	return v.Err()
}

// UpdateCalendar changes a calendar's configuration; check sees the current
// one (for If-Match).
func (c *Catalog) UpdateCalendar(ctx context.Context, ref string, in CalendarUpdate, check func(Calendar) error) (Calendar, error) {
	cur, err := c.Calendar(ctx, ref)
	if err != nil {
		return cur, err
	}
	if check != nil {
		if err := check(cur); err != nil {
			return cur, err
		}
	}
	if err := in.Validate(); err != nil {
		return cur, err
	}
	var next Calendar
	err = c.st.Tx(ctx, "calendar.update", func(tx *sqlitedb.Tx) error {
		var taken int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM calendars WHERE alias = ? AND id != ?`, in.Alias, cur.ID).Scan(&taken); err != nil {
			return err
		}
		if taken > 0 {
			return apperr.New(apperr.CodeConflict, "the alias %q is used by another calendar", in.Alias)
		}
		restr, _ := json.Marshal(in.Restrictions)
		pub, _ := json.Marshal(in.Publishing)
		// Following the account keeps the calendar's own policy stored, unused.
		own := in.PolicySource == PolicyFromCalendar
		ok, err := store.Changed(ctx, tx, `UPDATE calendars SET display_name = ?, alias = ?, color_override = ?, timezone_override = ?, sync_enabled = ?,
			visible = ?, policy_override = ?, policy = CASE WHEN ? THEN ? ELSE policy END, restrictions = CASE WHEN ? THEN ? ELSE restrictions END,
			publishing = ?, updated_at = ?, version = version + 1 WHERE id = ? AND version = ?`,
			strings.TrimSpace(in.DisplayName), in.Alias, in.ColorOverride, in.TimezoneOverride, in.SyncEnabled, in.Visible, own, own, string(in.Policy), own, string(restr),
			string(pub), tx.NowMillis(), cur.ID, cur.Version)
		if err != nil {
			return err
		}
		if !ok {
			return apperr.New(apperr.CodeConflict, "the calendar changed meanwhile; reload and try again")
		}
		if in.SyncEnabled && !cur.SyncEnabled {
			if _, err := tx.ExecContext(ctx, `INSERT INTO calendar_sync_state (calendar_id, request) VALUES (?, 1)
				ON CONFLICT (calendar_id) DO UPDATE SET request = 1, next_sync_at = 0`, cur.ID); err != nil {
				return err
			}
		}
		details := map[string]any{}
		if cur.PolicySource != in.PolicySource {
			details["policy_source"] = map[string]any{"from": cur.PolicySource, "to": in.PolicySource}
		}
		if own && cur.Policy != in.Policy {
			details["policy"] = map[string]any{"from": cur.Policy, "to": in.Policy}
		}
		if cur.Alias != in.Alias {
			details["alias"] = map[string]any{"from": cur.Alias, "to": in.Alias}
		}
		if own && !jsonEqual(cur.Restrictions, in.Restrictions) {
			details["restrictions"] = in.Restrictions
		}
		if !jsonEqual(cur.Publishing, in.Publishing) {
			details["publishing"] = in.Publishing
		}
		if cur.SyncEnabled != in.SyncEnabled {
			details["sync_enabled"] = in.SyncEnabled
		}
		c.changed(tx, cur.AccountID)
		if err := c.st.Record(ctx, tx, store.Change{Kind: "calendar", Action: "update", ID: cur.ID, Name: in.Alias, Version: cur.Version + 1, Details: details}); err != nil {
			return err
		}
		next, err = c.CalendarTx(ctx, tx, cur.ID)
		return err
	})
	if err != nil {
		return cur, err
	}
	return next, nil
}

// AccountPolicy is the MCP policy and restrictions of every calendar of an
// account that does not override them, including calendars found later.
type AccountPolicy struct {
	Policy       policy.Access       `json:"policy" enum:"hidden,availability_only,read_only,approval_required,auto_approve"`
	Restrictions policy.Restrictions `json:"restrictions"`
}

// Validate checks a policy.
func (p *AccountPolicy) Validate() error {
	var v apperr.Validation
	v.Check(p.Policy.Valid(), "policy", "must be one of %v", policy.Levels)
	if err := p.Restrictions.Validate(); err != nil {
		v.Check(false, "restrictions", "%s", err.Error())
	}
	if p.Restrictions.HiddenFields == nil {
		p.Restrictions.HiddenFields = []string{}
	}
	return v.Err()
}

// PolicyChange is a calendar whose effective policy level changed, with the
// level it had.
type PolicyChange struct {
	Calendar Calendar
	From     policy.Access
}

// UpdateAccountPolicy sets an account's policy and restrictions; check sees
// the current account (for If-Match). It returns the calendars that follow
// the account and whose policy level changed.
func (c *Catalog) UpdateAccountPolicy(ctx context.Context, ref string, in AccountPolicy, check func(Account) error) (Account, []PolicyChange, error) {
	cur, err := c.Account(ctx, ref)
	if err != nil {
		return cur, nil, err
	}
	if check != nil {
		if err := check(cur); err != nil {
			return cur, nil, err
		}
	}
	if err := in.Validate(); err != nil {
		return cur, nil, err
	}
	before, err := c.Calendars(ctx, CalendarFilter{AccountID: cur.ID})
	if err != nil {
		return cur, nil, err
	}
	var (
		acc   Account
		after []Calendar
	)
	err = c.st.Tx(ctx, "account.policy", func(tx *sqlitedb.Tx) error {
		restr, _ := json.Marshal(in.Restrictions)
		ok, err := store.Changed(ctx, tx, `UPDATE accounts SET policy = ?, restrictions = ?, updated_at = ?, version = version + 1 WHERE id = ? AND version = ?`,
			string(in.Policy), string(restr), tx.NowMillis(), cur.ID, cur.Version)
		if err != nil {
			return err
		}
		if !ok {
			return apperr.New(apperr.CodeConflict, "the account changed meanwhile; reload and try again")
		}
		details := map[string]any{}
		if cur.Policy != in.Policy {
			details["policy"] = map[string]any{"from": cur.Policy, "to": in.Policy}
		}
		if !jsonEqual(cur.Restrictions, in.Restrictions) {
			details["restrictions"] = in.Restrictions
		}
		c.changed(tx, cur.ID)
		if err := c.st.Record(ctx, tx, store.Change{Kind: "account", Action: "policy", ID: cur.ID, Name: cur.Name, Version: cur.Version + 1, Details: details}); err != nil {
			return err
		}
		if after, err = c.calendars(ctx, tx, CalendarFilter{AccountID: cur.ID}); err != nil {
			return err
		}
		acc, err = c.account(ctx, tx, cur.ID)
		return err
	})
	if err != nil {
		return cur, nil, err
	}
	was := map[string]policy.Access{}
	for _, cal := range before {
		was[cal.ID] = cal.Policy
	}
	var changed []PolicyChange
	for _, cal := range after {
		if from, ok := was[cal.ID]; ok && from != cal.Policy {
			changed = append(changed, PolicyChange{Calendar: cal, From: from})
		}
	}
	return acc, changed, nil
}

func jsonEqual(a, b any) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return string(x) == string(y)
}

// RequestSync asks for a calendar's synchronization now.
func (c *Catalog) RequestSync(ctx context.Context, calendarID string) error {
	return c.st.Tx(ctx, "calendar.sync-request", func(tx *sqlitedb.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO calendar_sync_state (calendar_id, request) VALUES (?, 1)
			ON CONFLICT (calendar_id) DO UPDATE SET request = 1`, calendarID)
		return err
	})
}
