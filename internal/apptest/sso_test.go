package apptest_test

import (
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/aurimasniekis/go-x/audit"
	"github.com/aurimasniekis/go-x/auditchain"
	"github.com/aurimasniekis/go-x/auth/oidc"
	"github.com/aurimasniekis/go-x/auth/oidc/oidctest"
	"github.com/aurimasniekis/go-x/auth/otp"
	"github.com/aurimasniekis/go-x/config"

	"github.com/aurimasniekis/go-chronicle/internal/app"
	"github.com/aurimasniekis/go-chronicle/internal/apptest"
	gcfg "github.com/aurimasniekis/go-chronicle/internal/config"
)

const ssoStart = "/api/v1/auth/sso/porch/start"

// ssoServer runs Chronicle with single sign-on through idp, configured the
// way the deployment does it (provider "porch"), plus changes.
func ssoServer(t *testing.T, idp *oidctest.IDP, change ...func(*gcfg.OIDC)) *apptest.Server {
	t.Helper()
	return apptest.NewWith(t, func(o *app.Options) { o.OIDC = []oidc.Option{oidc.WithNetPolicy(idp.NetPolicy())} },
		func(c *gcfg.Config) {
			c.Auth.OIDC = gcfg.OIDC{
				// A trailing slash is tolerated: the provider's issuer has none.
				Issuer: idp.Issuer() + "/", ClientID: idp.ClientID(), ClientSecret: config.NewSecret(idp.ClientSecret()),
				Label: "Porch", AllowPrivateNetwork: true, InsecureHTTPIssuerForTests: true,
			}
			for _, f := range change {
				f(&c.Auth.OIDC)
			}
			if err := c.Auth.OIDC.Validate(); err != nil {
				t.Fatal(err)
			}
		})
}

// redirect sends a GET without following the answer, which must be a 303,
// and returns where it points.
func redirect(t *testing.T, c *apptest.Client, path string) *url.URL {
	t.Helper()
	res := c.Do(t.Context(), http.MethodGet, path, nil, nil)
	_ = res.Body.Close()
	if res.StatusCode != http.StatusSeeOther {
		t.Fatalf("GET %s: %d, want 303", path, res.StatusCode)
	}
	loc, err := res.Location()
	if err != nil {
		t.Fatal(err)
	}
	return loc
}

// finish plays the identity provider and returns the callback's redirect.
func finish(t *testing.T, idp *oidctest.IDP, c *apptest.Client, authURL string) *url.URL {
	t.Helper()
	cb := idp.Authorize(t.Context(), authURL)
	return redirect(t, c, cb.RequestURI())
}

// signInSSO runs a whole sign-in in browser b and returns where it ended.
func signInSSO(t *testing.T, idp *oidctest.IDP, b *apptest.Client, next string) *url.URL {
	t.Helper()
	path := ssoStart
	if next != "" {
		path += "?next=" + url.QueryEscape(next)
	}
	return finish(t, idp, b, redirect(t, b, path).String())
}

type me struct {
	Authenticated bool `json:"authenticated"`
	User          *struct {
		ID       string `json:"id"`
		Username string `json:"username"`
	} `json:"user"`
	Roles     []string `json:"roles"`
	Limited   bool     `json:"limited"`
	Providers []struct {
		ID    string `json:"id"`
		Label string `json:"label"`
	} `json:"providers"`
	Identities int `json:"identities"`
}

func whoami(t *testing.T, c *apptest.Client) me {
	t.Helper()
	var m me
	c.Want(http.StatusOK, http.MethodGet, "/api/v1/auth/me", nil, &m)
	return m
}

type identities struct {
	Identities []struct {
		ID       string `json:"id"`
		Issuer   string `json:"issuer"`
		Provider string `json:"provider"`
		Label    string `json:"label"`
	} `json:"identities"`
}

// audited returns the audit events of an action, oldest first.
func audited(t *testing.T, s *apptest.Server, action string) []audit.Event {
	t.Helper()
	recs, err := s.Store.Chain.Query(t.Context(), auditchain.Filter{Action: action})
	if err != nil {
		t.Fatal(err)
	}
	out := make([]audit.Event, 0, len(recs))
	for _, r := range recs {
		out = append(out, r.Event)
	}
	return out
}

func lastAudit(t *testing.T, s *apptest.Server, action string) audit.Event {
	t.Helper()
	evs := audited(t, s, action)
	if len(evs) == 0 {
		t.Fatalf("no %s audit event", action)
	}
	return evs[len(evs)-1]
}

func failedWith(t *testing.T, loc *url.URL, flag string) {
	t.Helper()
	if loc.Path != "/sign-in" || loc.Query().Get("sso_error") != flag {
		t.Fatalf("ended at %s, want /sign-in?sso_error=%s", loc, flag)
	}
}

