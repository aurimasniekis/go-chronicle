// Package connector builds provider clients for accounts and connects new
// ones: Google through OAuth 2.0 with PKCE, CalDAV with a URL, username and
// password checked by discovery.
package connector

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"time"

	"golang.org/x/oauth2"

	"github.com/aurimasniekis/go-x/apperr"
	"github.com/aurimasniekis/go-x/netpolicy"
	"github.com/aurimasniekis/go-x/sqlitedb"

	"github.com/aurimasniekis/go-chronicle/internal/catalog"
	"github.com/aurimasniekis/go-chronicle/internal/provider"
	"github.com/aurimasniekis/go-chronicle/internal/provider/caldav"
	"github.com/aurimasniekis/go-chronicle/internal/provider/google"
	"github.com/aurimasniekis/go-chronicle/internal/settings"
	"github.com/aurimasniekis/go-chronicle/internal/store"
)

// CallbackPath is where Google sends the browser back.
const CallbackPath = "/api/v1/accounts/google/callback"

// Connector builds and caches provider clients.
type Connector struct {
	st        *store.Store
	cat       *catalog.Catalog
	log       *slog.Logger
	publicURL string

	// GoogleAPIBase and GoogleEndpoint replace Google's URLs (tests).
	GoogleAPIBase  string
	GoogleEndpoint *oauth2.Endpoint
	// GoogleHTTP is the client for Google (default: 30 s timeout).
	GoogleHTTP *http.Client

	mu    sync.Mutex
	cache map[string]provider.Provider
}

// New returns a connector.
func New(st *store.Store, cat *catalog.Catalog, publicURL string, log *slog.Logger) *Connector {
	return &Connector{st: st, cat: cat, log: log, publicURL: strings.TrimSuffix(publicURL, "/"), cache: map[string]provider.Provider{},
		GoogleHTTP: &http.Client{Timeout: 30 * time.Second}}
}

// Invalidate drops the cached client of an account (its settings or
// credentials changed).
func (c *Connector) Invalidate(accountID string) {
	c.mu.Lock()
	delete(c.cache, accountID)
	c.mu.Unlock()
}

// InvalidateAll drops every cached client (provider settings changed).
func (c *Connector) InvalidateAll() {
	c.mu.Lock()
	c.cache = map[string]provider.Provider{}
	c.mu.Unlock()
}

// Provider returns the client of an account.
func (c *Connector) Provider(ctx context.Context, acc catalog.Account) (provider.Provider, error) {
	c.mu.Lock()
	p, ok := c.cache[acc.ID]
	c.mu.Unlock()
	if ok {
		return p, nil
	}
	creds, err := c.cat.Credentials(ctx, acc.ID)
	if err != nil {
		return nil, err
	}
	if len(creds) == 0 {
		return nil, &provider.Error{Kind: provider.KindAuth, Msg: "no credentials are stored; reconnect the account"}
	}
	switch acc.Provider {
	case provider.Google:
		p, err = c.google(ctx, acc, creds)
	case provider.CalDAV:
		p, err = c.caldav(ctx, acc, creds)
	default:
		err = fmt.Errorf("unknown provider %q", acc.Provider)
	}
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	c.cache[acc.ID] = p
	c.mu.Unlock()
	return p, nil
}

// unknownClientError is a Google OAuth client name that names no client.
type unknownClientError struct{ name string }

func (e unknownClientError) Error() string {
	return fmt.Sprintf("the Google client %q is not configured", e.name)
}

// oauthConfig is the OAuth configuration of the named Google client ("":
// the default one): the default client of Settings → Google, one of
// google.clients in the configuration or a stored one. The settings
// returned hold the switches all clients share (write, push).
func (c *Connector) oauthConfig(ctx context.Context, client string) (*oauth2.Config, settings.Google, error) {
	if client == "" {
		client = settings.DefaultGoogleClient
	}
	g, err := settings.Effective[settings.Google](ctx, c.st)
	if err != nil {
		return nil, g, err
	}
	clientID, secret, found, err := settings.ResolveGoogleClient(ctx, c.st, client)
	switch {
	case err != nil:
		return nil, g, err
	case !found:
		return nil, g, apperr.Wrap(apperr.CodeConflict, unknownClientError{client}, "%s", unknownClientError{client}.Error())
	case client == settings.DefaultGoogleClient && (clientID == "" || secret == ""):
		return nil, g, apperr.New(apperr.CodeConflict, "set the Google OAuth client ID and secret in Settings → Google first")
	case clientID == "" || secret == "":
		return nil, g, apperr.New(apperr.CodeConflict, "the Google client %q has no client ID or secret; complete it in Settings → Google", client)
	}
	ep := google.Endpoint
	if c.GoogleEndpoint != nil {
		ep = *c.GoogleEndpoint
	}
	return &oauth2.Config{ClientID: clientID, ClientSecret: secret, Endpoint: ep, RedirectURL: c.publicURL + CallbackPath,
		Scopes: google.Scopes(g.Write)}, g, nil
}

