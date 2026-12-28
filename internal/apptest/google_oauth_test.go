package apptest_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"golang.org/x/oauth2"

	"github.com/aurimasniekis/go-x/config"

	"github.com/aurimasniekis/go-chronicle/internal/app"
	"github.com/aurimasniekis/go-chronicle/internal/apptest"
	"github.com/aurimasniekis/go-chronicle/internal/catalog"
	gcfg "github.com/aurimasniekis/go-chronicle/internal/config"
	"github.com/aurimasniekis/go-chronicle/internal/connector"
	"github.com/aurimasniekis/go-chronicle/internal/settings"
)

const (
	defaultClientID = "1234-abc.apps.googleusercontent.com"
	defaultSecret   = "GOCSPX-default"
)

// oauthGoogle is Google for the OAuth flow: the token endpoint (recording
// the client of each request), the revocation endpoint and an empty
// calendar list. Every request to Google goes to it.
type oauthGoogle struct {
	srv     *httptest.Server
	mu      sync.Mutex
	tokens  []url.Values
	revoked []string
}

func newOAuthGoogle(t *testing.T) *oauthGoogle {
	f := &oauthGoogle{}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/token":
			_ = r.ParseForm()
			f.mu.Lock()
			f.tokens = append(f.tokens, r.PostForm)
			f.mu.Unlock()
			// A short-lived access token: every use of an account refreshes,
			// so the test sees which client each refresh is sent with.
			out := map[string]any{"access_token": "access", "token_type": "Bearer", "expires_in": 1}
			if r.PostForm.Get("grant_type") == "authorization_code" {
				out["refresh_token"] = "refresh-" + r.PostForm.Get("code")
				out["scope"] = "https://www.googleapis.com/auth/calendar.readonly"
			}
			_ = json.NewEncoder(w).Encode(out)
		case "/revoke":
			_ = r.ParseForm()
			f.mu.Lock()
			f.revoked = append(f.revoked, r.PostForm.Get("token"))
			f.mu.Unlock()
		case "/users/me/calendarList/primary":
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "me@example.com"})
		case "/users/me/calendarList":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{}})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(f.srv.Close)
	return f
}

// RoundTrip sends every request to the fake, whatever its host.
func (f *oauthGoogle) RoundTrip(r *http.Request) (*http.Response, error) {
	u, _ := url.Parse(f.srv.URL)
	r = r.Clone(r.Context())
	r.URL.Scheme, r.URL.Host, r.Host = u.Scheme, u.Host, ""
	return f.srv.Client().Transport.RoundTrip(r)
}

func (f *oauthGoogle) use(c *connector.Connector) {
	c.GoogleEndpoint = &oauth2.Endpoint{AuthURL: f.srv.URL + "/auth", TokenURL: f.srv.URL + "/token", AuthStyle: oauth2.AuthStyleInParams}
	c.GoogleAPIBase = f.srv.URL + "/"
	c.GoogleHTTP = &http.Client{Transport: f}
}

func (f *oauthGoogle) lastToken() url.Values {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.tokens) == 0 {
		return nil
	}
	return f.tokens[len(f.tokens)-1]
}

// lastExchange is the last token request that exchanged a code.
func (f *oauthGoogle) lastExchange() url.Values {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := len(f.tokens) - 1; i >= 0; i-- {
		if f.tokens[i].Get("grant_type") == "authorization_code" {
			return f.tokens[i]
		}
	}
	return nil
}

func (f *oauthGoogle) revocations() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.revoked...)
}

// oauthServer has the default client and the configuration's "work".
func oauthServer(t *testing.T) (*apptest.Server, *oauthGoogle) {
	f := newOAuthGoogle(t)
	s := apptest.NewWith(t, func(o *app.Options) { o.Connector = f.use }, func(c *gcfg.Config) {
		c.Google = gcfg.Google{
			ClientID: defaultClientID, ClientSecret: config.NewSecret(defaultSecret),
			Clients: []gcfg.GoogleClient{{Name: "work", Label: "Work (Example Corp)", ClientID: workID, ClientSecret: config.NewSecret(workSecret)}},
		}
	})
	return s, f
}

