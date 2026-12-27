package apptest_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/aurimasniekis/go-x/apperr"

	"github.com/aurimasniekis/go-chronicle/internal/app"
	"github.com/aurimasniekis/go-chronicle/internal/apptest"
	"github.com/aurimasniekis/go-chronicle/internal/settings"
)

const (
	defID     = "1111-default.apps.googleusercontent.com"
	defSecret = "GOCSPX-default-stored"
)

func putGoogle(t *testing.T, c *apptest.Client, status int, body map[string]any, out any) {
	t.Helper()
	_, h := getGoogle(t, c)
	c.Want(status, "PUT", "/api/v1/settings/google", body, out, http.Header{"If-Match": {h.Get("ETag")}})
}

// The default client's stored secret cannot be cleared while accounts use
// the default client, as for a stored client; a new secret is fine.
func TestDefaultGoogleSecretKeptWhileInUse(t *testing.T) {
	s := apptest.New(t)
	admin := s.Admin()
	var g settings.Google
	putGoogle(t, admin, 200, map[string]any{"client_id": defID, "client_secret": defSecret, "write": true, "push": true}, &g)
	connectAccount(t, s, "a@example.com", "default")

	var out map[string]any
	putGoogle(t, admin, 409, map[string]any{"client_id": defID, "clear_client_secret": true, "write": true, "push": true}, &out)
	if msg, _ := out["detail"].(string); !strings.Contains(msg, "default Google client") || strings.Contains(toJSON(out), defSecret) {
		t.Fatalf("error: %v", out)
	}
	putGoogle(t, admin, 200, map[string]any{"client_id": defID, "client_secret": defSecret + "2", "write": true, "push": true}, &g)
	if !g.HasClientSecret {
		t.Fatal("the secret was lost")
	}

	if err := settings.GoogleResetAllowed(t.Context(), s.Store.Read()); err == nil {
		t.Fatal("reset allowed while accounts use the default client")
	} else {
		wantCode(t, err, apperr.CodeConflict, "default Google client")
	}

	if _, err := s.Store.Write().ExecContext(t.Context(), `DELETE FROM accounts WHERE google_client = 'default'`); err != nil {
		t.Fatal(err)
	}
	putGoogle(t, admin, 200, map[string]any{"client_id": defID, "clear_client_secret": true, "write": true, "push": true}, &g)
	if g.HasClientSecret {
		t.Fatal("the secret was not cleared")
	}
	if err := settings.GoogleResetAllowed(t.Context(), s.Store.Read()); err != nil {
		t.Fatal(err)
	}
}

// A stored default client cannot take the client_id of a configuration
// client; a clash the configuration brings later is reported for startup.
func TestDefaultGoogleClientIDClashesWithConfigClient(t *testing.T) {
	s := apptest.New(t)
	putGoogle(t, s.Admin(), 200, map[string]any{"client_id": defID, "client_secret": defSecret, "write": true, "push": true}, nil)
	settings.SetOverrides(s.Store, settings.Overrides{GoogleClients: []settings.GoogleClientOverride{{Name: "work", ClientID: workID, ClientSecret: workSecret}}})

	var out map[string]any
	putGoogle(t, s.Admin(), 422, map[string]any{"client_id": workID, "client_secret": defSecret, "write": true, "push": true}, &out)
	_, err := settings.Put(app.System(t.Context(), "test"), s.Store, settings.Google{ClientID: workID, ClientSecret: defSecret}, nil)
	wantCode(t, err, apperr.CodeInvalid, "work")

	settings.SetOverrides(s.Store, settings.Overrides{GoogleClients: []settings.GoogleClientOverride{{Name: "work", ClientID: defID, ClientSecret: workSecret}}})
	clashes, err := settings.GoogleClientIDClashes(t.Context(), s.Store)
	if err != nil || len(clashes) != 1 || !strings.Contains(clashes[0], "default") || !strings.Contains(clashes[0], "work") {
		t.Fatalf("clashes: %v %v", clashes, err)
	}
}