// google builds the client of a Google account with the OAuth client that
// issued its refresh token: a token used with another client fails.
func (c *Connector) google(ctx context.Context, acc catalog.Account, creds []byte) (provider.Provider, error) {
	cfg, _, err := c.oauthConfig(ctx, acc.GoogleClient)
	if err != nil {
		msg := err.Error()
		if unknown := (unknownClientError{}); errors.As(err, &unknown) {
			msg = unknown.Error() + "; reconnect the account with another client"
		}
		return nil, &provider.Error{Kind: provider.KindAuth, Msg: msg}
	}
	var tok oauth2.Token
	if err := json.Unmarshal(creds, &tok); err != nil {
		return nil, &provider.Error{Kind: provider.KindAuth, Msg: "the stored Google authorization cannot be read; reconnect the account"}
	}
	return google.New(context.WithoutCancel(ctx), google.Config{OAuth: cfg, Token: &tok, Write: acc.Config.Write, APIBase: c.GoogleAPIBase, HTTP: c.GoogleHTTP})
}

// caldavPolicy is the outbound policy of CalDAV requests.
func (c *Connector) caldavPolicy(ctx context.Context) (netpolicy.Policy, time.Duration, error) {
	s, err := settings.Get[settings.CalDAV](ctx, c.st.Read())
	if err != nil {
		return netpolicy.Policy{}, 0, err
	}
	var p netpolicy.Policy
	for _, n := range s.AllowedNetworks {
		if pre, err := netip.ParsePrefix(n); err == nil {
			p.AllowPrefixes = append(p.AllowPrefixes, pre)
		}
	}
	if s.AllowHTTP {
		p.AllowHTTP = func(string) bool { return true }
	}
	return p, time.Duration(s.TimeoutSeconds) * time.Second, nil
}

func (c *Connector) caldavClient(ctx context.Context, rawURL, user, pass, email, home string) (*caldav.Client, error) {
	pol, timeout, err := c.caldavPolicy(ctx)
	if err != nil {
		return nil, err
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, provider.Errorf(provider.KindInvalid, "the URL cannot be read")
	}
	if err := pol.CheckURL(u); err != nil {
		msg := err.Error()
		if u.Scheme == "http" {
			msg = "plain http is not allowed; use https, or allow http in Settings → CalDAV for a server on a trusted network"
		} else if errors.Is(err, netpolicy.ErrBlockedAddress) || strings.Contains(msg, "address") {
			msg = "the server's address is private; add its network in Settings → CalDAV"
		}
		return nil, provider.Errorf(provider.KindForbidden, "%s", msg)
	}
	cl, err := caldav.New(caldav.Config{URL: rawURL, Username: user, Password: pass, Email: email, HTTP: pol.Client(timeout)})
	if err != nil {
		return nil, err
	}
	if home != "" {
		cl.SetHome(home)
	}
	return cl, nil
}

func (c *Connector) caldav(ctx context.Context, acc catalog.Account, creds []byte) (provider.Provider, error) {
	return c.caldavClient(ctx, acc.Config.URL, acc.Config.Username, string(creds), acc.Email, acc.Config.Home)
}

// CalDAVInput connects a CalDAV account.
type CalDAVInput struct {
	Name     string `json:"name" maxLength:"100" doc:"Default: the username and host"`
	URL      string `json:"url" maxLength:"2000" doc:"Server or calendar home URL, such as https://dav.example.com/"`
	Username string `json:"username" maxLength:"200"`
	Password string `json:"password" maxLength:"1000" writeOnly:"true"`
	Email    string `json:"email,omitempty" maxLength:"320" doc:"Your calendar address, to recognize your attendee entry in invitations"`
}

