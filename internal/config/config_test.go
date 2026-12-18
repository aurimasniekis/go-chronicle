package config

import (
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aurimasniekis/go-x/config"
)

func load(t *testing.T) Config {
	t.Helper()
	l, err := Load(filepath.Join(t.TempDir(), "none.yaml"), true, nil)
	if err != nil {
		t.Fatal(err)
	}
	return l.Config
}

func TestGoogleFromEnvironment(t *testing.T) {
	t.Setenv("CHRONICLE_GOOGLE_CLIENT_ID", "x-1.apps.googleusercontent.com")
	t.Setenv("CHRONICLE_GOOGLE_CLIENT_SECRET", "GOCSPX-env")
	c := load(t)
	if c.Google.ClientID != "x-1.apps.googleusercontent.com" || c.Google.ClientSecret.Value() != "GOCSPX-env" {
		t.Fatalf("got %q", c.Google.ClientID)
	}
}

func TestGoogleSecretFile(t *testing.T) {
	f := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(f, []byte("GOCSPX-file\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CHRONICLE_GOOGLE_CLIENT_SECRET_FILE", f)
	if got := load(t).Google.ClientSecret.Value(); got != "GOCSPX-file" {
		t.Fatalf("secret from file: %d bytes", len(got))
	}
	// The reference style works too.
	t.Setenv("CHRONICLE_GOOGLE_CLIENT_SECRET_FILE", "")
	t.Setenv("CHRONICLE_GOOGLE_CLIENT_SECRET", "file:"+f)
	if got := load(t).Google.ClientSecret.Value(); got != "GOCSPX-file" {
		t.Fatalf("secret from reference: %d bytes", len(got))
	}
}

func TestGoogleSecretNotPrinted(t *testing.T) {
	t.Setenv("CHRONICLE_GOOGLE_CLIENT_SECRET", "GOCSPX-hidden")
	c := load(t)
	if strings.Contains(strings.Join([]string{c.Google.ClientSecret.String()}, ""), "GOCSPX") {
		t.Fatal("the secret prints")
	}
}

func TestGoogleClientIDValidated(t *testing.T) {
	c := Config{Google: Google{ClientID: "not-a-client"}}
	if err := c.Validate(); err == nil {
		t.Fatal("a client ID without the Google suffix was accepted")
	}
}

func writeYAML(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "chronicle.yaml")
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestGoogleClientsFromYAML(t *testing.T) {
	dir := t.TempDir()
	sec := filepath.Join(dir, "work-secret")
	if err := os.WriteFile(sec, []byte("GOCSPX-work\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GOOGLE_TEST_SECRET", "GOCSPX-env")
	p := writeYAML(t, `google:
  client_id: 1234-abc.apps.googleusercontent.com
  clients:
    - name: work
      label: Work (Example Corp)
      client_id: 5678-work.apps.googleusercontent.com
      client_secret: file:`+sec+`
    - name: lab
      client_id: 9999-lab.apps.googleusercontent.com
      client_secret: env:GOOGLE_TEST_SECRET
`)
	l, err := Load(p, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	cs := l.Config.Google.Clients
	if len(cs) != 2 || cs[0].Name != "work" || cs[0].ClientSecret.Value() != "GOCSPX-work" || cs[1].ClientSecret.Value() != "GOCSPX-env" {
		t.Fatalf("clients: %+v", cs)
	}
	if err := l.Config.Validate(); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(fmt.Sprintf("%+v", cs), "GOCSPX") {
		t.Fatal("a client secret prints")
	}
}

func TestGoogleClientsInlineSecretRefused(t *testing.T) {
	p := writeYAML(t, `google:
  clients:
    - name: work
      client_id: 5678-work.apps.googleusercontent.com
      client_secret: GOCSPX-inline
`)
	if _, err := Load(p, false, nil); err == nil {
		t.Fatal("an inline secret was accepted")
	} else if strings.Contains(err.Error(), "GOCSPX") {
		t.Fatalf("error contains the secret: %v", err)
	}
}

func TestGoogleClientsValidation(t *testing.T) {
	ok := func() GoogleClient {
		return GoogleClient{Name: "work", ClientID: "5678-work.apps.googleusercontent.com", ClientSecret: config.NewSecret("s")}
	}
	with := func(f func(*GoogleClient)) []GoogleClient {
		c := ok()
		f(&c)
		return []GoogleClient{c}
	}
	cases := map[string]struct {
		g    Google
		want string
	}{
		"valid":          {Google{Clients: []GoogleClient{ok()}}, ""},
		"reserved name":  {Google{Clients: with(func(c *GoogleClient) { c.Name = "default" })}, "default"},
		"bad name":       {Google{Clients: with(func(c *GoogleClient) { c.Name = "Work Org" })}, "name"},
		"empty name":     {Google{Clients: with(func(c *GoogleClient) { c.Name = "" })}, "name"},
		"long name":      {Google{Clients: with(func(c *GoogleClient) { c.Name = strings.Repeat("a", 33) })}, "name"},
		"bad suffix":     {Google{Clients: with(func(c *GoogleClient) { c.ClientID = "5678" })}, "client_id"},
		"missing secret": {Google{Clients: with(func(c *GoogleClient) { c.ClientSecret = config.Secret{} })}, "client_secret"},
		"long label":     {Google{Clients: with(func(c *GoogleClient) { c.Label = strings.Repeat("x", 101) })}, "label"},
		"100 characters": {Google{Clients: with(func(c *GoogleClient) { c.Label = strings.Repeat("ž", 100) })}, ""},
		"duplicate name": {Google{Clients: []GoogleClient{ok(), ok()}}, "listed twice"},
		"same id as default": {Google{ClientID: "5678-work.apps.googleusercontent.com", Clients: []GoogleClient{ok()}},
			"same client as google.client_id"},
		"same id twice": {Google{Clients: []GoogleClient{ok(), {Name: "b", ClientID: ok().ClientID, ClientSecret: config.NewSecret("s")}}},
			"same client as google.clients[0]"},
	}
	for name, tc := range cases {
		err := Config{Google: tc.g}.Validate()
		switch {
		case tc.want == "" && err != nil:
			t.Errorf("%s: %v", name, err)
		case tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)):
			t.Errorf("%s: want an error with %q, got %v", name, tc.want, err)
		}
		if err != nil && strings.Contains(err.Error(), "GOCSPX") {
			t.Errorf("%s: error contains a secret", name)
		}
	}
}

const testCreds = "-----BEGIN NATS USER JWT-----\neyJ0ZXN0\n------END NATS USER JWT------\n\n-----BEGIN USER NKEY SEED-----\nSUAtest\n------END USER NKEY SEED------\n"

func TestPulseCredentialsRawFileAndBase64(t *testing.T) {
	dir := t.TempDir()
	raw := filepath.Join(dir, "raw.creds")
	b64 := filepath.Join(dir, "b64.creds")
	if err := os.WriteFile(raw, []byte(testCreds), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(b64, []byte(base64.StdEncoding.EncodeToString([]byte(testCreds))+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, f := range map[string]string{"raw": raw, "base64": b64} {
		t.Setenv("CHRONICLE_PULSE_CREDENTIALS_FILE", f)
		creds, _, err := load(t).Pulse.Resolve()
		if err != nil || strings.TrimSpace(creds) != strings.TrimSpace(testCreds) {
			t.Fatalf("%s: %v (%d bytes)", name, err, len(creds))
		}
	}
	t.Setenv("CHRONICLE_PULSE_CREDENTIALS_FILE", "")
	t.Setenv("CHRONICLE_PULSE_CREDENTIALS", base64.RawURLEncoding.EncodeToString([]byte(testCreds)))
	if creds, _, err := load(t).Pulse.Resolve(); err != nil || creds == "" {
		t.Fatalf("base64 in the variable: %v", err)
	}
}

func TestPulseFromEnvironment(t *testing.T) {
	ca := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(ca, []byte("-----BEGIN CERTIFICATE-----\nx\n-----END CERTIFICATE-----\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CHRONICLE_PULSE_URL", "tls://pulse.example.com:4222")
	t.Setenv("CHRONICLE_PULSE_PREFIX", "evt.chronicle")
	t.Setenv("CHRONICLE_PULSE_CA_FILE", ca)
	p := load(t).Pulse
	if p.URL != "tls://pulse.example.com:4222" || p.Prefix != "evt.chronicle" {
		t.Fatalf("got %+v", p)
	}
	if _, pem, err := p.Resolve(); err != nil || !strings.Contains(pem, "BEGIN CERTIFICATE") {
		t.Fatalf("CA file: %v", err)
	}
}

func TestPulseBadCredentialsDoNotPrint(t *testing.T) {
	p := Pulse{Credentials: config.NewSecret("not-a-creds-file-SECRETVALUE")}
	_, _, err := p.Resolve()
	if err == nil || strings.Contains(err.Error(), "SECRETVALUE") {
		t.Fatalf("got %v", err)
	}
	if _, _, err := (Pulse{CAFile: "/nonexistent/ca.pem"}).Resolve(); err == nil || strings.Contains(err.Error(), "/nonexistent") {
		t.Fatalf("a missing CA file: %v", err)
	}
}

// The variables the deployment sets, with the secret from a file.
func TestOIDCFromEnvironment(t *testing.T) {
	f := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(f, []byte("oidc-file-secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CHRONICLE_AUTH_OIDC_ISSUER", "https://porch.example.com")
	t.Setenv("CHRONICLE_AUTH_OIDC_CLIENT_ID", "chronicle")
	t.Setenv("CHRONICLE_AUTH_OIDC_CLIENT_SECRET_FILE", f)
	t.Setenv("CHRONICLE_AUTH_OIDC_LABEL", "Porch")
	t.Setenv("CHRONICLE_AUTH_OIDC_PROVISIONING", "link")
	t.Setenv("CHRONICLE_HTTP_EXTERNAL_URL", "https://chronicle.example.com")
	o := load(t).Auth.OIDC
	if !o.Enabled() || o.IssuerURL() != "https://porch.example.com" || o.ClientID != "chronicle" || o.Label != "Porch" {
		t.Fatalf("got %+v", o)
	}
	if o.ClientSecret.Value() != "oidc-file-secret" {
		t.Fatalf("secret from file: %d bytes", len(o.ClientSecret.Value()))
	}
	if o.ProviderID() != "porch" || o.Mode() != ProvisionLink || o.Role() != "viewer" || strings.Join(o.Scopes, " ") != "openid email profile" {
		t.Fatalf("defaults: id %q, mode %q, role %q, scopes %v", o.ProviderID(), o.Mode(), o.Role(), o.Scopes)
	}
}

func TestOIDCOffByDefault(t *testing.T) {
	if o := load(t).Auth.OIDC; o.Enabled() {
		t.Fatalf("single sign-on on without an issuer: %+v", o)
	}
}

func TestOIDCIssuerTrailingSlash(t *testing.T) {
	for _, in := range []string{"https://porch.example.com", "https://porch.example.com/", " https://porch.example.com// "} {
		if got := (OIDC{Issuer: in}).IssuerURL(); got != "https://porch.example.com" {
			t.Errorf("%q: %q", in, got)
		}
	}
}

func TestOIDCNeedsExternalURL(t *testing.T) {
	o := OIDC{Issuer: "https://porch.example.com", ClientID: "chronicle", ClientSecret: config.NewSecret("s")}
	err := (Config{Auth: Auth{OIDC: o}}).Validate()
	if err == nil || !strings.Contains(err.Error(), "http.external_url") {
		t.Fatalf("OIDC without external_url: %v", err)
	}
	if err := (Config{}).Validate(); err != nil {
		t.Fatalf("external_url demanded without OIDC: %v", err)
	}
}

// The test-only escape for an http issuer is not a setting.
func TestOIDCInsecureIssuerNotSettable(t *testing.T) {
	t.Setenv(EnvPrefix+"_AUTH_OIDC_INSECURE_HTTP_ISSUER_FOR_TESTS", "true")
	t.Setenv(EnvPrefix+"_AUTH_OIDC_ISSUER", "http://porch.example.com")
	t.Setenv(EnvPrefix+"_AUTH_OIDC_CLIENT_ID", "chronicle")
	t.Setenv(EnvPrefix+"_AUTH_OIDC_CLIENT_SECRET", "s")
	t.Setenv(EnvPrefix+"_HTTP_EXTERNAL_URL", "https://chronicle.example.com")
	_, err := Load(filepath.Join(t.TempDir(), "none.yaml"), true, nil)
	if err == nil || !strings.Contains(err.Error(), "auth.oidc.issuer") {
		t.Fatalf("http issuer accepted from the environment: %v", err)
	}
}

func TestOIDCValidation(t *testing.T) {
	ok := OIDC{Issuer: "https://porch.example.com", ClientID: "chronicle", ClientSecret: config.NewSecret("s")}
	if err := (Config{HTTP: HTTP{ExternalURL: "https://chronicle.example.com"}, Auth: Auth{OIDC: ok}}).Validate(); err != nil {
		t.Fatalf("valid configuration refused: %v", err)
	}
	for name, change := range map[string]func(*OIDC){
		"client without issuer": func(o *OIDC) { o.Issuer = "" },
		"issuer not a URL":      func(o *OIDC) { o.Issuer = "porch.example.com" },
		"issuer over http":      func(o *OIDC) { o.Issuer = "http://porch.example.com" },
		"issuer with a query":   func(o *OIDC) { o.Issuer = "https://porch.example.com/?x=1" },
		"no client ID":          func(o *OIDC) { o.ClientID = "" },
		"no client secret":      func(o *OIDC) { o.ClientSecret = config.Secret{} },
		"unknown provisioning":  func(o *OIDC) { o.Provisioning = "auto" },
		"bad provider ID":       func(o *OIDC) { o.ID = "Porch/SSO" },
		"unknown JIT role":      func(o *OIDC) { o.Provisioning, o.JITRole = ProvisionJIT, "owner" },
		"JIT rules in link":     func(o *OIDC) { o.EmailDomains = []string{"example.com"} },
	} {
		o := ok
		change(&o)
		err := (Config{HTTP: HTTP{ExternalURL: "https://chronicle.example.com"}, Auth: Auth{OIDC: o}}).Validate()
		if err == nil || !strings.Contains(err.Error(), "auth.oidc.") {
			t.Errorf("%s: %v", name, err)
		}
		if err != nil && strings.Contains(err.Error(), "s\"") {
			t.Errorf("%s: the error may show the secret: %v", name, err)
		}
	}
	jit := ok
	jit.Provisioning, jit.JITRole, jit.Groups = ProvisionJIT, "reviewer", []string{"calendar-users"}
	if err := jit.Validate(); err != nil {
		t.Fatalf("valid jit configuration refused: %v", err)
	}
}
