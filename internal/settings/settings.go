// Package settings holds what administrators configure while Chronicle runs:
// one JSON document per section, with a section's secret sealed apart and
// never returned.
package settings

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/aurimasniekis/go-pulse/pkg/pulse"
	"github.com/nats-io/jwt/v2"

	"github.com/aurimasniekis/go-x/apperr"
	"github.com/aurimasniekis/go-x/sqlitedb"

	"github.com/aurimasniekis/go-chronicle/internal/calendar"
	"github.com/aurimasniekis/go-chronicle/internal/policy"
	"github.com/aurimasniekis/go-chronicle/internal/store"
)

// General are the defaults for people and scheduling.
type General struct {
	ServiceName      string   `json:"service_name" maxLength:"100"`
	Timezone         string   `json:"timezone" doc:"IANA zone of the owner, the default for display, availability and agendas"`
	DateFormat       string   `json:"date_format" enum:"iso,eu,us" doc:"iso: 2026-03-12; eu: 12/03/2026; us: 03/12/2026"`
	TimeFormat       string   `json:"time_format" enum:"24h,12h"`
	WeekStart        string   `json:"week_start" enum:"monday,sunday,saturday"`
	DefaultView      string   `json:"default_view" enum:"week,agenda"`
	WorkingDays      []string `json:"working_days" doc:"Days of the working week, such as monday"`
	WorkdayStart     string   `json:"workday_start" pattern:"^([01][0-9]|2[0-3]):[0-5][0-9]$" doc:"HH:MM"`
	WorkdayEnd       string   `json:"workday_end" pattern:"^([01][0-9]|2[0-4]):[0-5][0-9]$" doc:"HH:MM"`
	MeetingMinutes   int      `json:"meeting_minutes" minimum:"5" maximum:"1440" doc:"Default meeting length"`
	BufferMinutes    int      `json:"buffer_minutes" minimum:"0" maximum:"240" doc:"Default free time kept before and after meetings"`
	ProposalLinkBase string   `json:"-"`
}

// Sync is how calendars are kept up to date.
type Sync struct {
	IntervalMinutes       int  `json:"interval_minutes" minimum:"1" maximum:"1440" doc:"How often each calendar is synchronized"`
	HistoryDays           int  `json:"history_days" minimum:"0" maximum:"3650" doc:"How far back events are kept"`
	FutureDays            int  `json:"future_days" minimum:"7" maximum:"3650" doc:"How far ahead recurring events are expanded"`
	ReconcileHours        int  `json:"reconcile_hours" minimum:"1" maximum:"720" doc:"How often a full resynchronization checks for missed changes"`
	Concurrency           int  `json:"concurrency" minimum:"1" maximum:"16" doc:"Calendars synchronized at once"`
	StaleMinutes          int  `json:"stale_minutes" minimum:"5" maximum:"10080" doc:"After how long without a successful sync data is reported stale"`
	MaxBackoffMinutes     int  `json:"max_backoff_minutes" minimum:"1" maximum:"1440" doc:"Longest wait between retries of a failing calendar"`
	PublishInitialHistory bool `json:"publish_initial_history" doc:"Publish created events for everything found by a calendar's first synchronization (normally only a baseline is taken)"`
}

// Approvals are the defaults of the approval workflow.
type Approvals struct {
	ExpireHours int `json:"expire_hours" minimum:"0" maximum:"8760" doc:"Pending proposals expire after this many hours; 0: never"`
	// ExpirePast expires a proposal once the event it would create or move
	// has started.
	ExpirePast bool `json:"expire_past" doc:"Expire proposals whose event would already have started"`
	// IncludePendingInAvailability counts pending proposals as busy time
	// when clients ask for availability.
	IncludePendingInAvailability bool                `json:"include_pending_in_availability"`
	DefaultRestrictions          policy.Restrictions `json:"default_restrictions" doc:"Restrictions of newly connected accounts, which their calendars follow"`
}

