// Package config holds the bootstrap configuration: what the server needs
// before it can open its database. Everything else is stored in the database
// and managed through the API.
package config

import (
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strings"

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
	if id := strings.TrimSpace(c.Google.ClientID); id != "" && !strings.HasSuffix(id, ".apps.googleusercontent.com") {
		errs = append(errs, errors.New("google.client_id: not an OAuth client ID ending in .apps.googleusercontent.com"))
	}
	if (c.HTTP.TLSCert == "") != (c.HTTP.TLSKey == "") {
		errs = append(errs, errors.New("http.tls_cert and http.tls_key must be set together"))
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
