package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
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