// ConnectCalDAV checks the credentials by discovery and stores the account.
func (c *Connector) ConnectCalDAV(ctx context.Context, in CalDAVInput) (catalog.Account, error) {
	var v apperr.Validation
	in.URL = strings.TrimSpace(in.URL)
	v.Check(in.URL != "", "url", "must not be empty")
	v.Check(in.Username != "", "username", "must not be empty")
	v.Check(in.Password != "", "password", "must not be empty")
	if err := v.Err(); err != nil {
		return catalog.Account{}, err
	}
	cl, err := c.caldavClient(ctx, in.URL, in.Username, in.Password, in.Email, "")
	if err != nil {
		return catalog.Account{}, apperr.New(apperr.CodeInvalid, "%s", err.Error())
	}
	home, err := cl.Discover(ctx)
	if err != nil {
		return catalog.Account{}, apperr.New(apperr.CodeInvalid, "the CalDAV server could not be used: %s", err.Error())
	}
	u, _ := url.Parse(in.URL)
	name := strings.TrimSpace(in.Name)
	if name == "" {
		name = in.Username + "@" + u.Hostname()
	}
	acc, _, err := c.cat.CreateAccount(ctx, catalog.NewAccount{
		Provider: provider.CalDAV, Name: name, Identity: in.Username + "@" + u.Host + home, Email: strings.TrimSpace(in.Email),
		Config:      catalog.AccountConfig{URL: in.URL, Username: in.Username, Home: home},
		Credentials: []byte(in.Password), Hint: "password for " + in.Username,
	})
	if err != nil {
		return acc, err
	}
	c.Invalidate(acc.ID)
	// The account is stored: listing its calendars is the server's own work.
	return acc, c.Refresh(store.OwnWork(ctx), acc.ID)
}

// Refresh lists an account's calendars again.
func (c *Connector) Refresh(ctx context.Context, accountID string) error {
	acc, err := c.cat.Account(ctx, accountID)
	if err != nil {
		return err
	}
	p, err := c.Provider(ctx, acc)
	if err == nil {
		var infos []provider.CalendarInfo
		if infos, err = p.ListCalendars(ctx); err == nil {
			_, err = c.cat.Discovered(ctx, acc.ID, infos)
		}
	}
	if store.IsRefused(err) {
		return err // says nothing about the account
	}
	if err != nil {
		status := catalog.StatusError
		if provider.KindOf(err) == provider.KindAuth {
			status = catalog.StatusNeedsReauth
		}
		_ = c.cat.SetAccountStatus(ctx, acc.ID, status, errorMessage(err), false)
		return apperr.New(apperr.CodeUnavailable, "listing the calendars failed: %s", errorMessage(err))
	}
	// The calendars are stored: saving the status is the server's own work.
	return c.cat.SetAccountStatus(store.OwnWork(ctx), acc.ID, catalog.StatusOK, "", false)
}

func errorMessage(err error) string {
	var pe *provider.Error
	if errors.As(err, &pe) {
		return pe.Error()
	}
	return err.Error()
}

// Test checks that an account's credentials still work.
func (c *Connector) Test(ctx context.Context, accountID string) error {
	acc, err := c.cat.Account(ctx, accountID)
	if err != nil {
		return err
	}
	c.Invalidate(acc.ID)
	p, err := c.Provider(ctx, acc)
	if err == nil {
		_, err = p.ListCalendars(ctx)
	}
	if err != nil {
		return apperr.New(apperr.CodeUnavailable, "%s", errorMessage(err))
	}
	return nil
}

// UpdateCalDAVAccount changes a CalDAV account and its password, checking the
// password first and storing both in one transaction; check sees the current
// account. in.Credentials and in.Hint are set from password.
func (c *Connector) UpdateCalDAVAccount(ctx context.Context, id string, in catalog.AccountUpdate, password string, check func(catalog.Account) error) (catalog.Account, error) {
	acc, err := c.cat.Account(ctx, id)
	if err != nil {
		return acc, err
	}
	if check != nil {
		if err := check(acc); err != nil {
			return acc, err
		}
	}
	if acc.Provider != provider.CalDAV {
		return acc, apperr.New(apperr.CodeInvalid, "only CalDAV accounts have a password; reconnect Google accounts instead")
	}
	cl, err := c.caldavClient(ctx, acc.Config.URL, acc.Config.Username, password, strings.TrimSpace(in.Email), "")
	if err != nil {
		return acc, apperr.New(apperr.CodeInvalid, "%s", err.Error())
	}
	if _, err := cl.Discover(ctx); err != nil {
		return acc, apperr.New(apperr.CodeInvalid, "the new password does not work: %s", errorMessage(err))
	}
	in.Credentials, in.Hint = []byte(password), "password for "+acc.Config.Username
	acc, err = c.cat.UpdateAccount(ctx, acc.ID, in, check)
	c.Invalidate(id)
	return acc, err
}

func stateHash(state string) string {
	sum := sha256.Sum256([]byte(state))
	return hex.EncodeToString(sum[:])
}

