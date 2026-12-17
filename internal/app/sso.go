package app

import (
	"errors"
	"fmt"
	"strings"

	"github.com/aurimasniekis/go-x/auth/oidc"
	"github.com/aurimasniekis/go-x/auth/sqlstore"
	"github.com/aurimasniekis/go-x/auth/webapi"

	"github.com/aurimasniekis/go-chronicle/internal/config"
	"github.com/aurimasniekis/go-chronicle/internal/store"
)

// ssoOptions turns auth.oidc into the sign-in API's single sign-on options:
// none when no issuer is configured. Pending flows are kept in the database
// (auth_oidc_states, purged by housekeeping), their PKCE verifiers sealed and
// their digests keyed, so a copy of the database cannot replay or forge one.
func (a *App) ssoOptions(extra []oidc.Option) ([]webapi.Option, error) {
	c := a.cfg.Auth.OIDC
	if !c.Enabled() {
		return nil, nil
	}
	if err := c.Validate(); err != nil {
		return nil, err
	}
	if strings.TrimSpace(a.cfg.HTTP.ExternalURL) == "" {
		return nil, errors.New("http.external_url: required with auth.oidc, the provider redirects the browser back to <external_url>/api/v1/auth/sso/<id>/callback")
	}
	key, err := a.Store.Keys.MAC(store.KeySecret, []byte("oidc-state"))
	if err != nil {
		return nil, err
	}
	opts := append([]oidc.Option{
		oidc.WithSealer(a.Store.Keys.Sealer(store.KeySecret)), oidc.WithDigestKey(key),
		oidc.WithNamespace("chronicle"), oidc.WithLogger(a.log),
	}, extra...)
	client := oidc.NewClient(sqlstore.OIDCStates(a.Store.DB), opts...)
	p := oidc.Provider{
		ID: c.ProviderID(), Issuer: c.IssuerURL(), ClientID: strings.TrimSpace(c.ClientID),
		ClientSecret: strings.TrimSpace(c.ClientSecret.Value()), Scopes: c.Scopes, AllowPrivateNetwork: c.AllowPrivateNetwork,
	}
	if err := p.Validate(); err != nil {
		return nil, fmt.Errorf("auth.oidc: %w", err)
	}
	out := []webapi.Option{webapi.WithOIDC(client, webapi.SSOProvider{Provider: p, Label: c.Label})}
	if c.Mode() == config.ProvisionJIT {
		out = append(out, webapi.WithJIT(oidc.JITRules{EmailDomains: c.EmailDomains, Groups: c.Groups}))
		if len(c.EmailDomains) == 0 && len(c.Groups) == 0 {
			a.log.Warn("auth.oidc.provisioning is jit without email_domains or groups: everyone the provider signs in gets an account",
				"role", c.Role())
		}
	}
	if c.RequireSecondFactor {
		out = append(out, webapi.WithSSOSecondFactor(true))
	}
	a.log.Info("single sign-on configured", "provider", p.ID, "issuer", p.Issuer, "provisioning", c.Mode(),
		"callback", a.cfg.PublicURL()+"/api/v1/auth/sso/"+p.ID+"/callback")
	return out, nil
}