// A user links their provider identity, then signs in with it; after
// unlinking, the identity no longer signs in. Every step is audited.
func TestSSOLinkedIdentitySignsIn(t *testing.T) {
	idp := oidctest.New(t)
	s := ssoServer(t, idp)

	anon := whoami(t, s.Anonymous())
	if len(anon.Providers) != 1 || anon.Providers[0].ID != "porch" || anon.Providers[0].Label != "Porch" {
		t.Fatalf("sign-in page providers: %+v", anon.Providers)
	}

	admin := s.Admin()
	var start struct {
		URL string `json:"url"`
	}
	admin.Want(http.StatusOK, http.MethodPost, "/api/v1/auth/sso/porch/link", nil, &start)
	if loc := finish(t, idp, admin.NoRedirects(), start.URL); loc.Path != "/" || loc.RawQuery != "" {
		t.Fatalf("link ended at %s", loc)
	}
	// The link flow asks the provider for a fresh sign-in.
	if q := idp.LastAuthRequest(); q.Get("prompt") != "login" {
		t.Errorf("link authorization request: prompt=%q, want login", q.Get("prompt"))
	}
	if ev := lastAudit(t, s, "identity.link"); ev.Outcome != audit.OutcomeSuccess || ev.Actor.Name != apptest.AdminName {
		t.Fatalf("identity.link audit: %+v", ev)
	}
	var ids identities
	admin.Want(http.StatusOK, http.MethodGet, "/api/v1/auth/identities", nil, &ids)
	if len(ids.Identities) != 1 || ids.Identities[0].Provider != "porch" || ids.Identities[0].Label != "Porch" ||
		ids.Identities[0].Issuer != idp.Issuer() {
		t.Fatalf("identities: %+v", ids)
	}

	browser := s.Anonymous().NoRedirects()
	if loc := signInSSO(t, idp, browser, "/calendars"); loc.Path != "/calendars" {
		t.Fatalf("sign-in ended at %s", loc)
	}
	m := whoami(t, browser)
	if !m.Authenticated || m.User == nil || m.User.Username != apptest.AdminName || m.Limited || m.Identities != 1 {
		t.Fatalf("after single sign-on: %+v", m)
	}
	ev := lastAudit(t, s, "login")
	if ev.Outcome != audit.OutcomeSuccess || ev.Actor.Name != apptest.AdminName || ev.Details["method"] != "oidc" {
		t.Fatalf("login audit: %+v", ev)
	}

	admin.Want(http.StatusNoContent, http.MethodDelete, "/api/v1/auth/identities/"+ids.Identities[0].ID, nil, nil)
	if ev := lastAudit(t, s, "identity.unlink"); ev.Outcome != audit.OutcomeSuccess {
		t.Fatalf("identity.unlink audit: %+v", ev)
	}
	// The session the identity started ends with the link.
	if whoami(t, browser).Authenticated {
		t.Error("the single sign-on session survived the unlink")
	}
	failedWith(t, signInSSO(t, idp, s.Anonymous().NoRedirects(), ""), "not_allowed")
}

// In link mode (the default) an identity nobody linked is refused and no
// account is created.
func TestSSOUnknownIdentityRefusedInLinkMode(t *testing.T) {
	idp := oidctest.New(t)
	idp.ModifyClaims(func(c map[string]any) { c["sub"] = "stranger"; c["preferred_username"] = "stranger" })
	s := ssoServer(t, idp)

	b := s.Anonymous().NoRedirects()
	failedWith(t, signInSSO(t, idp, b, ""), "not_allowed")
	if whoami(t, b).Authenticated {
		t.Fatal("an unknown identity got a session")
	}
	ev := lastAudit(t, s, "login")
	if ev.Outcome != audit.OutcomeDenied || ev.Reason != "sso_unknown_identity" || ev.Details["issuer"] != idp.Issuer() {
		t.Fatalf("login audit: %+v", ev)
	}
	if n := len(audited(t, s, "user.signup")); n != 0 {
		t.Fatalf("%d accounts were created", n)
	}
	var users struct {
		Items []struct {
			Username string `json:"username"`
		} `json:"items"`
	}
	s.Admin().Want(http.StatusOK, http.MethodGet, "/api/v1/users", nil, &users)
	if len(users.Items) != 1 {
		t.Fatalf("users: %+v", users.Items)
	}
}

