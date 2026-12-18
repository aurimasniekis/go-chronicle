package connector_test

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"golang.org/x/oauth2"

	"github.com/aurimasniekis/go-chronicle/internal/app"
	"github.com/aurimasniekis/go-chronicle/internal/catalog"
	"github.com/aurimasniekis/go-chronicle/internal/connector"
	"github.com/aurimasniekis/go-chronicle/internal/provider"
	"github.com/aurimasniekis/go-chronicle/internal/settings"
	"github.com/aurimasniekis/go-chronicle/internal/store"
	"github.com/aurimasniekis/go-chronicle/internal/storetest"

	"github.com/aurimasniekis/go-x/audit"
	"github.com/aurimasniekis/go-x/auditchain"
)

// fakeGoogle is Google's token endpoint and the calendar list, recording
// which client each token request came with.
type fakeGoogle struct {
	mu     sync.Mutex
	tokens []url.Values
}

func (f *fakeGoogle) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	switch r.URL.Path {
	case "/token":
		_ = r.ParseForm()
		f.mu.Lock()
		f.tokens = append(f.tokens, r.PostForm)
		f.mu.Unlock()
		out := map[string]any{"access_token": "access", "token_type": "Bearer", "expires_in": 3600}
		if r.PostForm.Get("grant_type") == "authorization_code" {
			out["refresh_token"] = "refresh-" + r.PostForm.Get("code")
			out["scope"] = "https://www.googleapis.com/auth/calendar.readonly"
		}
		_ = json.NewEncoder(w).Encode(out)
	case "/users/me/calendarList/primary":
		_ = json.NewEncoder(w).Encode(map[string]any{"id": "me@example.com"})
	case "/users/me/calendarList":
		_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{}})
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func (f *fakeGoogle) took() []url.Values {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]url.Values(nil), f.tokens...)
}

const defaultID = "1234-abc.apps.googleusercontent.com"

func TestGoogleAccountsUseTheirClient(t *testing.T) {
	st := storetest.Open(t)
	cat := catalog.New(st)
	ctx := app.System(t.Context(), "test")
	if _, err := settings.Put(ctx, st, settings.Google{ClientID: defaultID, ClientSecret: "secret-default"}, nil); err != nil {
		t.Fatal(err)
	}
	f := &fakeGoogle{}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	c := connector.New(st, cat, "https://chronicle.example.com", slog.New(slog.DiscardHandler))
	c.GoogleEndpoint = &oauth2.Endpoint{AuthURL: srv.URL + "/auth", TokenURL: srv.URL + "/token", AuthStyle: oauth2.AuthStyleInParams}
	c.GoogleAPIBase = srv.URL + "/"
	c.GoogleHTTP = srv.Client()

	// Connecting: the sign-in records the default client, and the code is
	// exchanged with it.
	raw, err := c.StartGoogle(ctx, "usr_1", "ses_1", "")
	if err != nil {
		t.Fatal(err)
	}
	consent, _ := url.Parse(raw)
	if got := consent.Query().Get("client_id"); got != defaultID {
		t.Fatalf("consent URL client_id %q", got)
	}
	var pending string
	if err := st.Read().QueryRowContext(ctx, `SELECT google_client FROM oauth_states`).Scan(&pending); err != nil || pending != settings.DefaultGoogleClient {
		t.Fatalf("pending sign-in client %q (%v)", pending, err)
	}
	acc, err := c.FinishGoogle(ctx, "usr_1", "ses_1", consent.Query().Get("state"), "code1")
	if err != nil {
		t.Fatal(err)
	}
	if acc.GoogleClient != settings.DefaultGoogleClient || acc.Status != catalog.StatusOK {
		t.Fatalf("connected account: client %q, status %q (%s)", acc.GoogleClient, acc.Status, acc.LastError)
	}
	exchange := f.took()[0]
	if exchange.Get("grant_type") != "authorization_code" || exchange.Get("client_id") != defaultID || exchange.Get("client_secret") != "secret-default" {
		t.Fatalf("code exchange: grant %q, client %q", exchange.Get("grant_type"), exchange.Get("client_id"))
	}

	// Refreshing the account's token uses its client.
	before := len(f.took())
	if err := c.Test(ctx, acc.ID); err != nil {
		t.Fatal(err)
	}
	tokens := f.took()
	if len(tokens) != before+1 {
		t.Fatalf("%d token requests, want one more than %d", len(tokens), before)
	}
	if refresh := tokens[before]; refresh.Get("grant_type") != "refresh_token" || refresh.Get("refresh_token") != "refresh-code1" ||
		refresh.Get("client_id") != defaultID || refresh.Get("client_secret") != "secret-default" {
		t.Fatalf("token refresh: grant %q, client %q", refresh.Get("grant_type"), refresh.Get("client_id"))
	}

	// An account issued by a client that is not configured needs a new
	// sign-in, and its token is never sent with another client.
	other, _, err := cat.CreateAccount(ctx, catalog.NewAccount{Provider: provider.Google, Name: "work@example.com", Identity: "work@example.com",
		Credentials: []byte(`{"refresh_token":"refresh-work"}`), Hint: "work", GoogleClient: "work"})
	if err != nil {
		t.Fatal(err)
	}
	before = len(f.took())
	if err := c.Refresh(ctx, other.ID); err == nil {
		t.Fatal("an account of an unknown client was refreshed")
	}
	if n := len(f.took()); n != before {
		t.Fatalf("%d token requests for an account of an unknown client", n-before)
	}
	other, err = cat.Account(ctx, other.ID)
	if err != nil {
		t.Fatal(err)
	}
	const msg = `the Google client "work" is not configured; reconnect the account with another client`
	if other.Status != catalog.StatusNeedsReauth || !strings.HasSuffix(other.LastError, msg) {
		t.Fatalf("account of an unknown client: status %q, error %q", other.Status, other.LastError)
	}

	for name, want := range map[string]int{settings.DefaultGoogleClient: 1, "work": 1, "": 0, "personal": 0} {
		if n, err := cat.AccountsUsingGoogleClient(ctx, name); err != nil || n != want {
			t.Errorf("accounts using %q: %d (%v), want %d", name, n, err, want)
		}
	}
}

