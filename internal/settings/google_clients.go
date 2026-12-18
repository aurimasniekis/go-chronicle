package settings

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/aurimasniekis/go-x/apperr"
	"github.com/aurimasniekis/go-x/sqlitedb"

	"github.com/aurimasniekis/go-chronicle/internal/store"
)

// Where a Google client comes from.
const (
	// GoogleSourceDefault is the client of the google section.
	GoogleSourceDefault = "default"
	// GoogleSourceConfig is a client of google.clients in the configuration:
	// not stored, not changeable here.
	GoogleSourceConfig = "config"
	// GoogleSourceSettings is a client added in the web app or the API,
	// stored in the database.
	GoogleSourceSettings = "settings"
)

const googleClientSuffix = ".apps.googleusercontent.com"

var googleClientName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)

// GoogleClientOverride is a client fixed by google.clients in the
// configuration, with its secret already read.
type GoogleClientOverride struct {
	Name, Label, ClientID, ClientSecret string
}

// GoogleClientView is a Google OAuth client as the interface shows it. The
// secret is never part of it.
type GoogleClientView struct {
	Name            string   `json:"name"`
	Label           string   `json:"label" doc:"Shown when connecting an account"`
	ClientID        string   `json:"client_id"`
	HasClientSecret bool     `json:"has_client_secret" readOnly:"true"`
	Source          string   `json:"source" enum:"default,config,settings" readOnly:"true"`
	Managed         bool     `json:"managed" readOnly:"true" doc:"Set by the configuration file: it cannot be changed here"`
	ManagedFields   []string `json:"managed_fields,omitempty" readOnly:"true"`
	Accounts        int      `json:"accounts" readOnly:"true" doc:"Accounts connected with this client"`
	Version         int64    `json:"-"`
}

// VersionOf is what an If-Match names: the stored row's version, not the
// account count, which changes without an edit.
func (v GoogleClientView) VersionOf() any { return []any{v.Name, v.Source, v.Version} }

// Ready reports whether the client can be used to connect and sync.
func (v GoogleClientView) Ready() bool { return v.ClientID != "" && v.HasClientSecret }

// GoogleClientInput is a stored client to create or replace. The name is
// fixed for good: it seals the secret.
type GoogleClientInput struct {
	Name              string `json:"name"`
	Label             string `json:"label" maxLength:"100"`
	ClientID          string `json:"client_id" maxLength:"512"`
	ClientSecret      string `json:"client_secret,omitempty" writeOnly:"true" maxLength:"512" doc:"Leave out to keep the stored one"`
	ClearClientSecret bool   `json:"clear_client_secret,omitempty" writeOnly:"true"`
}

func googleClientSealContext(name string) []byte { return []byte("google-client:" + name) }

func (o Overrides) googleClient(name string) (GoogleClientOverride, bool) {
	for _, c := range o.GoogleClients {
		if c.Name == name {
			return c, true
		}
	}
	return GoogleClientOverride{}, false
}

func labelOr(label, name string) string {
	if l := strings.TrimSpace(label); l != "" {
		return l
	}
	return name
}

func configGoogleView(c GoogleClientOverride) GoogleClientView {
	return GoogleClientView{Name: c.Name, Label: labelOr(c.Label, c.Name), ClientID: c.ClientID, HasClientSecret: c.ClientSecret != "",
		Source: GoogleSourceConfig, Managed: true, ManagedFields: []string{"label", FieldClientID, FieldClientSecret}}
}

func accountsUsing(ctx context.Context, q Querier, name string) (int, error) {
	var n int
	err := q.QueryRowContext(ctx, `SELECT count(*) FROM accounts WHERE google_client = ?`, name).Scan(&n)
	return n, err
}

func storedGoogleClient(ctx context.Context, q Querier, name string) (GoogleClientView, bool, error) {
	v := GoogleClientView{Name: name, Source: GoogleSourceSettings}
	var secret bool
	err := q.QueryRowContext(ctx, `SELECT label, client_id, secret IS NOT NULL, version FROM google_clients WHERE name = ?`, name).
		Scan(&v.Label, &v.ClientID, &secret, &v.Version)
	if errors.Is(err, sql.ErrNoRows) {
		return v, false, nil
	}
	if err != nil {
		return v, false, err
	}
	v.HasClientSecret = secret
	v.Label = labelOr(v.Label, name)
	return v, true, nil
}