// Retention says how long history is kept.
type Retention struct {
	ProposalsDays  int `json:"proposals_days" minimum:"0" doc:"Decided proposals are deleted after this many days; 0: never"`
	AuditDays      int `json:"audit_days" minimum:"0" doc:"Audit events are deleted after this many days; 0: never"`
	DeliveriesDays int `json:"deliveries_days" minimum:"0" doc:"Webhook deliveries and published events are deleted after this many days; 0: never"`
	RequestsDays   int `json:"requests_days" minimum:"0" doc:"The MCP request log is kept this many days; 0: never deleted"`
	DeletedDays    int `json:"deleted_events_days" minimum:"0" doc:"Events of calendars no longer synchronized (turned off, or gone at the provider) are kept this many days after the last synchronization; 0: always"`
}

// Pulse is the connection to the event bus.
type Pulse struct {
	Enabled bool   `json:"enabled"`
	URL     string `json:"url" doc:"NATS URL of Pulse, such as tls://pulse.example.com:4222"`
	// Prefix starts every subject: evt.chronicle by default.
	Prefix string `json:"prefix" doc:"Subject prefix of published events"`
	// ProposalEvents publishes the life of proposals.
	ProposalEvents bool `json:"proposal_events" doc:"Publish proposal created, decided and applied events"`
	// SystemEvents publishes sync failures, recoveries and policy changes.
	SystemEvents bool `json:"system_events" doc:"Publish calendar and account health and policy changes"`
	// CA is Pulse's certificate authority when it is not publicly trusted.
	CA               string `json:"ca,omitempty" maxLength:"16384" doc:"PEM certificate of Pulse's CA, when it is not publicly trusted"`
	Credentials      string `json:"credentials,omitempty" writeOnly:"true" maxLength:"16384" doc:"A NATS .creds file for Chronicle; leave out to keep the stored one"`
	ClearCredentials bool   `json:"clear_credentials,omitempty" writeOnly:"true" doc:"Remove the stored credentials"`
	HasCredentials   bool   `json:"has_credentials" readOnly:"true" doc:"Credentials are stored"`
	// Managed lists the fields the configuration sets; they are shown with
	// their effective values and cannot be changed through the API.
	Managed []string `json:"managed_fields,omitempty" readOnly:"true" doc:"Fields set by the server's configuration (enabled, url, prefix, ca, credentials): shown as effective, read-only"`
}

// DefaultGoogleClient names the Google OAuth client of the google section
// (google.client_id in the configuration): the client of every account
// connected before there could be several.
const DefaultGoogleClient = "default"

// Google is the OAuth client Chronicle uses to connect Google accounts.
type Google struct {
	ClientID          string `json:"client_id" maxLength:"512"`
	ClientSecret      string `json:"client_secret,omitempty" writeOnly:"true" maxLength:"512" doc:"Leave out to keep the stored one"`
	ClearClientSecret bool   `json:"clear_client_secret,omitempty" writeOnly:"true"`
	HasClientSecret   bool   `json:"has_client_secret" readOnly:"true"`
	// Write asks for permission to change events; without it Chronicle can
	// only read Google calendars.
	Write bool `json:"write" doc:"Ask Google for permission to change events (calendar.events); off: read-only access"`
	// Push asks Google to notify Chronicle of changes, so they sync at once
	// rather than at the next poll. Google delivers only to https URLs with a
	// valid certificate, so it needs Chronicle's public URL to be https.
	Push bool `json:"push" doc:"Ask Google to notify Chronicle of changes (needs an https public URL); polling continues as a safety net"`
	// Managed lists the fields the configuration sets; they are shown with
	// their effective values and cannot be changed through the API.
	Managed []string `json:"managed_fields,omitempty" readOnly:"true" doc:"Fields set by the server's configuration (client_id, client_secret): shown as effective, read-only"`
}

// CalDAV are the network rules of CalDAV accounts.
type CalDAV struct {
	// AllowedNetworks lists private ranges CalDAV servers may be in, such
	// as a Radicale on the same host. Public addresses are always allowed.
	AllowedNetworks []string `json:"allowed_networks" doc:"Private address ranges CalDAV servers may use, such as 127.0.0.1/32 or 10.0.0.0/8"`
	TimeoutSeconds  int      `json:"timeout_seconds" minimum:"5" maximum:"300"`
	// AllowHTTP allows plain http, which sends the password unencrypted:
	// only for a server on a trusted network.
	AllowHTTP bool `json:"allow_http" doc:"Allow plain http:// CalDAV URLs (passwords travel unencrypted; only on a trusted network)"`
}