// signIn connects me@example.com through client ("": no body) and returns
// where the callback sent the browser.
func signIn(t *testing.T, admin *apptest.Client, client, code string) *url.URL {
	t.Helper()
	var body any
	if client != "" {
		body = map[string]string{"client": client}
	}
	var start struct {
		URL string `json:"url"`
	}
	admin.Want(200, "POST", "/api/v1/accounts/google/start", body, &start)
	consent, err := url.Parse(start.URL)
	if err != nil {
		t.Fatal(err)
	}
	if client == "" {
		client = settings.DefaultGoogleClient
	}
	want := map[string]string{"default": defaultClientID, "work": workID, "lab": labID}[client]
	if got := consent.Query().Get("client_id"); got != want {
		t.Fatalf("consent URL for %q has client_id %q, want %q", client, got, want)
	}
	h := admin.NoRedirects().Want(http.StatusSeeOther, "GET",
		"/api/v1/accounts/google/callback?"+url.Values{"state": {consent.Query().Get("state")}, "code": {code}}.Encode(), nil, nil)
	dest, err := url.Parse(h.Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	return dest
}

func onlyAccount(t *testing.T, s *apptest.Server) catalog.Account {
	t.Helper()
	accs, err := s.Catalog.Accounts(t.Context())
	if err != nil || len(accs) != 1 {
		t.Fatalf("accounts: %d (%v), want 1", len(accs), err)
	}
	return accs[0]
}

// Connecting through a chosen client exchanges the code with that client,
// and reconnecting through another one moves the account and revokes the
// old client's token.
func TestGoogleConnectWithClientAndMove(t *testing.T) {
	s, f := oauthServer(t)
	admin := s.Admin()

	// The connect menu's list: names, labels and readiness only.
	var choices struct {
		Items []map[string]any `json:"items"`
	}
	admin.Want(200, "GET", "/api/v1/accounts/google/clients", nil, &choices)
	if len(choices.Items) != 2 || choices.Items[1]["name"] != "work" || choices.Items[1]["label"] != "Work (Example Corp)" || choices.Items[1]["ready"] != true {
		t.Fatalf("choices: %v", choices.Items)
	}
	if raw := toJSON(choices); strings.Contains(raw, workID) || strings.Contains(raw, workSecret) {
		t.Fatalf("the choices name a client ID or secret: %s", raw)
	}

	dest := signIn(t, admin, "work", "c1")
	if dest.Query().Get("connected") == "" {
		t.Fatalf("callback sent the browser to %s", dest)
	}
	if x := f.lastExchange(); x.Get("code") != "c1" || x.Get("client_id") != workID || x.Get("client_secret") != workSecret {
		t.Fatalf("code exchange: grant %q, client %q", x.Get("grant_type"), x.Get("client_id"))
	}
	acc := onlyAccount(t, s)
	if acc.GoogleClient != "work" || acc.Status != catalog.StatusOK {
		t.Fatalf("account: client %q, status %q (%s)", acc.GoogleClient, acc.Status, acc.LastError)
	}
	var got catalog.Account
	admin.Want(200, "GET", "/api/v1/accounts/"+acc.ID, nil, &got)
	if got.GoogleClient != "work" {
		t.Fatalf("API account google_client %q", got.GoogleClient)
	}

	// The same client again: the account keeps its client, nothing revoked
	// (revoking a token of the same client could end the new grant).
	signIn(t, admin, "work", "c2")
	if r := f.revocations(); len(r) != 0 {
		t.Fatalf("a reconnect through the same client revoked %v", r)
	}

	// Through the default client: the same account moves, the work token
	// is revoked, and refreshes now use the default client.
	signIn(t, admin, "", "c3")
	if x := f.lastExchange(); x.Get("code") != "c3" || x.Get("client_id") != defaultClientID || x.Get("client_secret") != defaultSecret {
		t.Fatalf("code exchange of the move used %q", x.Get("client_id"))
	}
	moved := onlyAccount(t, s)
	if moved.ID != acc.ID || moved.GoogleClient != settings.DefaultGoogleClient {
		t.Fatalf("after the move: %s client %q", moved.ID, moved.GoogleClient)
	}
	if r := f.revocations(); len(r) != 1 || r[0] != "refresh-c2" {
		t.Fatalf("revoked %v, want the work client's token", r)
	}
	if err := s.Connector.Test(app.System(t.Context(), "test"), moved.ID); err != nil {
		t.Fatal(err)
	}
	if x := f.lastToken(); x.Get("grant_type") != "refresh_token" || x.Get("refresh_token") != "refresh-c3" || x.Get("client_id") != defaultClientID {
		t.Fatalf("refresh after the move: grant %q, client %q", x.Get("grant_type"), x.Get("client_id"))
	}

	// An unknown client is refused at the start.
	admin.Want(409, "POST", "/api/v1/accounts/google/start", map[string]string{"client": "nope"}, nil)
}

// A stored client in use cannot be removed, lose its secret or change its
// ID; a rotated secret is used at once.
func TestGoogleStoredClientInUse(t *testing.T) {
	s, f := oauthServer(t)
	admin := s.Admin()
	var v map[string]any
	admin.Want(200, "PUT", "/api/v1/settings/google/clients/lab", map[string]any{"label": "Lab", "client_id": labID, "client_secret": labSecret}, &v)
	if v["source"] != "settings" || v["has_client_secret"] != true || strings.Contains(toJSON(v), labSecret) {
		t.Fatalf("created: %v", v)
	}
	signIn(t, admin, "lab", "c1")
	acc := onlyAccount(t, s)
	if acc.GoogleClient != "lab" {
		t.Fatalf("account client %q", acc.GoogleClient)
	}

	var problem map[string]any
	admin.Want(409, "DELETE", "/api/v1/settings/google/clients/lab", nil, &problem)
	if d, _ := problem["detail"].(string); !strings.Contains(d, "1 account") {
		t.Fatalf("delete in use: %v", problem)
	}
	h := admin.Want(200, "GET", "/api/v1/settings/google/clients/lab", nil, &v)
	etag := http.Header{"If-Match": {h.Get("ETag")}}
	admin.Want(409, "PUT", "/api/v1/settings/google/clients/lab", map[string]any{"client_id": labID, "clear_client_secret": true}, nil, etag)
	admin.Want(409, "PUT", "/api/v1/settings/google/clients/lab", map[string]any{"client_id": "4321-other.apps.googleusercontent.com"}, nil, etag)
	// Replacing needs If-Match.
	admin.Want(428, "PUT", "/api/v1/settings/google/clients/lab", map[string]any{"client_id": labID, "client_secret": labSecret2}, nil)

	// Cache the account's client, rotate the secret: the next refresh uses
	// the new one, so the change dropped the cached client.
	acc = onlyAccount(t, s)
	if _, err := s.Connector.Provider(t.Context(), acc); err != nil {
		t.Fatal(err)
	}
	admin.Want(200, "PUT", "/api/v1/settings/google/clients/lab", map[string]any{"client_id": labID, "client_secret": labSecret2}, &v, etag)
	p, err := s.Connector.Provider(t.Context(), acc)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.ListCalendars(t.Context()); err != nil {
		t.Fatal(err)
	}
	if x := f.lastToken(); x.Get("client_id") != labID || x.Get("client_secret") != labSecret2 {
		t.Fatalf("refresh after rotation: client %q, new secret %v", x.Get("client_id"), x.Get("client_secret") == labSecret2)
	}

	// The listing never carries a secret.
	var list struct {
		Items []map[string]any `json:"items"`
	}
	admin.Want(200, "GET", "/api/v1/settings/google/clients", nil, &list)
	raw := toJSON(list)
	for _, secret := range []string{defaultSecret, workSecret, labSecret, labSecret2} {
		if strings.Contains(raw, secret) {
			t.Fatalf("the listing contains a secret: %s", raw)
		}
	}
	if len(list.Items) != 3 || list.Items[2]["name"] != "lab" || list.Items[2]["accounts"] != float64(1) {
		t.Fatalf("listing: %v", list.Items)
	}

	// The configuration's and the default client are refused here.
	admin.Want(422, "PUT", "/api/v1/settings/google/clients/work", map[string]any{"client_id": workID, "client_secret": "x"}, nil)
	admin.Want(422, "DELETE", "/api/v1/settings/google/clients/default", nil, nil)
	// Settings → Google cannot give the default client a stored client's ID.
	var g map[string]any
	h = admin.Want(200, "GET", "/api/v1/settings/google", nil, &g)
	admin.Want(422, "PUT", "/api/v1/settings/google", map[string]any{"client_id": labID, "write": true, "push": true}, nil, http.Header{"If-Match": {h.Get("ETag")}})
	admin.Want(422, "PUT", "/api/v1/settings/google", map[string]any{"client_id": workID, "write": true, "push": true}, nil, http.Header{"If-Match": {h.Get("ETag")}})
}

// A callback with an error uses up the state of its own session alone, and
// sends a fixed code on, never its own text.
func TestGoogleCallbackWithAnError(t *testing.T) {
	s, f := oauthServer(t)
	admin, other := s.Admin(), s.Admin()
	start := func() (state string) {
		t.Helper()
		var start struct {
			URL string `json:"url"`
		}
		admin.Want(200, "POST", "/api/v1/accounts/google/start", nil, &start)
		consent, err := url.Parse(start.URL)
		if err != nil {
			t.Fatal(err)
		}
		return consent.Query().Get("state")
	}
	callback := func(c *apptest.Client, q url.Values, want string) {
		t.Helper()
		to := c.NoRedirects().Want(http.StatusSeeOther, "GET", "/api/v1/accounts/google/callback?"+q.Encode(), nil, nil).Get("Location")
		if to != want {
			t.Errorf("sent to %q, want %q", to, want)
		}
	}
	const back = "/calendars?google_error="

	for answer, code := range map[string]string{"access_denied": "denied", "Call 000 <b>now</b>": "failed"} {
		state := start()
		callback(admin, url.Values{"error": {answer}, "state": {state}}, back+code)
		callback(admin, url.Values{"code": {"c1"}, "state": {state}}, back+"expired")
	}
	if accs, err := s.Catalog.Accounts(t.Context()); err != nil || len(accs) != 0 || f.lastExchange() != nil {
		t.Fatalf("%d accounts (%v), exchange %v", len(accs), err, f.lastExchange())
	}

	// Another session can't use up the state.
	state := start()
	callback(other, url.Values{"error": {"access_denied"}, "state": {state}}, back+"denied")
	callback(other, url.Values{"code": {"c2"}, "state": {state}}, back+"expired")
	callback(admin, url.Values{"code": {"c3"}, "state": {state}}, "/calendars?connected="+url.QueryEscape("me-example-com"))
}

// A sign-in whose client was removed before the callback fails cleanly.
func TestGoogleClientRemovedDuringSignIn(t *testing.T) {
	s, _ := oauthServer(t)
	admin := s.Admin()
	admin.Want(200, "PUT", "/api/v1/settings/google/clients/lab", map[string]any{"client_id": labID, "client_secret": labSecret}, nil)
	var start struct {
		URL string `json:"url"`
	}
	admin.Want(200, "POST", "/api/v1/accounts/google/start", map[string]string{"client": "lab"}, &start)
	admin.Want(204, "DELETE", "/api/v1/settings/google/clients/lab", nil, nil)
	consent, _ := url.Parse(start.URL)
	h := admin.NoRedirects().Want(http.StatusSeeOther, "GET",
		"/api/v1/accounts/google/callback?"+url.Values{"state": {consent.Query().Get("state")}, "code": {"c1"}}.Encode(), nil, nil)
	dest, _ := url.Parse(h.Get("Location"))
	if e := dest.Query().Get("google_error"); e != "client" {
		t.Fatalf("callback sent the browser to %s", dest)
	}
	if accs, _ := s.Catalog.Accounts(t.Context()); len(accs) != 0 {
		t.Fatalf("%d accounts after a failed sign-in", len(accs))
	}
}

// Settings that cannot be read during a callback say nothing about the Google
// client.
func TestGoogleCallbackWithSettingsThatCannotBeRead(t *testing.T) {
	s, _ := oauthServer(t)
	admin := s.Admin()
	admin.Want(200, "PUT", "/api/v1/settings/google/clients/lab", map[string]any{"client_id": labID, "client_secret": labSecret}, nil)
	var start struct {
		URL string `json:"url"`
	}
	admin.Want(200, "POST", "/api/v1/accounts/google/start", map[string]string{"client": "lab"}, &start)
	if _, err := s.Store.Write().ExecContext(t.Context(), `UPDATE google_clients SET secret = x'00' WHERE name = 'lab'`); err != nil {
		t.Fatal(err)
	}
	consent, _ := url.Parse(start.URL)
	h := admin.NoRedirects().Want(http.StatusSeeOther, "GET",
		"/api/v1/accounts/google/callback?"+url.Values{"state": {consent.Query().Get("state")}, "code": {"c1"}}.Encode(), nil, nil)
	if to := h.Get("Location"); to != "/calendars?google_error=failed" {
		t.Fatalf("callback sent the browser to %s", to)
	}
}

// An account of a client the configuration dropped needs a new sign-in,
// with the reason, and its token is not sent with another client.
func TestGoogleConfigClientDropped(t *testing.T) {
	s, f := oauthServer(t)
	admin := s.Admin()
	signIn(t, admin, "work", "c1")
	acc := onlyAccount(t, s)
	s.Reconfigure(func(c *gcfg.Config) { c.Google.Clients = nil })
	before := f.lastToken()
	if err := s.Connector.Refresh(app.System(t.Context(), "test"), acc.ID); err == nil {
		t.Fatal("an account of a dropped client was refreshed")
	}
	if fmt.Sprint(f.lastToken()) != fmt.Sprint(before) {
		t.Fatal("a token request was sent for an account of a dropped client")
	}
	acc = onlyAccount(t, s)
	if acc.Status != catalog.StatusNeedsReauth || !strings.Contains(acc.LastError, `the Google client "work" is not configured; reconnect the account with another client`) {
		t.Fatalf("account: status %q, error %q", acc.Status, acc.LastError)
	}
	if gone, err := settings.OrphanedGoogleClients(t.Context(), s.Store); err != nil || gone["work"] != 1 || len(gone) != 1 {
		t.Fatalf("orphaned clients: %v (%v)", gone, err)
	}
}

// Concurrent creations with one client_id: one wins, the others are told
// the ID is taken.
func TestGoogleClientIDUniqueUnderConcurrency(t *testing.T) {
	s := clientsServer(t)
	ctx := app.System(t.Context(), "test")
	var wg sync.WaitGroup
	errs := make([]error, 8)
	for i := range errs {
		wg.Go(func() {
			_, errs[i] = settings.PutGoogleClient(ctx, s.Store, settings.GoogleClientInput{Name: fmt.Sprintf("c%d", i), ClientID: labID, ClientSecret: labSecret}, nil)
		})
	}
	wg.Wait()
	ok := 0
	for _, err := range errs {
		if err == nil {
			ok++
		}
	}
	if ok != 1 {
		t.Fatalf("%d of 8 clients with one client_id were stored: %v", ok, errs)
	}
}

// If-Match names an existing client: on a name no client has it is refused
// (412) and creates nothing; without it the same request creates.
func TestGoogleClientPutIfMatchNeedsExisting(t *testing.T) {
	s, _ := oauthServer(t)
	admin := s.Admin()
	body := map[string]any{"client_id": labID, "client_secret": labSecret}
	admin.Want(412, "PUT", "/api/v1/settings/google/clients/lab", body, nil, http.Header{"If-Match": {"*"}})
	admin.Want(412, "PUT", "/api/v1/settings/google/clients/lab", body, nil, http.Header{"If-Match": {`"abc"`}})
	if _, ok, err := settings.GoogleClientByName(t.Context(), s.Store, "lab"); err != nil || ok {
		t.Fatalf("a refused PUT created the client: found %v, %v", ok, err)
	}
	admin.Want(200, "PUT", "/api/v1/settings/google/clients/lab", body, nil)
}
