// Package config holds the bootstrap configuration: what the server needs
// before it can open its database. Everything else is stored in the database
// and managed through the API.
package config

import (
	"cmp"
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/aurimasniekis/go-x/config"
)

// EnvPrefix starts every environment variable of the server.
const EnvPrefix = "CHRONICLE"

// Config is the server's bootstrap configuration.
type Config struct {
	HTTP      HTTP      `yaml:"http"`
	Data      Data      `yaml:"data"`
	Secrets   Secrets   `yaml:"secrets"`
	Log       Log       `yaml:"log"`
	Bootstrap Bootstrap `yaml:"bootstrap"`
	Google    Google    `yaml:"google"`
	Pulse     Pulse     `yaml:"pulse"`
	Auth      Auth      `yaml:"auth"`
}

// Auth configures sign-in beyond local passwords.
type Auth struct {
	OIDC OIDC `yaml:"oidc"`
}

// Provisioning modes of single sign-on.
const (
	// ProvisionLink signs in only identities a user linked to their account.
	ProvisionLink = "link"
	// ProvisionJIT also creates an account on the first sign-in of an
	// unknown identity that passes the JIT rules.
	ProvisionJIT = "jit"
)

// providerIDPattern is what go-x auth/webapi accepts as a provider ID: it is
// part of the callback path.
var providerIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)

// OIDC configures single sign-on through one OpenID Connect provider. It is
// on when the issuer is set.
type OIDC struct {
	ID                  string        `yaml:"id" default:"porch" desc:"Provider ID, part of the callback URL <external_url>/api/v1/auth/sso/<id>/callback."`
	Issuer              string        `yaml:"issuer" desc:"Issuer URL of the OpenID Connect provider, such as https://porch.example.com; turns single sign-on on. A trailing slash is removed."`
	ClientID            string        `yaml:"client_id" desc:"Client ID registered at the provider."`
	ClientSecret        config.Secret `yaml:"client_secret" desc:"Client secret registered at the provider."`
	Label               string        `yaml:"label" default:"Porch" desc:"Text of the sign-in button (Continue with <label>)."`
	Scopes              []string      `yaml:"scopes" default:"openid,email,profile" desc:"Scopes to request; openid is always added."`
	Provisioning        string        `yaml:"provisioning" default:"link" desc:"link: only identities linked to an account sign in. jit: an unknown identity that passes email_domains and groups gets a new account with jit_role."`
	JITRole             string        `yaml:"jit_role" default:"viewer" desc:"Role of accounts created by provisioning=jit: viewer, reviewer, manager or admin."`
	EmailDomains        []string      `yaml:"email_domains" desc:"With provisioning=jit: e-mail domains (of a verified address) allowed to get an account."`
	Groups              []string      `yaml:"groups" desc:"With provisioning=jit: groups (the groups claim) of which a new account must have one."`
	RequireSecondFactor bool          `yaml:"require_second_factor" desc:"Ask users who turned on two-factor authentication for their code after a single sign-on too."`
	AllowPrivateNetwork bool          `yaml:"allow_private_network" desc:"Allow the provider on a private or loopback address. Default: public addresses only."`

	// InsecureHTTPIssuerForTests lets Validate accept an http:// issuer, which
	// go-x's network policy refuses outside tests (the provider is then
	// reachable only through a test policy). It is not a setting: yaml:"-"
	// keeps it out of files, the environment and flags, and only Go code in
	// tests sets it. Never set it in production code.
	InsecureHTTPIssuerForTests bool `yaml:"-"`
}

// Enabled reports whether single sign-on is configured.
func (o OIDC) Enabled() bool { return strings.TrimSpace(o.Issuer) != "" }

// ProviderID returns the provider ID, "porch" when none is set.
func (o OIDC) ProviderID() string { return cmp.Or(o.ID, "porch") }

// Mode returns the provisioning mode, link when none is set.
func (o OIDC) Mode() string { return cmp.Or(o.Provisioning, ProvisionLink) }

// Role returns the role of provisioned accounts, viewer when none is set.
func (o OIDC) Role() string { return cmp.Or(o.JITRole, "viewer") }

