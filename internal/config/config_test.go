package config

import (
	"encoding/base64"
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