// In jit mode a first sign-in that passes the rules creates an account with
// the configured role; one that does not is refused.
func TestSSOJustInTimeProvisioning(t *testing.T) {
	idp := oidctest.New(t)
	idp.ModifyClaims(func(c map[string]any) { c["sub"] = "new-1"; c["preferred_username"] = "dana" })
	s := ssoServer(t, idp, func(o *gcfg.OIDC) {
		o.Provisioning, o.JITRole, o.EmailDomains = gcfg.ProvisionJIT, "reviewer", []string{"example.com"}
	})

	b := s.Anonymous().NoRedirects()
	if loc := signInSSO(t, idp, b, ""); loc.Path != "/" || loc.RawQuery != "" {
		t.Fatalf("sign-in ended at %s", loc)
	}
	m := whoami(t, b)
	if !m.Authenticated || m.User == nil || m.User.Username != "dana" || !slices.Equal(m.Roles, []string{"reviewer"}) {
		t.Fatalf("provisioned user: %+v (roles %v)", m.User, m.Roles)
	}
	if ev := lastAudit(t, s, "user.signup"); ev.Outcome != audit.OutcomeSuccess || ev.Details["method"] != "oidc" {
		t.Fatalf("user.signup audit: %+v", ev)
	}
	if ev := lastAudit(t, s, "login"); ev.Outcome != audit.OutcomeSuccess || ev.Actor.Name != "dana" {
		t.Fatalf("login audit: %+v", ev)
	}
	// The second sign-in finds the same account.
	b2 := s.Anonymous().NoRedirects()
	signInSSO(t, idp, b2, "")
	if m2 := whoami(t, b2); m2.User == nil || m2.User.ID != m.User.ID {
		t.Fatalf("second sign-in: %+v", m2.User)
	}
	if n := len(audited(t, s, "user.signup")); n != 1 {
		t.Fatalf("%d sign-ups, want 1", n)
	}

	// An address outside email_domains gets no account.
	idp.ModifyClaims(func(c map[string]any) { c["sub"] = "new-2"; c["email"] = "eve@elsewhere.example" })
	failedWith(t, signInSSO(t, idp, s.Anonymous().NoRedirects(), ""), "not_allowed")
	if ev := lastAudit(t, s, "login"); ev.Outcome != audit.OutcomeDenied || ev.Reason != "sso_jit_email_domain" {
		t.Fatalf("login audit: %+v", ev)
	}
}

// Callbacks with a forged or replayed state, from another browser, or with a
// token from another issuer are refused and audited.
func TestSSOBadStateOrIssuerRefused(t *testing.T) {
	idp := oidctest.New(t)
	s := ssoServer(t, idp)
	// Link the default identity, so that only the checks can refuse it.
	admin := s.Admin()
	var start struct {
		URL string `json:"url"`
	}
	admin.Want(http.StatusOK, http.MethodPost, "/api/v1/auth/sso/porch/link", nil, &start)
	finish(t, idp, admin.NoRedirects(), start.URL)

	refused := func(t *testing.T, b *apptest.Client, callback string) {
		t.Helper()
		before := len(audited(t, s, "login"))
		failedWith(t, redirect(t, b, callback), "failed")
		if whoami(t, b).Authenticated {
			t.Fatal("the browser got a session")
		}
		evs := audited(t, s, "login")
		if len(evs) != before+1 || evs[len(evs)-1].Outcome != audit.OutcomeFailure || evs[len(evs)-1].Reason != "sso_refused" {
			t.Fatalf("login audit: %+v", evs[before:])
		}
	}
	callback := func(t *testing.T, b *apptest.Client) *url.URL {
		t.Helper()
		return idp.Authorize(t.Context(), redirect(t, b, ssoStart).String())
	}

	t.Run("forged state", func(t *testing.T) {
		b := s.Anonymous().NoRedirects()
		cb := callback(t, b)
		q := cb.Query()
		q.Set("state", "forged"+q.Get("state"))
		cb.RawQuery = q.Encode()
		refused(t, b, cb.RequestURI())
	})
	t.Run("replayed state", func(t *testing.T) {
		b := s.Anonymous().NoRedirects()
		cb := callback(t, b)
		if loc := redirect(t, b, cb.RequestURI()); loc.Path != "/" {
			t.Fatalf("first use ended at %s", loc)
		}
		refused(t, s.Anonymous().NoRedirects(), cb.RequestURI())
	})
	t.Run("another browser", func(t *testing.T) {
		cb := callback(t, s.Anonymous().NoRedirects())
		refused(t, s.Anonymous().NoRedirects(), cb.RequestURI())
	})
	t.Run("token from another issuer", func(t *testing.T) {
		idp.ModifyClaims(func(c map[string]any) { c["iss"] = "https://porch.example.com" })
		defer idp.ResetClaims()
		b := s.Anonymous().NoRedirects()
		refused(t, b, callback(t, b).RequestURI())
	})
	t.Run("issuer parameter of another provider", func(t *testing.T) {
		b := s.Anonymous().NoRedirects()
		cb := callback(t, b)
		q := cb.Query()
		q.Set("iss", "https://porch.example.com")
		cb.RawQuery = q.Encode()
		refused(t, b, cb.RequestURI())
	})
}