// IssuerURL returns the issuer without a trailing slash.
func (o OIDC) IssuerURL() string { return strings.TrimRight(strings.TrimSpace(o.Issuer), "/") }

// Validate checks the section; Config.Validate runs it at startup.
func (o OIDC) Validate() error {
	var errs []error
	add := func(key, format string, args ...any) {
		errs = append(errs, fmt.Errorf("auth.oidc."+key+": "+format, args...))
	}
	if o.Mode() != ProvisionLink && o.Mode() != ProvisionJIT {
		add("provisioning", "%q is neither link nor jit", o.Provisioning)
	}
	if !o.Enabled() {
		if o.ClientID != "" || o.ClientSecret.IsSet() {
			add("issuer", "required with a client ID or secret")
		}
		return errors.Join(errs...)
	}
	if u, err := url.Parse(o.IssuerURL()); err != nil || u.Host == "" || (u.Scheme != "https" && (u.Scheme != "http" || !o.InsecureHTTPIssuerForTests)) ||
		u.RawQuery != "" || u.Fragment != "" || u.User != nil {
		add("issuer", "%q is not an https URL without query or fragment", o.Issuer)
	}
	if !providerIDPattern.MatchString(o.ProviderID()) {
		add("id", "%q must be lower-case letters, digits, - and _ (at most 32)", o.ID)
	}
	if strings.TrimSpace(o.ClientID) == "" {
		add("client_id", "required with an issuer")
	}
	if strings.TrimSpace(o.ClientSecret.Value()) == "" {
		add("client_secret", "required with an issuer (set %s_AUTH_OIDC_CLIENT_SECRET or %s_AUTH_OIDC_CLIENT_SECRET_FILE)", EnvPrefix, EnvPrefix)
	}
	if o.Mode() == ProvisionJIT {
		switch o.Role() {
		case "viewer", "reviewer", "manager", "admin":
		default:
			add("jit_role", "%q is not a role (viewer, reviewer, manager or admin)", o.Role())
		}
	} else if len(o.EmailDomains) > 0 || len(o.Groups) > 0 {
		add("provisioning", "email_domains and groups restrict provisioning=jit only; with link they would restrict nothing")
	}
	return errors.Join(errs...)
}

// Pulse fixes the connection to Pulse. What is set here overrides the
// settings in the database, which then cannot be changed in the interface or
// the API; setting the URL also turns publishing on.
type Pulse struct {
	URL         string        `yaml:"url" desc:"NATS URL of Pulse, such as tls://pulse.example.com:4222; turns publishing on and overrides the setting in the database."`
	Credentials config.Secret `yaml:"credentials" desc:"The NATS .creds file Pulse issued for Chronicle, as it is or in base64; overrides the credentials in the database."`
	CAFile      string        `yaml:"ca_file" desc:"File with the PEM certificate of Pulse's CA, when it is not publicly trusted; overrides the setting in the database."`
	Prefix      string        `yaml:"prefix" desc:"Subject prefix of published events, such as evt.chronicle; overrides the setting in the database."`
}

// Resolve reads what the Pulse fields point to: the credentials decoded from
// base64 when they are not a .creds file as they are, and the CA file. The
// errors never contain the credentials.
func (p Pulse) Resolve() (creds, ca string, err error) {
	if v := strings.TrimSpace(p.Credentials.Value()); v != "" {
		if creds, err = decodeCreds(v); err != nil {
			return "", "", fmt.Errorf("pulse.credentials: %w", err)
		}
	}
	if p.CAFile != "" {
		b, rerr := os.ReadFile(p.CAFile)
		if rerr != nil {
			var pe *fs.PathError
			if errors.As(rerr, &pe) {
				rerr = pe.Err
			}
			return "", "", fmt.Errorf("pulse.ca_file: cannot read the file: %w", rerr)
		}
		ca = string(b)
	}
	return creds, ca, nil
}

//nolint:gosec // a PEM header, not a credential
const credsMarker = "-----BEGIN NATS USER JWT-----"

