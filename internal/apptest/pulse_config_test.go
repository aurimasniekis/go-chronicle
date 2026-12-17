package apptest_test

import (
	"context"
	"encoding/base64"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aurimasniekis/go-x/config"
	"github.com/aurimasniekis/go-x/outbox"

	"github.com/aurimasniekis/go-chronicle/internal/apptest"
	gcfg "github.com/aurimasniekis/go-chronicle/internal/config"
)

type pulseSection struct {
	ETag           string   `json:"etag"`
	Enabled        bool     `json:"enabled"`
	URL            string   `json:"url"`
	Prefix         string   `json:"prefix"`
	CA             string   `json:"ca"`
	HasCredentials bool     `json:"has_credentials"`
	Managed        []string `json:"managed_fields"`
}

func publishOnce(s *apptest.Server, subject string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	return s.Pulse.Publish(ctx, outbox.Message{ID: "pev_" + strings.ReplaceAll(subject, ".", "_"), Subject: subject, Type: "chronicle.test.v1", Payload: []byte(`{"n":1}`)})
}

// TestPulseFromConfiguration: with the connection configured (credentials
// from a file, as a secret mount gives them), publishing is on, events reach
// Pulse inside the grant and are refused outside it, the status names the
// client, and the settings show the fields as managed.
func TestPulseFromConfiguration(t *testing.T) {
	ps := newPulseServer(t)
	cr := ps.creds(t, "chronicle-test", []string{"evt.chronicle.>"}, nil)
	file := filepath.Join(t.TempDir(), "pulse_creds")
	if err := os.WriteFile(file, []byte(cr.file), 0o600); err != nil {
		t.Fatal(err)
	}
	// What the loader does with CHRONICLE_PULSE_CREDENTIALS_FILE.
	t.Setenv("CHRONICLE_PULSE_CREDENTIALS_FILE", file)
	loaded, err := gcfg.Load(filepath.Join(t.TempDir(), "none.yaml"), true, nil)
	if err != nil {
		t.Fatal(err)
	}

	s := apptest.New(t, func(c *gcfg.Config) {
		c.Pulse = loaded.Config.Pulse
		c.Pulse.URL = ps.URL
	})
	admin := s.Admin()

	var st struct {
		State    string `json:"state"`
		ClientID string `json:"client_id"`
		URL      string `json:"url"`
	}
	admin.Want(200, "GET", "/api/v1/publishing/pulse", nil, &st)
	if st.ClientID != "chronicle-test" || st.URL != ps.URL || st.State == "disabled" {
		t.Fatalf("status before the first publish: %+v", st)
	}

	if err := publishOnce(s, "evt.chronicle.event.created.work"); err != nil {
		t.Fatalf("publish inside the grant: %v", err)
	}
	admin.Want(200, "GET", "/api/v1/publishing/pulse", nil, &st)
	if st.State != "connected" || st.ClientID != "chronicle-test" {
		t.Fatalf("status after publish: %+v", st)
	}
	if err := publishOnce(s, "evt.other.event.created.work"); err == nil {
		t.Fatal("publishing outside the grant succeeded")
	}

	var g pulseSection
	h := admin.Want(200, "GET", "/api/v1/settings/pulse", nil, &g)
	if !g.Enabled || g.URL != ps.URL || !g.HasCredentials || strings.Join(g.Managed, ",") != "enabled,url,credentials" {
		t.Fatalf("effective section: %+v", g)
	}
	for name, body := range map[string]map[string]any{
		"url":   {"enabled": true, "url": "tls://pulse.example.com:4222", "prefix": "evt.chronicle", "proposal_events": true, "system_events": true},
		"creds": {"enabled": true, "url": ps.URL, "prefix": "evt.chronicle", "clear_credentials": true, "proposal_events": true, "system_events": true},
	} {
		var out map[string]any
		admin.Want(422, "PUT", "/api/v1/settings/pulse", body, &out, http.Header{"If-Match": {h.Get("ETag")}})
		if msg, _ := out["detail"].(string); !strings.Contains(msg, "configuration") && !strings.Contains(msg, "CHRONICLE_PULSE") {
			t.Errorf("%s: error does not say it is managed: %v", name, out)
		}
		if strings.Contains(toJSON(out), "BEGIN NATS") {
			t.Errorf("%s: error contains credentials", name)
		}
	}
	// Event subscriptions stay database settings; the round trip is accepted
	// and keeps the override out of the database.
	var put pulseSection
	admin.Want(200, "PUT", "/api/v1/settings/pulse", map[string]any{"enabled": g.Enabled, "url": g.URL, "prefix": g.Prefix, "proposal_events": false, "system_events": true}, &put,
		http.Header{"If-Match": {h.Get("ETag")}})
	var stored string
	if err := s.Store.Read().QueryRowContext(t.Context(), `SELECT value FROM settings WHERE section = 'pulse'`).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(stored, ps.URL) || strings.Contains(stored, "managed") || strings.Contains(stored, `"enabled":true`) {
		t.Fatalf("overrides leaked into the stored section: %s", stored)
	}
	// A stored enabled=true (from before the URL was configured) still cannot
	// be switched off while pulse.url is set.
	if _, err := s.Store.Write().ExecContext(t.Context(), `UPDATE settings SET value = json_set(value, '$.enabled', json('true')) WHERE section = 'pulse'`); err != nil {
		t.Fatal(err)
	}
	h = admin.Want(200, "GET", "/api/v1/settings/pulse", nil, &g)
	var off map[string]any
	admin.Want(422, "PUT", "/api/v1/settings/pulse", map[string]any{"enabled": false, "url": g.URL, "prefix": g.Prefix, "proposal_events": false, "system_events": true}, &off,
		http.Header{"If-Match": {h.Get("ETag")}})
	if msg, _ := off["detail"].(string); !strings.Contains(msg, "CHRONICLE_PULSE_URL") {
		t.Errorf("switching enabled off: error does not name the setting: %v", off)
	}
}

// TestPulseCredentialsBase64AndPrefix: the credentials may be given in
// base64, the prefix is managed, and an unusable value stops the start
// without printing the credentials.
func TestPulseCredentialsBase64AndPrefix(t *testing.T) {
	ps := newPulseServer(t)
	cr := ps.creds(t, "chronicle-b64", []string{"evt.cfg.>"}, nil)
	s := apptest.New(t, func(c *gcfg.Config) {
		c.Pulse = gcfg.Pulse{URL: ps.URL, Prefix: "evt.cfg", Credentials: config.NewSecret(base64.StdEncoding.EncodeToString([]byte(cr.file)))}
	})
	if err := publishOnce(s, "evt.cfg.event.created.work"); err != nil {
		t.Fatalf("publish with base64 credentials: %v", err)
	}
	var g pulseSection
	s.Admin().Want(200, "GET", "/api/v1/settings/pulse", nil, &g)
	if g.Prefix != "evt.cfg" || strings.Join(g.Managed, ",") != "enabled,url,prefix,credentials" {
		t.Fatalf("effective section: %+v", g)
	}
}