// Webhooks are the network rules of outbound webhooks.
type Webhooks struct {
	AllowedNetworks []string `json:"allowed_networks" doc:"Private address ranges webhook destinations may use"`
	AllowHTTP       bool     `json:"allow_http" doc:"Allow plain http:// webhook URLs"`
}

// Section is a settings section type.
type Section interface {
	General | Sync | Approvals | Retention | Pulse | Google | CalDAV | Webhooks
}

// Name is the stored name of a section type.
func Name[T Section]() string {
	var v T
	switch any(v).(type) {
	case General:
		return "general"
	case Sync:
		return "sync"
	case Approvals:
		return "approvals"
	case Retention:
		return "retention"
	case Pulse:
		return "pulse"
	case Google:
		return "google"
	case CalDAV:
		return "caldav"
	}
	return "webhooks"
}

// Default returns the values of a new installation.
func Default[T Section]() T {
	var v T
	switch p := any(&v).(type) {
	case *General:
		*p = General{ServiceName: "Chronicle", Timezone: ServerZone(), DateFormat: "iso", TimeFormat: "24h", WeekStart: "monday",
			DefaultView: "week", WorkingDays: []string{"monday", "tuesday", "wednesday", "thursday", "friday"},
			WorkdayStart: "09:00", WorkdayEnd: "17:00", MeetingMinutes: 30, BufferMinutes: 0}
	case *Sync:
		*p = Sync{IntervalMinutes: 5, HistoryDays: 90, FutureDays: 365, ReconcileHours: 24, Concurrency: 4, StaleMinutes: 30, MaxBackoffMinutes: 60}
	case *Approvals:
		*p = Approvals{ExpireHours: 72, ExpirePast: true, IncludePendingInAvailability: false, DefaultRestrictions: policy.DefaultRestrictions()}
	case *Retention:
		*p = Retention{ProposalsDays: 180, AuditDays: 365, DeliveriesDays: 30, RequestsDays: 30, DeletedDays: 30}
	case *Pulse:
		*p = Pulse{URL: "nats://127.0.0.1:4222", Prefix: "evt.chronicle", ProposalEvents: true, SystemEvents: true}
	case *Google:
		*p = Google{Write: true, Push: true}
	case *CalDAV:
		*p = CalDAV{AllowedNetworks: []string{}, TimeoutSeconds: 30}
	case *Webhooks:
		*p = Webhooks{AllowedNetworks: []string{}}
	}
	return v
}

// Querier reads settings, inside or outside a transaction.
type Querier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// Get reads a section.
func Get[T Section](ctx context.Context, q Querier) (T, error) {
	v := Default[T]()
	var raw string
	var secret bool
	err := q.QueryRowContext(ctx, `SELECT value, secret IS NOT NULL FROM settings WHERE section = ?`, Name[T]()).Scan(&raw, &secret)
	if errors.Is(err, sql.ErrNoRows) {
		return v, nil
	}
	if err != nil {
		return v, err
	}
	if err := json.Unmarshal([]byte(raw), &v); err != nil {
		return v, err
	}
	switch p := any(&v).(type) {
	case *Pulse:
		p.Credentials, p.ClearCredentials, p.HasCredentials = "", false, secret
	case *Google:
		p.ClientSecret, p.ClearClientSecret, p.HasClientSecret = "", false, secret
	case *Approvals:
		if err := p.DefaultRestrictions.Validate(); err != nil {
			p.DefaultRestrictions = policy.DefaultRestrictions()
		}
	}
	return v, nil
}

// sealContext binds a section's secret to the section.
func sealContext(section string) []byte { return []byte("settings:" + section) }