// A reconnect stores the client that issued the new credentials.
func TestReconnectRecordsTheClient(t *testing.T) {
	st := storetest.Open(t)
	cat := catalog.New(st)
	ctx := app.System(t.Context(), "test")
	connect := func(client string) catalog.Account {
		t.Helper()
		acc, _, err := cat.CreateAccount(ctx, catalog.NewAccount{Provider: provider.Google, Name: "me@example.com", Identity: "me@example.com",
			Credentials: []byte(`{"refresh_token":"sekrit-token-7f"}`), Hint: "me", GoogleClient: client})
		if err != nil {
			t.Fatal(err)
		}
		return acc
	}
	if acc := connect(""); acc.GoogleClient != settings.DefaultGoogleClient {
		t.Fatalf("new account client %q", acc.GoogleClient)
	}
	if acc := connect("work"); acc.GoogleClient != "work" {
		t.Fatalf("reconnected account client %q", acc.GoogleClient)
	}
	accs, err := cat.Accounts(ctx)
	if err != nil || len(accs) != 1 {
		t.Fatalf("accounts: %d (%v)", len(accs), err)
	}
	// The create and the reconnects are audited with their client. A reconnect
	// records the change only when it moves the account, and no audit event
	// carries the credentials.
	connect("work")
	created := auditEvents(t, st, "account.create")
	if len(created) != 1 || created[0].Details["google_client"] != settings.DefaultGoogleClient {
		t.Fatalf("account.create audit: %+v", created)
	}
	reconnects := auditEvents(t, st, "account.reconnect")
	if len(reconnects) != 2 {
		t.Fatalf("%d account.reconnect events, want 2", len(reconnects))
	}
	if got := clientChangeOf(t, reconnects[0]); got == nil || got.From != settings.DefaultGoogleClient || got.To != "work" {
		t.Fatalf("reconnect through work: google_client %+v", got)
	}
	if got := clientChangeOf(t, reconnects[1]); got != nil {
		t.Fatalf("reconnect through the same client: google_client %+v", got)
	}
	for _, ev := range append(created, reconnects...) {
		raw, err := json.Marshal(ev)
		if err != nil || strings.Contains(string(raw), "sekrit-token-7f") {
			t.Fatalf("audit event %s carries a credential or does not marshal (%v)", ev.Action, err)
		}
	}

	dav, _, err := cat.CreateAccount(ctx, catalog.NewAccount{Provider: provider.CalDAV, Name: "dav", Identity: "me@dav.example.com/home/",
		Credentials: []byte("pw"), Hint: "pw", GoogleClient: "work"})
	if err != nil || dav.GoogleClient != "" {
		t.Fatalf("CalDAV account client %q (%v)", dav.GoogleClient, err)
	}
}

// auditEvents returns the audit events of an action, oldest first.
func auditEvents(t *testing.T, st *store.Store, action string) []audit.Event {
	t.Helper()
	recs, err := st.Chain.Query(t.Context(), auditchain.Filter{Action: action})
	if err != nil {
		t.Fatal(err)
	}
	out := make([]audit.Event, 0, len(recs))
	for _, r := range recs {
		out = append(out, r.Event)
	}
	return out
}

// clientChange is the google_client detail of a change: the client an
// account moved from and to.
type clientChange struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// clientChangeOf returns the google_client detail of an audit event, nil
// when the change kept the client.
func clientChangeOf(t *testing.T, ev audit.Event) *clientChange {
	t.Helper()
	raw, err := json.Marshal(ev.Details)
	if err != nil {
		t.Fatal(err)
	}
	var d struct {
		GoogleClient *clientChange `json:"google_client"`
	}
	if err := json.Unmarshal(raw, &d); err != nil {
		t.Fatal(err)
	}
	return d.GoogleClient
}
