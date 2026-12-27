// Package clients manages MCP clients: the agents that reach Chronicle's
// tools with a bearer token. A client sees a calendar only through a grant,
// and what it may do there is the lower of the grant and the calendar's
// policy (package policy). Clients are not people: they never hold user
// permissions and can never decide proposals.
package clients

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"maps"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/aurimasniekis/go-x/apperr"
	"github.com/aurimasniekis/go-x/auth/sqlstore"
	"github.com/aurimasniekis/go-x/auth/token"
	"github.com/aurimasniekis/go-x/humakit"
	"github.com/aurimasniekis/go-x/sqlitedb"
	"github.com/aurimasniekis/go-x/ulid"

	"github.com/aurimasniekis/go-chronicle/internal/catalog"
	"github.com/aurimasniekis/go-chronicle/internal/policy"
	"github.com/aurimasniekis/go-chronicle/internal/store"
)

// Grant gives a client access to one calendar.
type Grant struct {
	CalendarID string       `json:"calendar_id"`
	Calendar   string       `json:"calendar" doc:"Alias of the calendar"`
	Access     policy.Grant `json:"access" enum:"none,availability,read,propose,write" doc:"none keeps the calendar from the client although its account is granted"`
	// Effective is the access the client really has: the lower of the
	// grant and the calendar's policy, read-only where Chronicle cannot
	// write, hidden for calendars that are not synchronized.
	Effective policy.Access `json:"effective" enum:"hidden,availability_only,read_only,approval_required,auto_approve"`
}

// AccountGrant is what a client is given for every calendar of an account
// that has no grant of its own.
type AccountGrant struct {
	AccountID string       `json:"account_id"`
	Account   string       `json:"account" doc:"Slug of the account"`
	Access    policy.Grant `json:"access" enum:"availability,read,propose,write"`
}

// Client is an MCP client.
type Client struct {
	ID            string    `json:"id"`
	Slug          string    `json:"slug"`
	Name          string    `json:"name"`
	Description   string    `json:"description"`
	Enabled       bool      `json:"enabled"`
	Tools         []string  `json:"tools" doc:"Tools the client may call; empty: all"`
	RatePerMinute int       `json:"rate_per_minute"`
	ExpiresAt     time.Time `json:"expires_at,omitzero"`
	LastUsedAt    time.Time `json:"last_used_at,omitzero"`
	RequestCount  int64     `json:"request_count"`
	Grants        []Grant   `json:"grants" doc:"Grants of single calendars; they override the account grants"`
	// AccountGrants apply to every calendar of an account without a grant
	// of its own, those discovered later included.
	AccountGrants []AccountGrant `json:"account_grants"`
	Tokens        []Token        `json:"tokens"`
	CreatedBy     string         `json:"created_by" doc:"ID of the user who created it, an API token's owner included; empty when unknown. It is turned off when that account is disabled or deleted."`
	CreatedByName string         `json:"created_by_name" doc:"Username of the creator; empty when unknown or the account is deleted"`
	CreatedAt     time.Time      `json:"created_at"`
	UpdatedAt     time.Time      `json:"updated_at"`
	Version       int64          `json:"version"`
	// ETag is the tag to send as If-Match when changing this version.
	humakit.ETagField

	// tokenID is set by Authenticate.
	tokenID string
}

// TokenID is the ID of the token the client authenticated with.
func (c Client) TokenID() string { return c.tokenID }

// VersionOf is the ETag source.
func (c Client) VersionOf() any { return c.Version }

// Token is an issued client token, never its secret.
type Token struct {
	ID         string    `json:"id"`
	Name       string    `json:"name"`
	Hint       string    `json:"hint"`
	CreatedAt  time.Time `json:"created_at"`
	ExpiresAt  time.Time `json:"expires_at,omitzero"`
	LastUsedAt time.Time `json:"last_used_at,omitzero"`
}

// Input creates or changes a client.
type Input struct {
	Name          string    `json:"name" minLength:"1" maxLength:"100"`
	Slug          string    `json:"slug,omitempty" maxLength:"63" doc:"Default: from the name"`
	Description   string    `json:"description,omitempty" maxLength:"1000"`
	Enabled       bool      `json:"enabled"`
	Tools         []string  `json:"tools,omitempty" doc:"Tool names; empty: all"`
	RatePerMinute *int      `json:"rate_per_minute,omitempty" minimum:"0" maximum:"10000" doc:"Calls a minute; left out: 120; 0: no limit"`
	ExpiresAt     time.Time `json:"expires_at,omitzero" doc:"The client stops working then; empty: never"`
}

// DefaultRate is the rate limit of a client that sets none, in calls a minute.
const DefaultRate = 120

func ptr[T any](v T) *T { return &v }

// Scope is the scope of client tokens: every token grants its client's
// access, nothing more.
type Scope struct{}

// Service manages clients.
type Service struct {
	st     *store.Store
	cat    *catalog.Catalog
	tokens *token.Manager[Scope]
	// records is the store of tokens.
	records sqlstore.TokenStore[Scope]
	// Tools lists the names a client may be limited to (validation).
	Tools []string

	mu      sync.Mutex
	buckets map[string]*bucket
}

// New returns the service.
func New(st *store.Store, cat *catalog.Catalog) (*Service, error) {
	records := sqlstore.Tokens[Scope](st.DB, sqlstore.WithTables(store.MCPTables))
	tm, err := token.NewManager[Scope](token.MustFormat("chronicle", "mcp"), records,
		token.WithHasher(st.Keys.Hasher(store.KeyMCPToken)), token.WithNeverExpires(true), token.WithTouchEvery(time.Minute))
	if err != nil {
		return nil, err
	}
	return &Service{st: st, cat: cat, tokens: tm, records: records, buckets: map[string]*bucket{}}, nil
}

