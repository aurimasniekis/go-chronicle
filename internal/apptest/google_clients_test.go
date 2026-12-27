package apptest_test

import (
	"strings"
	"testing"

	"github.com/aurimasniekis/go-x/apperr"
	"github.com/aurimasniekis/go-x/config"

	"github.com/aurimasniekis/go-chronicle/internal/app"
	"github.com/aurimasniekis/go-chronicle/internal/apptest"
	"github.com/aurimasniekis/go-chronicle/internal/catalog"
	gcfg "github.com/aurimasniekis/go-chronicle/internal/config"
	"github.com/aurimasniekis/go-chronicle/internal/settings"
)

const (
	workID     = "5678-work.apps.googleusercontent.com"
	workSecret = "GOCSPX-work-config"
	labID      = "9999-lab.apps.googleusercontent.com"
	labSecret  = "GOCSPX-lab-stored"
	labSecret2 = "GOCSPX-lab-rotated"
)

func wantCode(t *testing.T, err error, code apperr.Code, contains string) {
	t.Helper()
	if err == nil {
		t.Fatalf("no error; want %v %q", code, contains)
	}
	if apperr.CodeOf(err) != code || !strings.Contains(err.Error(), contains) {
		t.Fatalf("got %v (%v); want %v containing %q", err, apperr.CodeOf(err), code, contains)
	}
}

func clientsServer(t *testing.T) *apptest.Server {
	return apptest.New(t, func(c *gcfg.Config) {
		c.Google = gcfg.Google{
			ClientID: "1234-abc.apps.googleusercontent.com", ClientSecret: config.NewSecret("GOCSPX-default"),
			Clients: []gcfg.GoogleClient{{Name: "work", Label: "Work (Example Corp)", ClientID: workID, ClientSecret: config.NewSecret(workSecret)}},
		}
	})
}

func connectAccount(t *testing.T, s *apptest.Server, identity, client string) {
	t.Helper()
	if _, _, err := s.Catalog.CreateAccount(app.System(t.Context(), "test"), catalog.NewAccount{Provider: "google", Name: identity, Identity: identity,
		Email: identity, Credentials: []byte(`{"refresh_token":"r"}`), GoogleClient: client}); err != nil {
		t.Fatal(err)
	}
}

func TestGoogleClientListAndManaged(t *testing.T) {
	s := clientsServer(t)
	all, err := settings.EffectiveGoogleClients(t.Context(), s.Store)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 2 || all[0].Name != "default" || all[0].Source != "default" || all[1].Name != "work" || all[1].Source != "config" ||
		!all[1].Managed || all[1].Label != "Work (Example Corp)" || !all[1].Ready() {
		t.Fatalf("clients: %+v", all)
	}
	if got, _ := settings.GoogleClientSecret(t.Context(), s.Store, "work"); got != workSecret {
		t.Fatalf("work secret: %d bytes", len(got))
	}
	if got, _ := settings.GoogleClientSecret(t.Context(), s.Store, "default"); got != "GOCSPX-default" {
		t.Fatalf("default secret: %d bytes", len(got))
	}
}

func TestGoogleClientConfigManagedIsRefused(t *testing.T) {
	s := clientsServer(t)
	ctx := app.System(t.Context(), "test")
	_, err := settings.PutGoogleClient(ctx, s.Store, settings.GoogleClientInput{Name: "work", ClientID: labID, ClientSecret: labSecret}, nil)
	wantCode(t, err, apperr.CodeInvalid, "google.clients")
	if strings.Contains(err.Error(), workSecret) || strings.Contains(err.Error(), labSecret) {
		t.Fatalf("error contains a secret: %v", err)
	}
	wantCode(t, settings.DeleteGoogleClient(ctx, s.Store, "work", nil), apperr.CodeInvalid, "configuration")
	_, err = settings.PutGoogleClient(ctx, s.Store, settings.GoogleClientInput{Name: "default", ClientID: labID, ClientSecret: labSecret}, nil)
	wantCode(t, err, apperr.CodeInvalid, "Settings")
	wantCode(t, settings.DeleteGoogleClient(ctx, s.Store, "default", nil), apperr.CodeInvalid, "Settings")
}

func TestGoogleClientStoredSealedAndNeverReturned(t *testing.T) {
	s := clientsServer(t)
	ctx := app.System(t.Context(), "test")
	v, err := settings.PutGoogleClient(ctx, s.Store, settings.GoogleClientInput{Name: "lab", Label: "Lab", ClientID: labID, ClientSecret: labSecret}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if v.Source != "settings" || v.Managed || !v.HasClientSecret || v.Label != "Lab" {
		t.Fatalf("view: %+v", v)
	}
	if got, _ := settings.GoogleClientSecret(ctx, s.Store, "lab"); got != labSecret {
		t.Fatalf("secret does not round trip: %d bytes", len(got))
	}
	// The audit event says a secret was set, never what it is.
	if ev := lastAudit(t, s, "google_client.create"); ev.Details["secret"] != "set" || strings.Contains(toJSON(ev.Details), labSecret) {
		t.Fatalf("create audit details: %v", ev.Details)
	}
	// The stored blob is sealed for this client name and only this one.
	var sealed []byte
	if err := s.Store.Read().QueryRowContext(ctx, `SELECT secret FROM google_clients WHERE name = 'lab'`).Scan(&sealed); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(sealed), labSecret) {
		t.Fatal("the secret is stored in the clear")
	}
	if _, err := s.Store.Keys.Open("secret", []byte("google-client:other"), sealed); err == nil {
		t.Fatal("the sealed secret opens under another client's context")
	}
	// No view or listing holds it (audit details only say replaced/removed).
	all, _ := settings.EffectiveGoogleClients(ctx, s.Store)
	if strings.Contains(toJSON(all), labSecret) || strings.Contains(toJSON(all), workSecret) {
		t.Fatalf("a listing contains a secret: %s", toJSON(all))
	}
	// A rotation keeps the ID and the accounts; leaving the secret out keeps it.
	connectAccount(t, s, "lab@example.com", "lab")
	if _, err := settings.PutGoogleClient(ctx, s.Store, settings.GoogleClientInput{Name: "lab", Label: "Lab 2", ClientID: labID}, nil); err != nil {
		t.Fatal(err)
	}
	if got, _ := settings.GoogleClientSecret(ctx, s.Store, "lab"); got != labSecret {
		t.Fatal("leaving the secret out did not keep it")
	}
	if _, err := settings.PutGoogleClient(ctx, s.Store, settings.GoogleClientInput{Name: "lab", ClientID: labID, ClientSecret: labSecret2}, nil); err != nil {
		t.Fatal(err)
	}
	if got, _ := settings.GoogleClientSecret(ctx, s.Store, "lab"); got != labSecret2 {
		t.Fatal("rotation did not replace the secret")
	}
}