// Secret returns the stored secret of a section, or "".
func Secret[T Section](ctx context.Context, st *store.Store) (string, error) {
	var sealed []byte
	err := st.Read().QueryRowContext(ctx, `SELECT secret FROM settings WHERE section = ?`, Name[T]()).Scan(&sealed)
	if errors.Is(err, sql.ErrNoRows) || err == nil && len(sealed) == 0 {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	plain, err := st.Keys.Open(store.KeySecret, sealContext(Name[T]()), sealed)
	return string(plain), err
}

// Put replaces a section. check sees the current value in the same
// transaction.
func Put[T Section](ctx context.Context, st *store.Store, v T, check func(T) error) (T, error) {
	if err := validate(v); err != nil {
		return v, err
	}
	var secret []byte
	clear := false
	newSecret := ""
	switch p := any(&v).(type) {
	case *Pulse:
		newSecret, clear = p.Credentials, p.ClearCredentials
		p.Credentials, p.ClearCredentials, p.HasCredentials = "", false, false
		p.Managed = nil
	case *Google:
		newSecret, clear = strings.TrimSpace(p.ClientSecret), p.ClearClientSecret
		p.ClientSecret, p.ClearClientSecret, p.HasClientSecret = "", false, false
		p.ClientID = strings.TrimSpace(p.ClientID)
		p.Managed = nil
	}
	if newSecret != "" {
		sealed, err := st.Keys.Seal(store.KeySecret, sealContext(Name[T]()), []byte(newSecret))
		if err != nil {
			return v, err
		}
		secret = sealed
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return v, err
	}
	err = st.Tx(ctx, "settings.put", func(tx *sqlitedb.Tx) error {
		cur, err := Get[T](ctx, tx)
		if err != nil {
			return err
		}
		if check != nil {
			if err := check(cur); err != nil {
				return err
			}
		}
		if err := defaultClientIDFree(ctx, tx, st, any(v), any(cur)); err != nil {
			return err
		}
		if err := defaultSecretKept(ctx, tx, any(cur), clear); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO settings (section, value, updated_at) VALUES (?, ?, ?)
			ON CONFLICT (section) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`, Name[T](), string(raw), tx.NowMillis()); err != nil {
			return err
		}
		if secret != nil || clear {
			if _, err := tx.ExecContext(ctx, `UPDATE settings SET secret = ? WHERE section = ?`, secret, Name[T]()); err != nil {
				return err
			}
		}
		details := map[string]any{}
		if secret != nil {
			details["secret"] = "replaced"
		} else if clear {
			details["secret"] = "removed"
		}
		return st.Record(ctx, tx, store.Change{Kind: "settings", Action: "update", ID: Name[T](), Name: Name[T](), Details: details})
	})
	if err != nil {
		return v, err
	}
	return Get[T](ctx, st.Read())
}

// defaultClientIDFree refuses a new client_id for the default client that
// another Google client already has: one Google client has one name. It
// runs in the write transaction.
func defaultClientIDFree(ctx context.Context, q Querier, st *store.Store, next, cur any) error {
	g, ok := next.(Google)
	if !ok || g.ClientID == "" || g.ClientID == cur.(Google).ClientID {
		return nil
	}
	owner, err := clientIDOwner(ctx, q, st, g.ClientID, DefaultGoogleClient)
	if err != nil || owner == "" {
		return err
	}
	return apperr.New(apperr.CodeInvalid, "client_id: already used by the Google client %q; one Google client has one name", owner)
}

// defaultSecretKept refuses to clear the stored secret of the default client
// while accounts use it, as for the stored clients: their refresh tokens work
// only with that client. It runs in the write transaction.
func defaultSecretKept(ctx context.Context, q Querier, cur any, clearing bool) error {
	g, ok := cur.(Google)
	if !ok || !clearing || !g.HasClientSecret {
		return nil
	}
	n, err := accountsUsing(ctx, q, DefaultGoogleClient)
	if err != nil || n == 0 {
		return err
	}
	return apperr.New(apperr.CodeConflict, "client_secret cannot be cleared: %d account(s) use the default Google client; give a new secret instead", n)
}

// GoogleResetAllowed refuses to reset the google section (which removes the
// default client's stored secret and client_id) while accounts use the
// default client. It runs in the write transaction of the reset.
func GoogleResetAllowed(ctx context.Context, q Querier) error {
	cur, err := Get[Google](ctx, q)
	if err != nil {
		return err
	}
	return defaultSecretKept(ctx, q, cur, true)
}

// credsProblem says what is wrong with a .creds file for Pulse, or "".
func credsProblem(creds string) string {
	if _, err := jwt.ParseDecoratedJWT([]byte(creds)); err != nil || !strings.Contains(creds, "-----BEGIN NATS USER JWT-----") {
		return "must be a NATS .creds file, with the user's JWT and NKEY seed"
	}
	if _, err := jwt.ParseDecoratedNKey([]byte(creds)); err != nil {
		return "has no user NKEY seed; paste the whole .creds file"
	}
	if _, err := pulse.ClientIDFromCreds([]byte(creds)); err != nil {
		return "is not one Pulse issued: its user JWT has no pulse-client tag"
	}
	return ""
}

//nolint:gochecknoglobals // read-only table
var weekdays = []string{"monday", "tuesday", "wednesday", "thursday", "friday", "saturday", "sunday"}

func validate(in any) error {
	var v apperr.Validation
	switch s := in.(type) {
	case General:
		_, err := calendar.LoadLocation(s.Timezone)
		v.Check(err == nil && s.Timezone != "", "timezone", "%q is not an IANA time zone such as Europe/Vilnius", s.Timezone)
		for _, d := range s.WorkingDays {
			v.Check(slices.Contains(weekdays, d), "working_days", "%q is not a weekday", d)
		}
		v.Check(s.WorkdayStart < s.WorkdayEnd, "workday_end", "must be after workday_start")
		v.Check(strings.TrimSpace(s.ServiceName) != "", "service_name", "must not be empty")
	case Sync:
		v.Check(s.StaleMinutes >= s.IntervalMinutes, "stale_minutes", "must be at least the sync interval")
	case Approvals:
		if err := s.DefaultRestrictions.Validate(); err != nil {
			v.Check(false, "default_restrictions", "%s", err.Error())
		}
	case Pulse:
		u, err := url.Parse(s.URL)
		v.Check(!s.Enabled || err == nil && (u.Scheme == "nats" || u.Scheme == "tls" || u.Scheme == "ws" || u.Scheme == "wss") && u.Host != "" && u.User == nil,
			"url", "must be a URL such as nats://pulse.example.com:4222, without a password")
		v.Check(validPrefix(s.Prefix), "prefix", "must be two or more lowercase subject tokens such as evt.chronicle, without wildcards")
		if s.Credentials != "" {
			v.Check(credsProblem(s.Credentials) == "", "credentials", "%s", credsProblem(s.Credentials))
		}
		v.Check(s.Credentials == "" || !s.ClearCredentials, "clear_credentials", "give new credentials or remove them, not both")
		v.Check(s.CA == "" || strings.Contains(s.CA, "-----BEGIN CERTIFICATE-----"), "ca", "must be a PEM certificate")
	case Google:
		v.Check(s.ClientSecret == "" || !s.ClearClientSecret, "clear_client_secret", "give a new secret or remove it, not both")
		v.Check(s.ClientID == "" || strings.HasSuffix(strings.TrimSpace(s.ClientID), ".apps.googleusercontent.com"), "client_id",
			"must be an OAuth client ID ending in .apps.googleusercontent.com")
	case CalDAV:
		for _, n := range s.AllowedNetworks {
			v.Check(validPrefixCIDR(n), "allowed_networks", "%q is not a range such as 10.0.0.0/8", n)
		}
	case Webhooks:
		for _, n := range s.AllowedNetworks {
			v.Check(validPrefixCIDR(n), "allowed_networks", "%q is not a range such as 10.0.0.0/8", n)
		}
	}
	return v.Err()
}

// validPrefix checks a Pulse subject prefix: lowercase tokens without
// wildcards, at least two (evt.<domain>).
func validPrefix(p string) bool {
	tokens := strings.Split(p, ".")
	if len(tokens) < 2 {
		return false
	}
	for _, t := range tokens {
		if t == "" {
			return false
		}
		for _, r := range t {
			if !tokenRune(r) {
				return false
			}
		}
	}
	return true
}

// Zone returns the configured zone of General, UTC if it is invalid.
func (g General) Zone() *time.Location {
	loc, err := calendar.LoadLocation(g.Timezone)
	if err != nil {
		return time.UTC
	}
	return loc
}

func validPrefixCIDR(s string) bool {
	_, err := netip.ParsePrefix(s)
	return err == nil
}

// tokenRune reports whether r may appear in a subject token.
func tokenRune(r rune) bool {
	return r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '_' || r == '-'
}