const cols = `id, slug, name, description, enabled, tools, rate_per_minute, expires_at, last_used_at, request_count, created_at, updated_at, version,
	created_by, coalesce((SELECT username FROM users WHERE users.id = created_by), '')`

func scan(r interface{ Scan(...any) error }) (Client, error) {
	var c Client
	var tools string
	var exp, used, created, updated int64
	err := r.Scan(&c.ID, &c.Slug, &c.Name, &c.Description, &c.Enabled, &tools, &c.RatePerMinute, &exp, &used, &c.RequestCount, &created, &updated, &c.Version,
		&c.CreatedBy, &c.CreatedByName)
	if err != nil {
		return c, err
	}
	_ = json.Unmarshal([]byte(tools), &c.Tools)
	if c.Tools == nil {
		c.Tools = []string{}
	}
	if exp > 0 {
		c.ExpiresAt = sqlitedb.FromMillis(exp)
	}
	if used > 0 {
		c.LastUsedAt = sqlitedb.FromMillis(used)
	}
	c.CreatedAt, c.UpdatedAt = sqlitedb.FromMillis(created), sqlitedb.FromMillis(updated)
	return c, nil
}

// List returns every client with grants and tokens.
func (s *Service) List(ctx context.Context) ([]Client, error) {
	rows, err := s.st.Read().QueryContext(ctx, `SELECT `+cols+` FROM mcp_clients ORDER BY name`)
	list, err := store.Collect(rows, err, func(r *sql.Rows) (Client, error) { return scan(r) })
	if err != nil {
		return nil, err
	}
	cals, err := s.calendars(ctx)
	if err != nil {
		return nil, err
	}
	for i := range list {
		if err := s.fill(ctx, &list[i], cals); err != nil {
			return nil, err
		}
	}
	return list, nil
}

func (s *Service) calendars(ctx context.Context) (map[string]catalog.Calendar, error) {
	all, err := s.cat.Calendars(ctx, catalog.CalendarFilter{})
	if err != nil {
		return nil, err
	}
	out := make(map[string]catalog.Calendar, len(all))
	for _, c := range all {
		out[c.ID] = c
	}
	return out, nil
}

func (s *Service) fill(ctx context.Context, c *Client, cals map[string]catalog.Calendar) error {
	if err := loadGrants(ctx, s.st.Read(), c); err != nil {
		return err
	}
	recs, err := s.tokens.List(ctx, token.Filter{OwnerID: c.ID})
	if err != nil {
		return err
	}
	describe(c, cals, recs)
	return nil
}

// readTx reads a client as tx stores it. A write answers with it, so that no
// read after the commit can turn a stored change into an error.
func (s *Service) readTx(ctx context.Context, tx *sqlitedb.Tx, id string, cals map[string]catalog.Calendar) (Client, error) {
	c, err := scan(tx.QueryRowContext(ctx, `SELECT `+cols+` FROM mcp_clients WHERE id = ?`, id))
	if err != nil {
		return c, err
	}
	if err := loadGrants(ctx, tx, &c); err != nil {
		return c, err
	}
	recs, err := s.records.ListTx(ctx, tx, token.Filter{OwnerID: id})
	if err != nil {
		return c, err
	}
	describe(&c, cals, recs)
	return c, nil
}

// describe completes c, whose grants are loaded, with what its calendars and
// token records say.
func describe(c *Client, cals map[string]catalog.Calendar, recs []token.Record[Scope]) {
	grants := c.Grants
	for i := range grants {
		cal, ok := cals[grants[i].CalendarID]
		if !ok {
			continue
		}
		grants[i].Calendar = cal.Alias
		g := grants[i].Access
		grants[i].Effective = policy.Effective(cal.PolicyView(), &g)
	}
	slices.SortFunc(grants, func(a, b Grant) int { return strings.Compare(a.Calendar, b.Calendar) })
	c.Tokens = []Token{}
	for _, r := range recs {
		if r.Revoked() {
			continue
		}
		c.Tokens = append(c.Tokens, Token{ID: r.ID, Name: r.Name, Hint: r.Hint, CreatedAt: r.CreatedAt, ExpiresAt: r.ExpiresAt, LastUsedAt: r.LastUsedAt})
	}
}

// loadGrants reads the grants of c through q.
func loadGrants(ctx context.Context, q interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}, c *Client) error {
	rows, err := q.QueryContext(ctx, `SELECT calendar_id, access FROM mcp_grants WHERE client_id = ?`, c.ID)
	c.Grants, err = store.Collect(rows, err, func(r *sql.Rows) (Grant, error) {
		var g Grant
		return g, r.Scan(&g.CalendarID, &g.Access)
	})
	if err != nil {
		return err
	}
	rows, err = q.QueryContext(ctx, `SELECT g.account_id, a.slug, g.access FROM mcp_account_grants g JOIN accounts a ON a.id = g.account_id
		WHERE g.client_id = ? ORDER BY a.slug`, c.ID)
	c.AccountGrants, err = store.Collect(rows, err, func(r *sql.Rows) (AccountGrant, error) {
		var g AccountGrant
		return g, r.Scan(&g.AccountID, &g.Account, &g.Access)
	})
	return err
}