// With require_second_factor, a user with two-factor authentication gets a
// limited session from single sign-on until they send their code.
func TestSSOSecondFactorRequired(t *testing.T) {
	idp := oidctest.New(t)
	s := ssoServer(t, idp, func(o *gcfg.OIDC) { o.RequireSecondFactor = true })
	admin := s.Admin()
	var start struct {
		URL string `json:"url"`
	}
	admin.Want(http.StatusOK, http.MethodPost, "/api/v1/auth/sso/porch/link", nil, &start)
	finish(t, idp, admin.NoRedirects(), start.URL)
	enableTOTP(t, admin)

	b := s.Anonymous().NoRedirects()
	signInSSO(t, idp, b, "")
	if m := whoami(t, b); !m.Authenticated || !m.Limited {
		t.Fatalf("after single sign-on with two-factor on: %+v", m)
	}
	if ev := lastAudit(t, s, "login"); ev.Details["second_factor_pending"] != true {
		t.Fatalf("login audit: %+v", ev)
	}
}

// enableTOTP turns two-factor authentication on for the signed-in user.
func enableTOTP(t *testing.T, c *apptest.Client) {
	t.Helper()
	var en struct {
		Secret string `json:"secret"`
	}
	c.Want(http.StatusOK, http.MethodPost, "/api/v1/auth/2fa/enroll", nil, &en)
	secret, err := otp.DecodeSecret(en.Secret)
	if err != nil {
		t.Fatal(err)
	}
	var totp otp.TOTP
	code := totp.Code(secret, totp.Step(time.Now()))
	c.Want(http.StatusOK, http.MethodPost, "/api/v1/auth/2fa/confirm", map[string]string{"code": code}, nil)
}

// Without an issuer there is no provider and no SSO endpoint.
func TestSSOOffWithoutIssuer(t *testing.T) {
	s := apptest.New(t)
	if p := whoami(t, s.Anonymous()).Providers; len(p) != 0 {
		t.Fatalf("providers: %+v", p)
	}
	res := s.Anonymous().NoRedirects().Do(t.Context(), http.MethodGet, ssoStart, nil, nil)
	_ = res.Body.Close()
	if res.StatusCode != http.StatusNotFound {
		t.Fatalf("start without SSO: %d", res.StatusCode)
	}
	// The document describes the endpoints all the same, for the web
	// interface's types.
	for _, p := range []string{"/auth/sso/{provider}/start", "/auth/sso/{provider}/callback", "/auth/sso/{provider}/link",
		"/auth/identities", "/auth/identities/{id}"} {
		if s.API.OpenAPI().Paths[p] == nil {
			t.Errorf("OpenAPI document lacks %s", p)
		}
	}
}

// The server refuses to start with single sign-on and no external URL, or an
// http issuer, rather than failing every sign-in later.
func TestSSOStartupRefusals(t *testing.T) {
	base := gcfg.OIDC{Issuer: "https://porch.example.com", ClientID: "chronicle", ClientSecret: config.NewSecret("s")}
	for name, tc := range map[string]struct {
		url, issuer, want string
	}{
		"no external url": {"", base.Issuer, "http.external_url"},
		"http issuer":     {"https://chronicle.example.com", "http://porch.example.com", "auth.oidc.issuer"},
	} {
		o := base
		o.Issuer = tc.issuer
		cfg := gcfg.Config{Data: gcfg.Data{Dir: t.TempDir()}, Auth: gcfg.Auth{OIDC: o}}
		cfg.HTTP.ExternalURL = tc.url
		a, err := app.New(t.Context(), cfg, app.Options{Log: slog.New(slog.DiscardHandler)})
		if err == nil {
			_ = a.Close()
			t.Errorf("%s: started", name)
		} else if !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v, want %s", name, err, tc.want)
		}
	}
}

// A configuration that cannot work stops the server at startup.
func TestSSOConfigurationValidatedAtStartup(t *testing.T) {
	for name, o := range map[string]gcfg.OIDC{
		"no client":       {Issuer: "https://porch.example.com"},
		"no secret":       {Issuer: "https://porch.example.com", ClientID: "chronicle"},
		"bad provisioner": {Issuer: "https://porch.example.com", ClientID: "chronicle", ClientSecret: config.NewSecret("s"), Provisioning: "auto"},
		"bad id":          {Issuer: "https://porch.example.com", ClientID: "chronicle", ClientSecret: config.NewSecret("s"), ID: "Porch SSO"},
	} {
		err := gcfg.Config{Auth: gcfg.Auth{OIDC: o}}.Validate()
		if err == nil || !strings.Contains(err.Error(), "auth.oidc.") {
			t.Errorf("%s: %v", name, err)
		}
	}
}