// StartGoogle begins connecting a Google account with the named OAuth
// client ("": the default one): it returns the URL to send the browser to.
// The state is bound to the person's session and records the client, which
// the callback uses; an unknown or incomplete client is a conflict.
func (c *Connector) StartGoogle(ctx context.Context, userID, sessionID, client string) (string, error) {
	if client = strings.TrimSpace(client); client == "" {
		client = settings.DefaultGoogleClient
	}
	cfg, _, err := c.oauthConfig(ctx, client)
	if err != nil {
		return "", err
	}
	if !strings.HasPrefix(c.publicURL, "https://") && !strings.Contains(c.publicURL, "://localhost") && !strings.Contains(c.publicURL, "://127.0.0.1") {
		return "", apperr.New(apperr.CodeConflict, "Google needs an https external URL (or localhost) to return to; set http.external_url")
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	state := base64.RawURLEncoding.EncodeToString(raw)
	verifier := oauth2.GenerateVerifier()
	sealed, err := c.st.Keys.Seal(store.KeySecret, []byte("oauth:"+stateHash(state)), []byte(verifier))
	if err != nil {
		return "", err
	}
	err = c.st.Tx(ctx, "oauth.start", func(tx *sqlitedb.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM oauth_states WHERE expires_at < ?`, tx.NowMillis()); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO oauth_states (state_hash, user_id, session_id, verifier, google_client, expires_at, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?)`,
			stateHash(state), userID, sessionID, sealed, client, tx.NowMillis()+(10*time.Minute).Milliseconds(), tx.NowMillis())
		return err
	})
	if err != nil {
		return "", err
	}
	return cfg.AuthCodeURL(state, oauth2.AccessTypeOffline, oauth2.ApprovalForce, oauth2.S256ChallengeOption(verifier)), nil
}

// GoogleError is why connecting a Google account failed, with the code the
// calendars page shows a sentence for.
type GoogleError struct {
	Code string
	Err  error
}

func (e *GoogleError) Error() string { return e.Err.Error() }

// Unwrap returns the cause.
func (e *GoogleError) Unwrap() error { return e.Err }

func googleError(reason string, code apperr.Code, format string, args ...any) error {
	return &GoogleError{Code: reason, Err: apperr.New(code, format, args...)}
}

// CancelGoogle ends a sign-in that Google answered with an error: its state
// can't be used again. A state of another session stays.
func (c *Connector) CancelGoogle(ctx context.Context, userID, sessionID, state string) error {
	return c.st.Tx(ctx, "oauth.cancel", func(tx *sqlitedb.Tx) error {
		_, err := tx.ExecContext(ctx, `DELETE FROM oauth_states WHERE state_hash = ? AND user_id = ? AND session_id = ?`,
			stateHash(state), userID, sessionID)
		return err
	})
}