// Get reads a client by ID or slug. The ID wins when it is the slug of
// another client.
func (s *Service) Get(ctx context.Context, ref string) (Client, error) {
	return s.read(ctx, ref, `id = ?1 OR slug = ?1 ORDER BY id = ?1 DESC LIMIT 1`)
}

func (s *Service) read(ctx context.Context, ref, where string) (Client, error) {
	c, err := scan(s.st.Read().QueryRowContext(ctx, `SELECT `+cols+` FROM mcp_clients WHERE `+where, ref))
	if errors.Is(err, sql.ErrNoRows) {
		return c, apperr.New(apperr.CodeNotFound, "MCP client %q not found", ref)
	}
	if err != nil {
		return c, err
	}
	cals, err := s.calendars(ctx)
	if err != nil {
		return c, err
	}
	return c, s.fill(ctx, &c, cals)
}

func (s *Service) validate(in *Input) error {
	var v apperr.Validation
	in.Name = strings.TrimSpace(in.Name)
	v.Check(in.Name != "", "name", "must not be empty")
	if in.Slug == "" {
		in.Slug = catalog.Slugify(in.Name)
	}
	v.Check(catalog.ValidSlug(in.Slug), "slug", "must be lowercase letters, digits, - or _")
	if in.Tools == nil {
		in.Tools = []string{}
	}
	for _, t := range in.Tools {
		v.Check(len(s.Tools) == 0 || slices.Contains(s.Tools, t), "tools", "%q is not a tool", t)
	}
	if in.RatePerMinute == nil {
		in.RatePerMinute = ptr(DefaultRate)
	}
	v.Check(*in.RatePerMinute >= 0 && *in.RatePerMinute <= 10000, "rate_per_minute", "must be 0 (no limit) to 10000")
	return v.Err()
}

func expires(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.UnixMilli()
}

// Created is a new client with its first token.
type Created struct {
	Client Client `json:"client"`
	Token  string `json:"token" doc:"Bearer token for the MCP endpoint; shown only now"`
}

// Grants are every calendar and account grant of a client, stored together
// with its fields.
type Grants struct {
	Calendars []GrantInput
	Accounts  []AccountGrantInput
}

// Create adds a client and issues its first token.
func (s *Service) Create(ctx context.Context, in Input) (Created, error) {
	return s.CreateWith(ctx, in, nil, "")
}

// CreateWith is Create with the client's grants, when g is not nil, stored in
// the same transaction. purpose labels the first token (see NewToken).
func (s *Service) CreateWith(ctx context.Context, in Input, g *Grants, purpose string) (Created, error) {
	if err := s.validate(&in); err != nil {
		return Created{}, err
	}
	id, err := ulid.NewPrefixed("mcp")
	if err != nil {
		return Created{}, err
	}
	tools, _ := json.Marshal(in.Tools)
	ids, err := s.resolve(ctx, g)
	if err != nil {
		return Created{}, err
	}
	cals, err := s.calendars(ctx)
	if err != nil {
		return Created{}, err
	}
	var raw string
	var c Client
	err = s.st.Tx(ctx, "mcp_client.create", func(tx *sqlitedb.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO mcp_clients (id, slug, name, description, enabled, tools, rate_per_minute, expires_at, created_by, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, id, in.Slug, in.Name, in.Description, in.Enabled, string(tools), *in.RatePerMinute, expires(in.ExpiresAt),
			store.CreatorID(ctx), tx.NowMillis(), tx.NowMillis())
		if err != nil {
			if strings.Contains(err.Error(), "UNIQUE") {
				return apperr.New(apperr.CodeConflict, "the slug %q is taken", in.Slug)
			}
			return err
		}
		if raw, _, err = s.tokens.IssueTx(ctx, tx, token.IssueInput[Scope]{OwnerID: id, Name: "initial", Purpose: purpose, NeverExpires: true}); err != nil {
			return err
		}
		if err := s.st.Record(ctx, tx, store.Change{Kind: "mcp_client", Action: "create", ID: id, Name: in.Name, Version: 1,
			Details: map[string]any{"tools": in.Tools, "rate_per_minute": *in.RatePerMinute}}); err != nil {
			return err
		}
		if err := s.changeGrantsTx(ctx, tx, id, in.Name, ids); err != nil {
			return err
		}
		c, err = s.readTx(ctx, tx, id, cals)
		return err
	})
	if err != nil {
		return Created{}, err
	}
	return Created{Client: c, Token: raw}, nil
}

// NewToken asks Update for another token of the client.
type NewToken struct {
	Name string
	// Purpose, when not "", keeps one token of its kind: the client's other
	// tokens with this purpose are revoked.
	Purpose string
	// Replaces is the ID of a token of the client to revoke, "" for none.
	Replaces string
}

// Issued is the token an update issued; Raw is shown only now.
type Issued struct {
	Raw, ID string
}

// Update changes a client.
func (s *Service) Update(ctx context.Context, ref string, in Input, check func(Client) error) (Client, error) {
	c, _, err := s.UpdateWith(ctx, ref, in, check, nil, nil)
	return c, err
}

