package apptest_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/aurimasniekis/go-x/config"

	"github.com/aurimasniekis/go-chronicle/internal/apptest"
	gcfg "github.com/aurimasniekis/go-chronicle/internal/config"
)

const (
	cfgClientID = "cfg-1234.apps.googleusercontent.com"
	cfgSecret   = "GOCSPX-from-configuration"
	dbClientID  = "db-5678.apps.googleusercontent.com"
	dbSecret    = "GOCSPX-from-database"
)

type googleSection struct {
	ETag            string   `json:"etag"`
	ClientID        string   `json:"client_id"`
	HasClientSecret bool     `json:"has_client_secret"`
	Write           bool     `json:"write"`
	Push            bool     `json:"push"`
	Managed         []string `json:"managed_fields"`
}

func getGoogle(t *testing.T, c *apptest.Client) (googleSection, http.Header) {
	t.Helper()
	var g googleSection
	h := c.Want(200, "GET", "/api/v1/settings/google", nil, &g)
	return g, h
}

// TestGoogleClientFromConfiguration: configured fields override the database,
// show as managed, cannot be changed through the API, and the secret never
// appears in an answer; write and push stay database settings.
func TestGoogleClientFromConfiguration(t *testing.T) {
	s := apptest.New(t, func(c *gcfg.Config) {
		c.Google = gcfg.Google{ClientID: cfgClientID, ClientSecret: config.NewSecret(cfgSecret)}
	})
	admin := s.Admin()

	g, h := getGoogle(t, admin)
	if g.ClientID != cfgClientID || !g.HasClientSecret || strings.Join(g.Managed, ",") != "client_id,client_secret" {
		t.Fatalf("effective section: %+v", g)
	}

	// Changing a managed field is refused with the field named.
	for name, body := range map[string]map[string]any{
		"client_id":    {"client_id": dbClientID, "write": true, "push": true},
		"secret":       {"client_id": cfgClientID, "client_secret": dbSecret, "write": true, "push": true},
		"clear secret": {"client_id": cfgClientID, "clear_client_secret": true, "write": true, "push": true},
	} {
		var out map[string]any
		admin.Want(422, "PUT", "/api/v1/settings/google", body, &out, http.Header{"If-Match": {h.Get("ETag")}})
		if msg, _ := out["detail"].(string); !strings.Contains(msg, "configuration") {
			t.Errorf("%s: error does not say it is managed: %v", name, out)
		}
		if strings.Contains(toJSON(out), dbSecret) || strings.Contains(toJSON(out), cfgSecret) {
			t.Errorf("%s: error contains a secret: %v", name, out)
		}
	}

	// write and push are still database settings; the round trip of the
	// effective values is accepted and stores nothing of the overrides.
	g, h = getGoogle(t, admin)
	var put googleSection
	admin.Want(200, "PUT", "/api/v1/settings/google", map[string]any{"client_id": g.ClientID, "write": false, "push": false}, &put,
		http.Header{"If-Match": {h.Get("ETag")}})
	if put.Write || put.Push || put.ClientID != cfgClientID || !put.HasClientSecret {
		t.Fatalf("after change: %+v", put)
	}
	var stored string
	if err := s.Store.Read().QueryRowContext(t.Context(), `SELECT value FROM settings WHERE section = 'google'`).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(stored, "cfg-1234") || strings.Contains(stored, "managed") {
		t.Fatalf("overrides leaked into the stored section: %s", stored)
	}
	var sealed []byte
	if err := s.Store.Read().QueryRowContext(t.Context(), `SELECT secret FROM settings WHERE section = 'google'`).Scan(&sealed); err == nil && len(sealed) > 0 {
		t.Fatal("the configured secret was stored")
	}
}

// TestGoogleClientDatabaseWithoutConfiguration: with nothing configured the
// settings work as before, and a partial override leaves the other field to
// the database.
func TestGoogleClientDatabaseWithoutConfiguration(t *testing.T) {
	s := apptest.New(t)
	admin := s.Admin()
	g, h := getGoogle(t, admin)
	if len(g.Managed) != 0 || g.HasClientSecret {
		t.Fatalf("fresh section: %+v", g)
	}
	admin.Want(200, "PUT", "/api/v1/settings/google", map[string]any{"client_id": dbClientID, "client_secret": dbSecret, "write": true, "push": true}, &g,
		http.Header{"If-Match": {h.Get("ETag")}})
	if g.ClientID != dbClientID || !g.HasClientSecret || len(g.Managed) != 0 {
		t.Fatalf("after save: %+v", g)
	}

	// Only the ID is configured: it overrides, the stored secret still counts.
	s2 := apptest.New(t, func(c *gcfg.Config) { c.Google.ClientID = cfgClientID })
	a2 := s2.Admin()
	g2, h2 := getGoogle(t, a2)
	if g2.ClientID != cfgClientID || g2.HasClientSecret || strings.Join(g2.Managed, ",") != "client_id" {
		t.Fatalf("only the ID configured: %+v", g2)
	}
	a2.Want(200, "PUT", "/api/v1/settings/google", map[string]any{"client_id": cfgClientID, "client_secret": dbSecret, "write": true, "push": true}, &g2,
		http.Header{"If-Match": {h2.Get("ETag")}})
	if !g2.HasClientSecret || g2.ClientID != cfgClientID {
		t.Fatalf("secret stored beside a configured ID: %+v", g2)
	}
}

func toJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return string(b)
}