// decodeCreds accepts the .creds file itself or its base64 (standard or URL
// alphabet, padded or not, line breaks allowed) and returns the file.
func decodeCreds(v string) (string, error) {
	if strings.Contains(v, credsMarker) {
		return v + "\n", nil
	}
	clean := strings.Map(func(r rune) rune {
		if r == '\n' || r == '\r' || r == ' ' || r == '\t' {
			return -1
		}
		return r
	}, v)
	clean = strings.TrimRight(clean, "=")
	for _, enc := range []*base64.Encoding{base64.RawStdEncoding, base64.RawURLEncoding} {
		if b, err := enc.DecodeString(clean); err == nil && strings.Contains(string(b), credsMarker) {
			return strings.TrimSpace(string(b)) + "\n", nil
		}
	}
	return "", errors.New("is neither a NATS .creds file nor its base64")
}

// Google fixes the Google OAuth client. What is set here overrides the
// setting in the database, which then cannot be changed in the interface or
// the API.
type Google struct {
	ClientID     string        `yaml:"client_id" desc:"Google OAuth client ID; overrides the setting in the database, which becomes read-only."`
	ClientSecret config.Secret `yaml:"client_secret" desc:"Google OAuth client secret; overrides the setting in the database, which becomes read-only."`
	// Clients are more OAuth clients, such as one of a work Cloud project.
	// They are YAML only (a list has no environment form); a secret is a
	// file:<path> or env:<NAME> reference.
	Clients []GoogleClient `yaml:"clients" desc:"More Google OAuth clients, chosen when connecting an account; the client above is the one named default."`
}

// GoogleClient is one more Google OAuth client, fixed by the configuration:
// it cannot be changed or deleted in the interface or the API.
type GoogleClient struct {
	Name         string        `yaml:"name" desc:"Short name, lowercase letters, digits, - and _ (at most 32); not default."`
	Label        string        `yaml:"label" desc:"Name shown when connecting an account; default: the name."`
	ClientID     string        `yaml:"client_id" desc:"Google OAuth client ID."`
	ClientSecret config.Secret `yaml:"client_secret" desc:"Google OAuth client secret, as file:<path> or env:<NAME>."`
}

const googleClientSuffix = ".apps.googleusercontent.com"

var googleClientName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)

// Validate checks the client list: names, client IDs and secrets. Errors name
// the key, never a value of a secret.
func (g Google) Validate() error {
	var errs []error
	if id := strings.TrimSpace(g.ClientID); id != "" && !strings.HasSuffix(id, googleClientSuffix) {
		errs = append(errs, errors.New("google.client_id: not an OAuth client ID ending in "+googleClientSuffix))
	}
	names := map[string]bool{}
	ids := map[string]string{}
	if id := strings.TrimSpace(g.ClientID); id != "" {
		ids[id] = "google.client_id"
	}
	for i, c := range g.Clients {
		key := fmt.Sprintf("google.clients[%d]", i)
		switch {
		case c.Name == "default":
			errs = append(errs, fmt.Errorf("%s.name: \"default\" is the client set by google.client_id", key))
		case !googleClientName.MatchString(c.Name):
			errs = append(errs, fmt.Errorf("%s.name: must be lowercase letters, digits, - and _, starting with a letter or digit, at most 32 characters", key))
		case names[c.Name]:
			errs = append(errs, fmt.Errorf("%s.name: %q is listed twice", key, c.Name))
		}
		names[c.Name] = true
		if utf8.RuneCountInString(c.Label) > 100 {
			errs = append(errs, fmt.Errorf("%s.label: at most 100 characters", key))
		}
		id := strings.TrimSpace(c.ClientID)
		switch {
		case !strings.HasSuffix(id, googleClientSuffix):
			errs = append(errs, fmt.Errorf("%s.client_id: not an OAuth client ID ending in %s", key, googleClientSuffix))
		case ids[id] != "":
			errs = append(errs, fmt.Errorf("%s.client_id: the same client as %s", key, ids[id]))
		default:
			ids[id] = key
		}
		if strings.TrimSpace(c.ClientSecret.Value()) == "" {
			errs = append(errs, fmt.Errorf("%s.client_secret: required (file:<path> or env:<NAME>)", key))
		}
	}
	return errors.Join(errs...)
}