// UpdateWith is Update that stores, in the same transaction, the client's
// grants when g is not nil, and another token when nt is not nil.
func (s *Service) UpdateWith(ctx context.Context, ref string, in Input, check func(Client) error, g *Grants, nt *NewToken) (Client, Issued, error) {
	var issued Issued
	cur, err := s.Get(ctx, ref)
	if err != nil {
		return cur, issued, err
	}
	if check != nil {
		if err := check(cur); err != nil {
			return cur, issued, err
		}
	}
	if err := s.validate(&in); err != nil {
		return cur, issued, err
	}
	tools, _ := json.Marshal(in.Tools)
	ids, err := s.resolve(ctx, g)
	if err != nil {
		return cur, issued, err
	}
	cals, err := s.calendars(ctx)
	if err != nil {
		return cur, issued, err
	}
	var c Client
	err = s.st.Tx(ctx, "mcp_client.update", func(tx *sqlitedb.Tx) error {
		ok, err := store.Changed(ctx, tx, `UPDATE mcp_clients SET slug = ?, name = ?, description = ?, enabled = ?, tools = ?, rate_per_minute = ?, expires_at = ?,
			updated_at = ?, version = version + 1 WHERE id = ? AND version = ?`, in.Slug, in.Name, in.Description, in.Enabled, string(tools), *in.RatePerMinute,
			expires(in.ExpiresAt), tx.NowMillis(), cur.ID, cur.Version)
		if err != nil {
			if strings.Contains(err.Error(), "UNIQUE") {
				return apperr.New(apperr.CodeConflict, "the slug %q is taken", in.Slug)
			}
			return err
		}
		if !ok {
			return apperr.New(apperr.CodeConflict, "the client changed meanwhile; reload and try again")
		}
		if err := s.st.Record(ctx, tx, store.Change{Kind: "mcp_client", Action: "update", ID: cur.ID, Name: in.Name, Version: cur.Version + 1,
			Details: map[string]any{"enabled": in.Enabled, "tools": in.Tools, "rate_per_minute": *in.RatePerMinute}}); err != nil {
			return err
		}
		if err := s.changeGrantsTx(ctx, tx, cur.ID, in.Name, ids); err != nil {
			return err
		}
		if nt != nil {
			if issued, err = s.replaceTokenTx(ctx, tx, cur.ID, in.Name, *nt); err != nil {
				return err
			}
		}
		c, err = s.readTx(ctx, tx, cur.ID, cals)
		return err
	})
	if err != nil {
		return cur, Issued{}, err
	}
	return c, issued, nil
}

// replaceTokenTx issues another token for the client and revokes the ones it
// replaces, all with their audit entries.
func (s *Service) replaceTokenTx(ctx context.Context, tx *sqlitedb.Tx, clientID, clientName string, nt NewToken) (Issued, error) {
	old, err := s.replacedTx(ctx, tx, clientID, nt)
	if err != nil {
		return Issued{}, err
	}
	raw, rec, err := s.tokens.IssueTx(ctx, tx, token.IssueInput[Scope]{OwnerID: clientID, Name: nt.Name, Purpose: nt.Purpose, NeverExpires: true})
	if err != nil {
		return Issued{}, err
	}
	if err := s.st.Record(ctx, tx, store.Change{Kind: "mcp_client", Action: "issue_token", ID: clientID, Name: clientName,
		Details: map[string]any{"token": rec.ID, "name": nt.Name}}); err != nil {
		return Issued{}, err
	}
	for _, id := range old {
		if err := s.tokens.RevokeTx(ctx, tx, id); err != nil {
			return Issued{}, err
		}
		if err := s.st.Record(ctx, tx, store.Change{Kind: "mcp_client", Action: "revoke_token", ID: clientID, Name: clientName,
			Details: map[string]any{"token": id}}); err != nil {
			return Issued{}, err
		}
	}
	return Issued{Raw: raw, ID: rec.ID}, nil
}

// replacedTx returns the IDs of the client's tokens that are not revoked and
// that nt replaces: those with its purpose, and the one it names.
func (s *Service) replacedTx(ctx context.Context, tx *sqlitedb.Tx, clientID string, nt NewToken) ([]string, error) {
	if nt.Purpose == "" && nt.Replaces == "" {
		return nil, nil
	}
	recs, err := s.records.ListTx(ctx, tx, token.Filter{OwnerID: clientID})
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, r := range recs {
		if !r.Revoked() && (r.ID == nt.Replaces || nt.Purpose != "" && r.Purpose == nt.Purpose) {
			ids = append(ids, r.ID)
		}
	}
	return ids, nil
}

// DisableCreatedTx implements identity.Creations: the clients a user created
// refuse their tokens until someone turns them on again.
func (s *Service) DisableCreatedTx(ctx context.Context, tx *sqlitedb.Tx, userID, reason string) error {
	rows, err := tx.QueryContext(ctx, `SELECT id, name, version FROM mcp_clients WHERE created_by = ? AND enabled = 1 ORDER BY id`, userID)
	list, err := store.Collect(rows, err, func(r *sql.Rows) (c Client, err error) { return c, r.Scan(&c.ID, &c.Name, &c.Version) })
	if err != nil {
		return err
	}
	for _, c := range list {
		if _, err := tx.ExecContext(ctx, `UPDATE mcp_clients SET enabled = 0, updated_at = ?, version = version + 1 WHERE id = ?`, tx.NowMillis(), c.ID); err != nil {
			return err
		}
		if err := s.st.Record(ctx, tx, store.Change{Kind: "mcp_client", Action: "disable", ID: c.ID, Name: c.Name, Version: c.Version + 1,
			Details: map[string]any{"reason": reason, "created_by": userID}}); err != nil {
			return err
		}
	}
	return nil
}