// EffectiveGoogleClients lists every Google client: the default one, the
// configuration's and the stored ones. A configuration client wins over a
// stored one of the same name; the stored row is kept and applies again when
// the configuration drops the name.
func EffectiveGoogleClients(ctx context.Context, st *store.Store) ([]GoogleClientView, error) {
	g, err := Effective[Google](ctx, st)
	if err != nil {
		return nil, err
	}
	def := GoogleClientView{Name: DefaultGoogleClient, Label: DefaultGoogleClient, ClientID: g.ClientID, HasClientSecret: g.HasClientSecret,
		Source: GoogleSourceDefault, Managed: len(g.Managed) > 0, ManagedFields: g.Managed}
	out := []GoogleClientView{def}
	ov := overridesOf(st)
	for _, c := range ov.GoogleClients {
		out = append(out, configGoogleView(c))
	}
	rows, err := st.Read().QueryContext(ctx, `SELECT name FROM google_clients ORDER BY name`)
	names, err := store.Collect(rows, err, func(r *sql.Rows) (string, error) {
		var n string
		return n, r.Scan(&n)
	})
	if err != nil {
		return nil, err
	}
	for _, n := range names {
		if _, ok := ov.googleClient(n); ok {
			continue
		}
		v, ok, err := storedGoogleClient(ctx, st.Read(), n)
		if err != nil {
			return nil, err
		}
		if ok {
			out = append(out, v)
		}
	}
	for i := range out {
		if out[i].Accounts, err = accountsUsing(ctx, st.Read(), out[i].Name); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// GoogleClientByName returns one effective client, or false.
func GoogleClientByName(ctx context.Context, st *store.Store, name string) (GoogleClientView, bool, error) {
	all, err := EffectiveGoogleClients(ctx, st)
	if err != nil {
		return GoogleClientView{}, false, err
	}
	for _, v := range all {
		if v.Name == name {
			return v, true, nil
		}
	}
	return GoogleClientView{}, false, nil
}

// ShadowedGoogleClients names the stored clients the configuration's list
// hides, so startup can warn about them.
func ShadowedGoogleClients(ctx context.Context, st *store.Store) ([]string, error) {
	rows, err := st.Read().QueryContext(ctx, `SELECT name FROM google_clients ORDER BY name`)
	names, err := store.Collect(rows, err, func(r *sql.Rows) (string, error) {
		var n string
		return n, r.Scan(&n)
	})
	if err != nil {
		return nil, err
	}
	var out []string
	for _, n := range names {
		if _, ok := overridesOf(st).googleClient(n); ok {
			out = append(out, n)
		}
	}
	return out, nil
}

// GoogleClientSecret returns the secret of an effective client, or "": the
// default client's, the configuration's, or the opened stored one.
func GoogleClientSecret(ctx context.Context, st *store.Store, name string) (string, error) {
	if name == "" || name == DefaultGoogleClient {
		return EffectiveSecret[Google](ctx, st)
	}
	if c, ok := overridesOf(st).googleClient(name); ok {
		return c.ClientSecret, nil
	}
	var sealed []byte
	err := st.Read().QueryRowContext(ctx, `SELECT secret FROM google_clients WHERE name = ?`, name).Scan(&sealed)
	if errors.Is(err, sql.ErrNoRows) || err == nil && len(sealed) == 0 {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	plain, err := st.Keys.Open(store.KeySecret, googleClientSealContext(name), sealed)
	return string(plain), err
}

// ResolveGoogleClient returns the client ID and secret of an effective
// client, the configuration winning over a stored row; found is false for a
// name no client has. The default client always exists, maybe incomplete.
func ResolveGoogleClient(ctx context.Context, st *store.Store, name string) (clientID, secret string, found bool, err error) {
	if name == "" || name == DefaultGoogleClient {
		g, err := Effective[Google](ctx, st)
		if err != nil {
			return "", "", false, err
		}
		secret, err := EffectiveSecret[Google](ctx, st)
		return g.ClientID, secret, err == nil, err
	}
	if c, ok := overridesOf(st).googleClient(name); ok {
		return c.ClientID, c.ClientSecret, true, nil
	}
	var sealed []byte
	err = st.Read().QueryRowContext(ctx, `SELECT client_id, secret FROM google_clients WHERE name = ?`, name).Scan(&clientID, &sealed)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", false, nil
	}
	if err != nil {
		return "", "", false, err
	}
	if len(sealed) > 0 {
		plain, err := st.Keys.Open(store.KeySecret, googleClientSealContext(name), sealed)
		if err != nil {
			return "", "", false, err
		}
		secret = string(plain)
	}
	return clientID, secret, true, nil
}

// clientIDOwner names the client other than except that has clientID: the
// default one, one of the configuration or a stored one (also one the
// configuration hides: it applies again when the configuration drops its
// name). "" when there is none. Run it in the transaction that writes, so
// two writers cannot both find the ID free.
func clientIDOwner(ctx context.Context, q Querier, st *store.Store, clientID, except string) (string, error) {
	if clientID == "" {
		return "", nil
	}
	if except != DefaultGoogleClient {
		g, err := Get[Google](ctx, q)
		if err != nil {
			return "", err
		}
		if strings.TrimSpace(Apply(st, g).ClientID) == clientID {
			return DefaultGoogleClient, nil
		}
	}
	for _, c := range overridesOf(st).GoogleClients {
		if c.Name != except && c.ClientID == clientID {
			return c.Name, nil
		}
	}
	var name string
	err := q.QueryRowContext(ctx, `SELECT name FROM google_clients WHERE client_id = ? AND name != ? ORDER BY name LIMIT 1`, clientID, except).Scan(&name)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return name, err
}

// GoogleClientIDClashes describes the stored clients whose client_id is the
// one of the default client or of a configuration client, and a stored default
// client with the client_id of a configuration client, for a warning at
// startup: the API refuses such a pair, but the configuration can bring one.
func GoogleClientIDClashes(ctx context.Context, st *store.Store) ([]string, error) {
	g, err := Effective[Google](ctx, st)
	if err != nil {
		return nil, err
	}
	owners := map[string]string{}
	if g.ClientID != "" {
		owners[strings.TrimSpace(g.ClientID)] = DefaultGoogleClient
	}
	for _, c := range overridesOf(st).GoogleClients {
		owners[c.ClientID] = c.Name
	}
	var out []string
	if g.ClientID != "" {
		for _, c := range overridesOf(st).GoogleClients {
			if c.ClientID == strings.TrimSpace(g.ClientID) {
				out = append(out, fmt.Sprintf("the default client has the client_id of client %q", c.Name))
			}
		}
	}
	rows, err := st.Read().QueryContext(ctx, `SELECT name, client_id FROM google_clients ORDER BY name`)
	pairs, err := store.Collect(rows, err, func(r *sql.Rows) ([2]string, error) {
		var p [2]string
		return p, r.Scan(&p[0], &p[1])
	})
	if err != nil {
		return nil, err
	}
	for _, p := range pairs {
		if owner, ok := owners[p[1]]; ok && owner != p[0] {
			out = append(out, fmt.Sprintf("stored client %q has the client_id of client %q", p[0], owner))
		}
	}
	return out, nil
}

// OrphanedGoogleClients counts the accounts of each client name no client
// has any more (a client dropped from the configuration), for a warning at
// startup. Those accounts need a new sign-in.
func OrphanedGoogleClients(ctx context.Context, st *store.Store) (map[string]int, error) {
	rows, err := st.Read().QueryContext(ctx, `SELECT google_client, count(*) FROM accounts WHERE google_client != '' GROUP BY google_client ORDER BY google_client`)
	type use struct {
		name string
		n    int
	}
	uses, err := store.Collect(rows, err, func(r *sql.Rows) (use, error) {
		var u use
		return u, r.Scan(&u.name, &u.n)
	})
	if err != nil {
		return nil, err
	}
	out := map[string]int{}
	for _, u := range uses {
		if _, _, found, err := ResolveGoogleClient(ctx, st, u.name); err != nil {
			return nil, err
		} else if !found {
			out[u.name] = u.n
		}
	}
	return out, nil
}

// GuardGoogleClient refuses to change or delete a client the configuration
// manages, or the default one (edited in Settings → Google). The error says
// where the client is set; it never contains a value.
func GuardGoogleClient(st *store.Store, name string) error {
	if name == DefaultGoogleClient {
		return apperr.New(apperr.CodeInvalid, "the default client is edited in Settings → Google (the google section), not here")
	}
	if _, ok := overridesOf(st).googleClient(name); ok {
		return refusal([]string{fmt.Sprintf("client %q is set by google.clients in the configuration file", name)})
	}
	return nil
}

// PutGoogleClient creates or replaces a stored client. check sees the stored
// client, if any, in the same transaction (for If-Match). A different
// client_id is refused while accounts use the client: their refresh tokens
// belong to the old one. A new secret for the same ID is fine.
func PutGoogleClient(ctx context.Context, st *store.Store, in GoogleClientInput, check func(cur *GoogleClientView) error) (GoogleClientView, error) {
	in.Name, in.Label, in.ClientID, in.ClientSecret = strings.TrimSpace(in.Name), strings.TrimSpace(in.Label), strings.TrimSpace(in.ClientID), strings.TrimSpace(in.ClientSecret)
	if err := GuardGoogleClient(st, in.Name); err != nil {
		return GoogleClientView{}, err
	}
	var v apperr.Validation
	v.Check(googleClientName.MatchString(in.Name), "name", "must be lowercase letters, digits, - and _, starting with a letter or digit, at most 32 characters")
	v.Check(utf8.RuneCountInString(in.Label) <= 100, "label", "at most 100 characters")
	v.Check(strings.HasSuffix(in.ClientID, googleClientSuffix), "client_id", "must be an OAuth client ID ending in %s", googleClientSuffix)
	v.Check(in.ClientSecret == "" || !in.ClearClientSecret, "clear_client_secret", "give a new secret or remove it, not both")
	if err := v.Err(); err != nil {
		return GoogleClientView{}, err
	}
	var sealed []byte
	var err error
	if in.ClientSecret != "" {
		if sealed, err = st.Keys.Seal(store.KeySecret, googleClientSealContext(in.Name), []byte(in.ClientSecret)); err != nil {
			return GoogleClientView{}, err
		}
	}
	err = st.Tx(ctx, "settings.google_client.put", func(tx *sqlitedb.Tx) error {
		cur, found, err := storedGoogleClient(ctx, tx, in.Name)
		if err != nil {
			return err
		}
		var curp *GoogleClientView
		if found {
			curp = &cur
		}
		if check != nil {
			if err := check(curp); err != nil {
				return err
			}
		}
		if !found && in.ClientSecret == "" {
			var nv apperr.Validation
			nv.Check(false, "client_secret", "required for a new client")
			return nv.Err()
		}
		// Checked in the write transaction: writers are serialized, so two
		// requests cannot both find the ID free.
		if owner, err := clientIDOwner(ctx, tx, st, in.ClientID, in.Name); err != nil {
			return err
		} else if owner != "" {
			return apperr.New(apperr.CodeInvalid, "client_id: already used by the client %q; one Google client has one name", owner)
		}
		if found && (cur.ClientID != in.ClientID || in.ClearClientSecret && cur.HasClientSecret) {
			if n, err := accountsUsing(ctx, tx, in.Name); err != nil {
				return err
			} else if n > 0 && cur.ClientID != in.ClientID {
				return apperr.New(apperr.CodeConflict, "%d account(s) use this client; its client_id cannot change while they do (a new client ID is a new client: add one and reconnect the accounts)", n)
			} else if n > 0 {
				return apperr.New(apperr.CodeConflict, "%d account(s) use this client and would stop syncing without its secret; give a new secret instead, or reconnect the accounts with another client first", n)
			}
		}
		now := tx.NowMillis()
		if !found {
			if _, err := tx.ExecContext(ctx, `INSERT INTO google_clients (name, label, client_id, secret, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?)`,
				in.Name, in.Label, in.ClientID, sealed, now, now); err != nil {
				return err
			}
		} else {
			if _, err := tx.ExecContext(ctx, `UPDATE google_clients SET label = ?, client_id = ?, updated_at = ?, version = version + 1 WHERE name = ?`,
				in.Label, in.ClientID, now, in.Name); err != nil {
				return err
			}
			if sealed != nil || in.ClearClientSecret {
				if _, err := tx.ExecContext(ctx, `UPDATE google_clients SET secret = ? WHERE name = ?`, sealed, in.Name); err != nil {
					return err
				}
			}
		}
		details := map[string]any{}
		if sealed != nil {
			details["secret"] = "replaced"
			if !found {
				details["secret"] = "set"
			}
		} else if in.ClearClientSecret {
			details["secret"] = "removed"
		}
		action := "update"
		if !found {
			action = "create"
		}
		return st.Record(ctx, tx, store.Change{Kind: "google_client", Action: action, ID: in.Name, Name: in.Name, Details: details})
	})
	if err != nil {
		return GoogleClientView{}, err
	}
	out, _, err := storedGoogleClient(ctx, st.Read(), in.Name)
	if err != nil {
		return out, err
	}
	out.Accounts, err = accountsUsing(ctx, st.Read(), in.Name)
	return out, err
}

// DeleteGoogleClient removes a stored client. It is refused (409) while
// accounts use it.
func DeleteGoogleClient(ctx context.Context, st *store.Store, name string, check func(cur GoogleClientView) error) error {
	if err := GuardGoogleClient(st, name); err != nil {
		return err
	}
	return st.Tx(ctx, "settings.google_client.delete", func(tx *sqlitedb.Tx) error {
		cur, found, err := storedGoogleClient(ctx, tx, name)
		if err != nil {
			return err
		}
		if !found {
			return apperr.New(apperr.CodeNotFound, "Google client %q not found", name)
		}
		if check != nil {
			if err := check(cur); err != nil {
				return err
			}
		}
		if n, err := accountsUsing(ctx, tx, name); err != nil {
			return err
		} else if n > 0 {
			return apperr.New(apperr.CodeConflict, "%d account(s) use this client: reconnect them with another client or remove them first", n)
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM google_clients WHERE name = ?`, name); err != nil {
			return err
		}
		return st.Record(ctx, tx, store.Change{Kind: "google_client", Action: "delete", ID: name, Name: name})
	})
}