func TestGoogleClientRulesWhileInUse(t *testing.T) {
	s := clientsServer(t)
	ctx := app.System(t.Context(), "test")
	in := settings.GoogleClientInput{Name: "lab", ClientID: labID, ClientSecret: labSecret}
	if _, err := settings.PutGoogleClient(ctx, s.Store, in, nil); err != nil {
		t.Fatal(err)
	}
	connectAccount(t, s, "lab@example.com", "lab")

	in.ClientID = "4321-other.apps.googleusercontent.com"
	_, err := settings.PutGoogleClient(ctx, s.Store, in, nil)
	wantCode(t, err, apperr.CodeConflict, "client_id cannot change")
	wantCode(t, settings.DeleteGoogleClient(ctx, s.Store, "lab", nil), apperr.CodeConflict, "1 account")
	if v, ok, _ := settings.GoogleClientByName(ctx, s.Store, "lab"); !ok || v.ClientID != labID || v.Accounts != 1 {
		t.Fatalf("the refused change altered the client: %+v", v)
	}

	// Free again once the account is gone.
	if _, err := s.Store.Write().ExecContext(ctx, `DELETE FROM accounts WHERE google_client = 'lab'`); err != nil {
		t.Fatal(err)
	}
	if err := settings.DeleteGoogleClient(ctx, s.Store, "lab", nil); err != nil {
		t.Fatal(err)
	}
	wantCode(t, settings.DeleteGoogleClient(ctx, s.Store, "lab", nil), apperr.CodeNotFound, "not found")
}

func TestGoogleClientValidation(t *testing.T) {
	s := clientsServer(t)
	ctx := app.System(t.Context(), "test")
	for name, in := range map[string]settings.GoogleClientInput{
		"bad name":        {Name: "Lab Org", ClientID: labID, ClientSecret: "s"},
		"bad suffix":      {Name: "lab", ClientID: "x", ClientSecret: "s"},
		"no secret":       {Name: "lab", ClientID: labID},
		"both":            {Name: "lab", ClientID: labID, ClientSecret: "s", ClearClientSecret: true},
		"same id as cfg":  {Name: "lab", ClientID: workID, ClientSecret: "s"},
		"same as default": {Name: "lab", ClientID: "1234-abc.apps.googleusercontent.com", ClientSecret: "s"},
		"long label":      {Name: "lab", Label: strings.Repeat("x", 101), ClientID: labID, ClientSecret: "s"},
	} {
		if _, err := settings.PutGoogleClient(ctx, s.Store, in, nil); apperr.CodeOf(err) != apperr.CodeInvalid {
			t.Errorf("%s: got %v", name, err)
		}
	}
	// The label limit counts characters, not bytes.
	if _, err := settings.PutGoogleClient(ctx, s.Store, settings.GoogleClientInput{Name: "lab", Label: strings.Repeat("ž", 100), ClientID: labID, ClientSecret: "s"}, nil); err != nil {
		t.Errorf("a label of 100 two-byte characters: %v", err)
	}
}

// A configuration client hides a stored one of the same name, which applies
// again when the configuration drops it.
func TestGoogleClientNameClash(t *testing.T) {
	s := apptest.New(t)
	ctx := app.System(t.Context(), "test")
	if _, err := settings.PutGoogleClient(ctx, s.Store, settings.GoogleClientInput{Name: "work", Label: "Stored", ClientID: labID, ClientSecret: labSecret}, nil); err != nil {
		t.Fatal(err)
	}
	settings.SetOverrides(s.Store, settings.Overrides{GoogleClients: []settings.GoogleClientOverride{{Name: "work", ClientID: workID, ClientSecret: workSecret}}})
	v, _, _ := settings.GoogleClientByName(ctx, s.Store, "work")
	if v.Source != "config" || v.ClientID != workID || v.Label != "work" {
		t.Fatalf("config does not win: %+v", v)
	}
	if got, _ := settings.GoogleClientSecret(ctx, s.Store, "work"); got != workSecret {
		t.Fatal("the config secret does not win")
	}
	if sh, _ := settings.ShadowedGoogleClients(ctx, s.Store); len(sh) != 1 || sh[0] != "work" {
		t.Fatalf("shadowed: %v", sh)
	}
	all, _ := settings.EffectiveGoogleClients(ctx, s.Store)
	if len(all) != 2 {
		t.Fatalf("a hidden client is listed: %+v", all)
	}
	settings.SetOverrides(s.Store, settings.Overrides{})
	v, _, _ = settings.GoogleClientByName(ctx, s.Store, "work")
	if v.Source != "settings" || v.ClientID != labID {
		t.Fatalf("the stored client does not apply again: %+v", v)
	}
}