// Delete removes a client, its grants and tokens. Its pending proposals
// are withdrawn.
func (s *Service) Delete(ctx context.Context, ref string) error {
	cur, err := s.Get(ctx, ref)
	if err != nil {
		return err
	}
	return s.st.Tx(ctx, "mcp_client.delete", func(tx *sqlitedb.Tx) error {
		// Listed in tx: one issued a moment ago is revoked too.
		if _, err := s.tokens.RevokeOwnerTx(ctx, tx, cur.ID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE proposals SET status = 'withdrawn', decision_reason = 'the client was removed', updated_at = ?,
			version = version + 1 WHERE client_id = ? AND status = 'pending'`, tx.NowMillis(), cur.ID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM mcp_clients WHERE id = ?`, cur.ID); err != nil {
			return err
		}
		return s.st.Record(ctx, tx, store.Change{Kind: "mcp_client", Action: "delete", ID: cur.ID, Name: cur.Name})
	})
}

// GrantInput sets the grants of a client.
type GrantInput struct {
	Calendar string       `json:"calendar" doc:"Calendar ID or alias"`
	Access   policy.Grant `json:"access" enum:"none,availability,read,propose,write" doc:"none keeps the calendar from the client although its account is granted"`
}

// AccountGrantInput grants every calendar of an account.
type AccountGrantInput struct {
	Account string       `json:"account" doc:"Account ID or slug"`
	Access  policy.Grant `json:"access" enum:"availability,read,propose,write"`
}

// SetGrants replaces every calendar grant of a client and, when accounts is
// not nil, every account grant. check, when set, sees the client as stored
// (for If-Match).
func (s *Service) SetGrants(ctx context.Context, ref string, grants []GrantInput, accounts *[]AccountGrantInput, check func(Client) error) (Client, error) {
	cur, err := s.Get(ctx, ref)
	if err != nil {
		return cur, err
	}
	if check != nil {
		if err := check(cur); err != nil {
			return cur, err
		}
	}
	ids, err := s.resolveGrants(ctx, grants, accounts)
	if err != nil {
		return cur, err
	}
	cals, err := s.calendars(ctx)
	if err != nil {
		return cur, err
	}
	var c Client
	err = s.st.Tx(ctx, "mcp_client.grants", func(tx *sqlitedb.Tx) error {
		details, err := writeGrantsTx(ctx, tx, cur.ID, ids)
		if err != nil {
			return err
		}
		ok, err := store.Changed(ctx, tx, `UPDATE mcp_clients SET version = version + 1, updated_at = ? WHERE id = ? AND version = ?`,
			tx.NowMillis(), cur.ID, cur.Version)
		if err != nil {
			return err
		}
		if !ok {
			return apperr.New(apperr.CodeConflict, "the client changed meanwhile; reload and try again")
		}
		if err := s.recordGrantsTx(ctx, tx, cur.ID, cur.Name, details); err != nil {
			return err
		}
		c, err = s.readTx(ctx, tx, cur.ID, cals)
		return err
	})
	if err != nil {
		return cur, err
	}
	return c, nil
}

// grantIDs are grants by calendar and account ID.
type grantIDs struct {
	calendars map[string]policy.Grant
	// accounts is nil when the account grants stay as they are.
	accounts map[string]policy.Grant
}

// resolve is resolveGrants of g, nil for none.
func (s *Service) resolve(ctx context.Context, g *Grants) (*grantIDs, error) {
	if g == nil {
		return nil, nil
	}
	ids, err := s.resolveGrants(ctx, g.Calendars, &g.Accounts)
	return &ids, err
}

// resolveGrants checks grants and finds their calendars and accounts.
func (s *Service) resolveGrants(ctx context.Context, grants []GrantInput, accounts *[]AccountGrantInput) (grantIDs, error) {
	var v apperr.Validation
	ids := grantIDs{calendars: map[string]policy.Grant{}}
	for _, g := range grants {
		cal, err := s.cat.Calendar(ctx, g.Calendar)
		if err != nil {
			v.Check(false, "grants", "calendar %q not found", g.Calendar)
			continue
		}
		v.Check(g.Access.ValidForCalendar(), "grants", "access must be none, availability, read, propose or write")
		ids.calendars[cal.ID] = g.Access
	}
	if accounts != nil {
		ids.accounts = map[string]policy.Grant{}
		for _, g := range *accounts {
			acc, err := s.cat.Account(ctx, g.Account)
			if err != nil {
				v.Check(false, "account_grants", "account %q not found", g.Account)
				continue
			}
			v.Check(g.Access.Valid(), "account_grants", "access must be availability, read, propose or write")
			ids.accounts[acc.ID] = g.Access
		}
	}
	return ids, v.Err()
}

// changeGrantsTx replaces the grants of a client with ids, with its audit
// entry, unless ids is nil or says what is stored.
func (s *Service) changeGrantsTx(ctx context.Context, tx *sqlitedb.Tx, clientID, name string, ids *grantIDs) error {
	if ids == nil {
		return nil
	}
	stored := Client{ID: clientID}
	if err := loadGrants(ctx, tx, &stored); err != nil {
		return err
	}
	calendars, accounts := map[string]policy.Grant{}, map[string]policy.Grant{}
	for _, g := range stored.Grants {
		calendars[g.CalendarID] = g.Access
	}
	for _, g := range stored.AccountGrants {
		accounts[g.AccountID] = g.Access
	}
	if maps.Equal(calendars, ids.calendars) && maps.Equal(accounts, ids.accounts) {
		return nil
	}
	details, err := writeGrantsTx(ctx, tx, clientID, *ids)
	if err != nil {
		return err
	}
	return s.recordGrantsTx(ctx, tx, clientID, name, details)
}