// FinishGoogle completes the connection with the code Google returned.
func (c *Connector) FinishGoogle(ctx context.Context, userID, sessionID, state, code string) (catalog.Account, error) {
	var owner, session, client string
	var sealed []byte
	var expires int64
	err := c.st.Tx(ctx, "oauth.finish", func(tx *sqlitedb.Tx) error {
		err := tx.QueryRowContext(ctx, `SELECT user_id, session_id, verifier, google_client, expires_at FROM oauth_states WHERE state_hash = ?`,
			stateHash(state)).Scan(&owner, &session, &sealed, &client, &expires)
		if err != nil {
			return googleError("expired", apperr.CodeInvalid, "the sign-in with Google is unknown or was already used; start again")
		}
		// Another session can't use up the state.
		if owner != userID || session != sessionID {
			return googleError("expired", apperr.CodeForbidden, "the sign-in with Google was started in another session")
		}
		_, err = tx.ExecContext(ctx, `DELETE FROM oauth_states WHERE state_hash = ?`, stateHash(state))
		return err
	})
	if err != nil {
		return catalog.Account{}, err
	}
	if time.Now().UnixMilli() > expires {
		return catalog.Account{}, googleError("expired", apperr.CodeInvalid, "the sign-in with Google took too long; start again")
	}
	verifier, err := c.st.Keys.Open(store.KeySecret, []byte("oauth:"+stateHash(state)), sealed)
	if err != nil {
		return catalog.Account{}, err
	}
	// The code is exchanged with the client the sign-in was started with.
	cfg, g, err := c.oauthConfig(ctx, client)
	if errors.As(err, new(unknownClientError)) {
		return catalog.Account{}, googleError("client", apperr.CodeConflict, "the Google client was removed while you were signing in; start again")
	}
	// A client that is not set up is a conflict; anything else, such as settings
	// that cannot be read, says nothing about the client.
	if apperr.CodeOf(err) == apperr.CodeConflict {
		return catalog.Account{}, &GoogleError{Code: "client", Err: err}
	}
	if err != nil {
		return catalog.Account{}, err
	}
	xctx := context.WithValue(ctx, oauth2.HTTPClient, c.GoogleHTTP)
	tok, err := cfg.Exchange(xctx, code, oauth2.VerifierOption(string(verifier)))
	if err != nil {
		var re *oauth2.RetrieveError
		if errors.As(err, &re) {
			return catalog.Account{}, googleError("refused", apperr.CodeInvalid, "Google refused the authorization: %s", re.ErrorCode)
		}
		return catalog.Account{}, googleError("unavailable", apperr.CodeUnavailable, "Google could not be reached")
	}
	if tok.RefreshToken == "" {
		return catalog.Account{}, googleError("no_refresh_token", apperr.CodeInvalid, "Google returned no refresh token; remove Chronicle's access in your Google account and connect again")
	}
	scopes, _ := tok.Extra("scope").(string)
	write := g.Write && strings.Contains(scopes, google.ScopeEvents)
	if scopes != "" && !strings.Contains(scopes, "calendar") {
		return catalog.Account{}, googleError("no_calendar_access", apperr.CodeInvalid, "Chronicle was not given access to your calendars; allow it on Google's page")
	}
	cl, err := google.New(context.WithoutCancel(ctx), google.Config{OAuth: cfg, Token: tok, Write: write, APIBase: c.GoogleAPIBase, HTTP: c.GoogleHTTP})
	if err != nil {
		return catalog.Account{}, err
	}
	email, err := cl.PrimaryEmail(ctx)
	if err != nil {
		return catalog.Account{}, googleError("unavailable", apperr.CodeUnavailable, "reading the Google account failed: %s", errorMessage(err))
	}
	stored, _ := json.Marshal(&oauth2.Token{RefreshToken: tok.RefreshToken, TokenType: tok.TokenType}) //nolint:gosec // G117: the refresh token is the credential, stored sealed
	up, err := c.cat.UpsertAccount(ctx, catalog.NewAccount{
		Provider: provider.Google, Name: email, Identity: email, Email: email,
		Config:      catalog.AccountConfig{Write: write, Scopes: strings.Fields(scopes)},
		Credentials: stored, Hint: "Google refresh token for " + email, GoogleClient: client,
	})
	acc := up.Account
	if err != nil {
		return acc, err
	}
	c.Invalidate(acc.ID)
	// One account per Google address: a sign-in through another client moved
	// the account to it, and the old client's token is revoked, best effort.
	c.revokeSuperseded(ctx, acc.ID, up.Superseded, tok.RefreshToken)
	// The account is stored: listing its calendars is the server's own work.
	if err := c.Refresh(store.OwnWork(ctx), acc.ID); err != nil {
		c.log.Warn("listing the calendars of a new Google account failed", "account", acc.ID, "error", err)
	}
	return c.cat.Account(ctx, acc.ID)
}

// revokeSuperseded revokes the refresh token a reconnect through another
// client replaced. A failure is only logged: the account already works with
// its new token.
func (c *Connector) revokeSuperseded(ctx context.Context, accountID string, creds []byte, current string) {
	var tok oauth2.Token
	if len(creds) == 0 || json.Unmarshal(creds, &tok) != nil || tok.RefreshToken == "" || tok.RefreshToken == current {
		return
	}
	if err := google.Revoke(context.WithoutCancel(ctx), c.GoogleHTTP, tok.RefreshToken); err != nil {
		c.log.Warn("revoking the Google authorization of the previous client failed", "account", accountID, "error", err)
	}
}

// GoogleRevoker reads the account's Google refresh token now and returns
// what revokes it at Google, for after the account is removed: a removal
// that fails then leaves a working account. For other providers, and
// without a token, it does nothing.
func (c *Connector) GoogleRevoker(ctx context.Context, acc catalog.Account) func(context.Context) {
	if acc.Provider != provider.Google {
		return func(context.Context) {}
	}
	creds, err := c.cat.Credentials(ctx, acc.ID)
	var tok oauth2.Token
	if err != nil || len(creds) == 0 || json.Unmarshal(creds, &tok) != nil || tok.RefreshToken == "" {
		return func(context.Context) {}
	}
	return func(ctx context.Context) {
		if err := google.Revoke(ctx, c.GoogleHTTP, tok.RefreshToken); err != nil {
			c.log.Warn("revoking the Google authorization failed", "account", acc.ID, "error", err)
		}
	}
}