// HTTP configures the listener.
type HTTP struct {
	Listen           string   `yaml:"listen" default:"127.0.0.1:8090" desc:"Address to listen on."`
	ExternalURL      string   `yaml:"external_url" desc:"Origin browsers, MCP clients and OAuth callbacks use, such as https://chronicle.example.com. Default: http:// and the listen address."`
	TrustedProxies   []string `yaml:"trusted_proxies" desc:"Addresses or prefixes of reverse proxies whose X-Forwarded-For is believed."`
	TLSCert          string   `yaml:"tls_cert" desc:"PEM certificate file; enables HTTPS together with tls_key."`
	TLSKey           string   `yaml:"tls_key" desc:"PEM private key file."`
	ManagementListen string   `yaml:"management_listen" desc:"Address of a second, plain-HTTP listener that serves /metrics without authentication, plus /healthz and /readyz. Empty: none. Keep it on a private network."`
}

// Data configures where state is kept.
type Data struct {
	Dir      string `yaml:"dir" default:"data" desc:"Directory of the database, the generated master key and snapshots."`
	Database string `yaml:"database" desc:"SQLite file. Default: chronicle.db in the data directory."`
}

// Secrets configures encryption at rest.
type Secrets struct {
	MasterKey config.Secret `yaml:"master_key" desc:"Base64 key of 32 bytes that encrypts stored secrets. Default: the file master.key in the data directory, created on first start."`
}

// Log configures logging.
type Log struct {
	Level  string `yaml:"level" default:"info" desc:"debug, info, warn or error."`
	Format string `yaml:"format" default:"json" desc:"json or text."`
}

// Bootstrap creates the first administrator while no user exists.
type Bootstrap struct {
	Username string        `yaml:"username" default:"admin" desc:"Name of the first administrator."`
	Password config.Secret `yaml:"password" desc:"Password of the first administrator. Used only while no user exists."`
}

// DatabasePath returns the SQLite file.
func (c Config) DatabasePath() string {
	if c.Data.Database != "" {
		return c.Data.Database
	}
	return filepath.Join(c.Data.Dir, "chronicle.db")
}

// MasterKeyPath returns the file the master key is kept in when none is
// configured.
func (c Config) MasterKeyPath() string { return filepath.Join(c.Data.Dir, "master.key") }

// PublicURL returns the origin clients use, without a trailing slash.
func (c Config) PublicURL() string {
	if c.HTTP.ExternalURL != "" {
		return strings.TrimRight(c.HTTP.ExternalURL, "/")
	}
	scheme := "http"
	if c.HTTP.TLSCert != "" {
		scheme = "https"
	}
	host := c.HTTP.Listen
	if strings.HasPrefix(host, ":") {
		host = "localhost" + host
	}
	return scheme + "://" + host
}

// Validate implements the check that runs after loading.
func (c Config) Validate() error {
	var errs []error
	if c.HTTP.ExternalURL != "" {
		u, err := url.Parse(c.HTTP.ExternalURL)
		if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") || strings.Trim(u.Path, "/") != "" {
			errs = append(errs, fmt.Errorf("http.external_url: %q is not an http(s) origin", c.HTTP.ExternalURL))
		}
	}
	errs = append(errs, c.Google.Validate())
	if (c.HTTP.TLSCert == "") != (c.HTTP.TLSKey == "") {
		errs = append(errs, errors.New("http.tls_cert and http.tls_key must be set together"))
	}
	errs = append(errs, c.Auth.OIDC.Validate())
	if c.Auth.OIDC.Enabled() && strings.TrimSpace(c.HTTP.ExternalURL) == "" {
		errs = append(errs, errors.New("http.external_url: required with auth.oidc, the provider redirects the browser back to <external_url>/api/v1/auth/sso/<id>/callback"))
	}
	return errors.Join(errs...)
}

// Load reads the configuration from a YAML file, the environment and flags.
func Load(path string, optional bool, flags map[string]string) (*config.Loaded[Config], error) {
	return config.Load[Config](config.Options{
		Path: path, FileOptional: optional, Prefix: EnvPrefix, Flags: flags,
		AllowEnv: []string{EnvPrefix + "_CONFIG"},
	})
}