// writeGrantsTx replaces the grants and returns them for the audit entry.
func writeGrantsTx(ctx context.Context, tx *sqlitedb.Tx, clientID string, ids grantIDs) (map[string]any, error) {
	if _, err := tx.ExecContext(ctx, `DELETE FROM mcp_grants WHERE client_id = ?`, clientID); err != nil {
		return nil, err
	}
	details := map[string]any{}
	for id, access := range ids.calendars {
		if _, err := tx.ExecContext(ctx, `INSERT INTO mcp_grants (client_id, calendar_id, access, created_at, updated_at) VALUES (?, ?, ?, ?, ?)`,
			clientID, id, string(access), tx.NowMillis(), tx.NowMillis()); err != nil {
			return nil, err
		}
		details[id] = access
	}
	if ids.accounts == nil {
		return details, nil
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM mcp_account_grants WHERE client_id = ?`, clientID); err != nil {
		return nil, err
	}
	for id, access := range ids.accounts {
		if _, err := tx.ExecContext(ctx, `INSERT INTO mcp_account_grants (client_id, account_id, access, created_at, updated_at) VALUES (?, ?, ?, ?, ?)`,
			clientID, id, string(access), tx.NowMillis(), tx.NowMillis()); err != nil {
			return nil, err
		}
		details[id] = access
	}
	return details, nil
}

func (s *Service) recordGrantsTx(ctx context.Context, tx *sqlitedb.Tx, clientID, name string, details map[string]any) error {
	return s.st.Record(ctx, tx, store.Change{Kind: "mcp_client", Action: "grants", ID: clientID, Name: name, Details: map[string]any{"grants": details}})
}

// IssueToken issues another token for a client, stored with its audit entry.
func (s *Service) IssueToken(ctx context.Context, ref, name string, ttl time.Duration) (string, Token, error) {
	cur, err := s.Get(ctx, ref)
	if err != nil {
		return "", Token{}, err
	}
	if strings.TrimSpace(name) == "" {
		name = "token"
	}
	in := token.IssueInput[Scope]{OwnerID: cur.ID, Name: name, TTL: ttl, NeverExpires: ttl == 0}
	var raw string
	var rec token.Record[Scope]
	err = s.st.Tx(ctx, "mcp_client.token", func(tx *sqlitedb.Tx) error {
		var exists bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM mcp_clients WHERE id = ?)`, cur.ID).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			return apperr.New(apperr.CodeNotFound, "MCP client %q not found", ref)
		}
		var err error
		if raw, rec, err = s.tokens.IssueTx(ctx, tx, in); err != nil {
			return err
		}
		return s.st.Record(ctx, tx, store.Change{Kind: "mcp_client", Action: "issue_token", ID: cur.ID, Name: cur.Name,
			Details: map[string]any{"token": rec.ID, "name": name}})
	})
	if err != nil {
		return "", Token{}, err
	}
	return raw, Token{ID: rec.ID, Name: rec.Name, Hint: rec.Hint, CreatedAt: rec.CreatedAt, ExpiresAt: rec.ExpiresAt}, nil
}

// TokenChange renames a token or changes when it expires; nil leaves a field
// as it is.
type TokenChange struct {
	Name *string `json:"name,omitempty" maxLength:"100"`
	// TTLDays counts from now; 0 means the token never expires.
	TTLDays *int `json:"ttl_days,omitempty" minimum:"0" maximum:"3650" doc:"New lifetime counted from now; 0: never expires. Revives an expired token."`
}

// UpdateToken renames a token or changes its expiry, without re-issuing it.
// The changes and their audit entry are stored together.
func (s *Service) UpdateToken(ctx context.Context, ref, tokenID string, ch TokenChange) (Token, error) {
	cur, err := s.Get(ctx, ref)
	if err != nil {
		return Token{}, err
	}
	rec, err := s.tokens.Get(ctx, tokenID)
	if err != nil || rec.OwnerID != cur.ID || !rec.RevokedAt.IsZero() {
		return Token{}, apperr.New(apperr.CodeNotFound, "token %q not found", tokenID)
	}
	details := map[string]any{"token": tokenID}
	err = s.st.Tx(ctx, "mcp_client.token", func(tx *sqlitedb.Tx) error {
		if ch.Name != nil {
			name := strings.TrimSpace(*ch.Name)
			if name == "" {
				name = "token"
			}
			if err := s.tokens.RenameTx(ctx, tx, tokenID, name); err != nil {
				return tokenError(err)
			}
			details["name"] = name
		}
		if ch.TTLDays != nil {
			var exp time.Time
			if *ch.TTLDays > 0 {
				exp = time.Now().Add(time.Duration(*ch.TTLDays) * 24 * time.Hour)
			}
			if err := s.tokens.SetExpiryTx(ctx, tx, tokenID, exp); err != nil {
				return tokenError(err)
			}
			details["expires_at"] = exp
		}
		var err error
		if rec, err = s.records.GetTx(ctx, tx, tokenID); err != nil {
			return err
		}
		return s.st.Record(ctx, tx, store.Change{Kind: "mcp_client", Action: "update_token", ID: cur.ID, Name: cur.Name, Details: details})
	})
	if err != nil {
		return Token{}, err
	}
	return Token{ID: rec.ID, Name: rec.Name, Hint: rec.Hint, CreatedAt: rec.CreatedAt, ExpiresAt: rec.ExpiresAt, LastUsedAt: rec.LastUsedAt}, nil
}

func tokenError(err error) error {
	switch {
	case errors.Is(err, token.ErrNotFound):
		return apperr.New(apperr.CodeNotFound, "token not found")
	case errors.Is(err, token.ErrInvalidName), errors.Is(err, token.ErrInvalidTTL), errors.Is(err, token.ErrInvalidParent):
		return apperr.New(apperr.CodeInvalid, "%s", err)
	}
	return err
}

// RevokeToken revokes one token of a client.
func (s *Service) RevokeToken(ctx context.Context, ref, tokenID string) error {
	cur, err := s.Get(ctx, ref)
	if err != nil {
		return err
	}
	rec, err := s.tokens.Get(ctx, tokenID)
	if err != nil || rec.OwnerID != cur.ID {
		return apperr.New(apperr.CodeNotFound, "token %q not found", tokenID)
	}
	return s.st.Tx(ctx, "mcp_client.revoke", func(tx *sqlitedb.Tx) error {
		if err := s.tokens.RevokeTx(ctx, tx, tokenID); err != nil {
			return err
		}
		return s.st.Record(ctx, tx, store.Change{Kind: "mcp_client", Action: "revoke_token", ID: cur.ID, Name: cur.Name, Details: map[string]any{"token": tokenID}})
	})
}

// ErrUnauthenticated is returned for unknown, revoked or expired tokens and
// disabled clients: one answer, so a token cannot be probed.
var ErrUnauthenticated = apperr.New(apperr.CodeUnauthenticated, "the token is not valid")

// Authenticate resolves a bearer token to its client.
func (s *Service) Authenticate(ctx context.Context, raw string, ip netip.Addr) (Client, error) {
	rec, err := s.tokens.Authenticate(ctx, raw, ip)
	if err != nil {
		return Client{}, ErrUnauthenticated
	}
	// By ID alone, never by slug.
	c, err := s.read(ctx, rec.OwnerID, `id = ?1`)
	if err != nil || !c.Enabled || c.expired() {
		return Client{}, ErrUnauthenticated
	}
	c.tokenID = rec.ID
	return c, nil
}

func (c Client) expired() bool { return !c.ExpiresAt.IsZero() && time.Now().After(c.ExpiresAt) }

// Ended says why a client works no more.
type Ended struct {
	// Reason is the audit entry's, such as "client_disabled".
	Reason  string
	Message string
}

// EndedTx tells why the client may not use the tool, as stored in tx: it or
// its token does not work, or the tool is not among its own. nil when it may.
// An empty tokenID leaves the token out.
func (s *Service) EndedTx(ctx context.Context, tx *sqlitedb.Tx, clientID, tokenID, tool string) (*Ended, error) {
	c, ended, err := s.liveTx(ctx, tx, clientID, tokenID)
	if err != nil || ended != nil {
		return ended, err
	}
	if no := c.MayUse(tool); no != nil {
		ended = &Ended{"tool_not_allowed", no.Message}
	}
	return ended, nil
}

func (s *Service) liveTx(ctx context.Context, tx *sqlitedb.Tx, clientID, tokenID string) (Client, *Ended, error) {
	c, err := scan(tx.QueryRowContext(ctx, `SELECT `+cols+` FROM mcp_clients WHERE id = ?`, clientID))
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return c, &Ended{"client_deleted", "the MCP client was deleted"}, nil
	case err != nil:
		return c, nil, err
	case !c.Enabled:
		return c, &Ended{"client_disabled", "the MCP client is turned off"}, nil
	case c.expired():
		return c, &Ended{"client_expired", "the MCP client has expired"}, nil
	case tokenID == "":
		return c, nil, nil
	}
	rec, err := s.tokens.ValidateIDTx(ctx, tx, tokenID)
	if errors.Is(err, token.ErrInvalid) || err == nil && rec.OwnerID != clientID {
		return c, &Ended{"token_ended", "the token of the MCP client was revoked or has expired"}, nil
	}
	return c, nil, err
}

// Live tells why c, as Authenticate returned it, or the token it came with does
// not work now; nil when both do. It decides as the confirmation of ForCaller.
func (s *Service) Live(ctx context.Context, c Client) (ended *Ended, err error) {
	err = s.st.ReadTx(ctx, "mcp_client.live", func(tx *sqlitedb.Tx) error {
		_, ended, err = s.liveTx(ctx, tx, c.ID, c.tokenID)
		return err
	})
	return ended, err
}

// ForCaller marks the writes made with ctx as those of c, which called tool.
// store.Store.Tx then confirms, in the transaction, that the client and its
// token work and that the client may use the tool.
func (s *Service) ForCaller(ctx context.Context, c Client, tool string) context.Context {
	return store.ForClient(ctx, tool, func(ctx context.Context, tx *sqlitedb.Tx) error {
		now, ended, err := s.liveTx(ctx, tx, c.ID, c.tokenID)
		if err != nil {
			return err
		}
		if ended != nil {
			return &store.Refused{Reason: ended.Reason, Answer: ErrUnauthenticated}
		}
		if err := now.MayUse(tool); err != nil {
			return &store.Refused{Reason: "tool_not_allowed", Answer: err}
		}
		return nil
	})
}

// MayUse returns the refusal when the client may not use the tool.
func (c Client) MayUse(tool string) *apperr.Error {
	if len(c.Tools) == 0 || slices.Contains(c.Tools, tool) {
		return nil
	}
	return apperr.New(apperr.CodeForbidden, "this client may not use %s", tool)
}

// Access is what a client may do on a calendar.
type Access struct {
	Calendar catalog.Calendar
	Grant    *policy.Grant
	// Effective is the intersection of grant and policy.
	Effective policy.Access
}

// GrantFor returns what the client is granted for a calendar: its own grant,
// else its account's. A grant of none, or no grant, gives false.
func (c Client) GrantFor(cal catalog.Calendar) (policy.Grant, bool) {
	for _, g := range c.Grants {
		if g.CalendarID == cal.ID {
			return g.Access, g.Access != policy.GrantNone
		}
	}
	for _, g := range c.AccountGrants {
		if g.AccountID == cal.AccountID {
			return g.Access, true
		}
	}
	return "", false
}

// accessTo is the client's access to a calendar, from its grants.
func (c Client) accessTo(cal catalog.Calendar) Access {
	grant, ok := c.GrantFor(cal)
	if !ok {
		return Access{Calendar: cal, Effective: policy.Hidden}
	}
	return Access{Calendar: cal, Grant: &grant, Effective: policy.Effective(cal.PolicyView(), &grant)}
}

// AccessTx returns a client's access to a calendar by their IDs, as stored in
// tx: hidden when there is none.
func (s *Service) AccessTx(ctx context.Context, tx *sqlitedb.Tx, clientID, calendarID string) (Access, error) {
	cal, err := s.cat.CalendarTx(ctx, tx, calendarID)
	if apperr.CodeOf(err) == apperr.CodeNotFound {
		return Access{Effective: policy.Hidden}, nil
	}
	if err != nil {
		return Access{}, err
	}
	c := Client{ID: clientID}
	if err := loadGrants(ctx, tx, &c); err != nil {
		return Access{}, err
	}
	return c.accessTo(cal), nil
}

// Accesses returns the client's effective access to every calendar it can
// at least see busy time of.
func (s *Service) Accesses(ctx context.Context, c Client) ([]Access, error) {
	cals, err := s.calendars(ctx)
	if err != nil {
		return nil, err
	}
	var out []Access
	for _, cal := range cals {
		if a := c.accessTo(cal); a.Effective.CanSeeBusy() {
			out = append(out, a)
		}
	}
	slices.SortFunc(out, func(a, b Access) int { return strings.Compare(a.Calendar.Alias, b.Calendar.Alias) })
	return out, nil
}

// AccessTo returns the client's access to one calendar by ID or alias. A
// calendar the client may not see is reported as hidden, never as missing
// or present.
func (s *Service) AccessTo(ctx context.Context, c Client, ref string) (Access, error) {
	all, err := s.Accesses(ctx, c)
	if err != nil {
		return Access{}, err
	}
	for _, a := range all {
		if a.Calendar.ID == ref || a.Calendar.Alias == ref {
			return a, nil
		}
	}
	return Access{Effective: policy.Hidden}, nil
}

// Touch counts a request of a client.
func (s *Service) Touch(ctx context.Context, clientID string) {
	// Counting is the server's own work, also for a call the client may not make.
	_ = s.st.Exec(store.OwnWork(ctx), "mcp_client.used", `UPDATE mcp_clients SET last_used_at = ?, request_count = request_count + 1 WHERE id = ?`,
		time.Now().UnixMilli(), clientID)
}

// Log records one tool call (without arguments: they may hold event
// content).
func (s *Service) Log(ctx context.Context, clientID, tool, outcome string, status int, dur time.Duration, requestID string) {
	_ = s.st.Exec(store.OwnWork(ctx), "mcp_request.log", `INSERT INTO mcp_requests (at, client_id, tool, outcome, status, duration_ms, request_id) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		time.Now().UnixMilli(), clientID, tool, outcome, status, dur.Milliseconds(), requestID)
}

// Request is a logged tool call.
type Request struct {
	At         time.Time `json:"at"`
	ClientID   string    `json:"client_id"`
	Tool       string    `json:"tool"`
	Outcome    string    `json:"outcome"`
	Status     int       `json:"status"`
	DurationMS int64     `json:"duration_ms"`
	RequestID  string    `json:"request_id"`
}

// Requests lists the latest calls of a client ("" for all).
func (s *Service) Requests(ctx context.Context, clientID string, limit int) ([]Request, error) {
	q := `SELECT at, client_id, tool, outcome, status, duration_ms, request_id FROM mcp_requests`
	var args []any
	if clientID != "" {
		q += ` WHERE client_id = ?`
		args = append(args, clientID)
	}
	rows, err := s.st.Read().QueryContext(ctx, q+` ORDER BY at DESC, id DESC LIMIT ?`, append(args, limit)...)
	return store.Collect(rows, err, func(r *sql.Rows) (Request, error) {
		var q Request
		var at int64
		err := r.Scan(&at, &q.ClientID, &q.Tool, &q.Outcome, &q.Status, &q.DurationMS, &q.RequestID)
		q.At = sqlitedb.FromMillis(at)
		return q, err
	})
}

type bucket struct {
	tokens float64
	last   time.Time
}

// Allow takes one request from the client's per-minute budget.
func (s *Service) Allow(c Client) bool {
	if c.RatePerMinute <= 0 {
		return true
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	b, ok := s.buckets[c.ID]
	if !ok {
		b = &bucket{tokens: float64(c.RatePerMinute), last: now}
		s.buckets[c.ID] = b
	}
	b.tokens = min(float64(c.RatePerMinute), b.tokens+now.Sub(b.last).Minutes()*float64(c.RatePerMinute))
	b.last = now
	if b.tokens < 1 {
		return false
	}
	b.tokens--
	return true
}
