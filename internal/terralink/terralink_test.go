package terralink_test

import (
	"context"
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"testing"

	"github.com/aurimasniekis/go-x/auth/rbac"
	"github.com/aurimasniekis/go-x/config"

	"github.com/aurimasniekis/terraform-provider-terralink/sdk/conformance"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/link"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/linktest"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/protocol"

	"github.com/aurimasniekis/go-chronicle/internal/app"
	"github.com/aurimasniekis/go-chronicle/internal/apptest"
	"github.com/aurimasniekis/go-chronicle/internal/catalog"
	"github.com/aurimasniekis/go-chronicle/internal/clients"
	gcfg "github.com/aurimasniekis/go-chronicle/internal/config"
	"github.com/aurimasniekis/go-chronicle/internal/policy"
	"github.com/aurimasniekis/go-chronicle/internal/provider"
	"github.com/aurimasniekis/go-chronicle/internal/settings"
	"github.com/aurimasniekis/go-chronicle/internal/terralink"
)

// manager may change everything the Link manages.
var manager = [][2]string{
	{"terralink", "manage"},
	{"calendars", "read"}, {"calendars", "manage"}, {"clients", "read"}, {"clients", "manage"},
	{"publishing", "read"}, {"publishing", "manage"}, {"settings", "read"}, {"settings", "manage"},
}

type clientsGrant = clients.GrantInput

func must2[A, B any](a A, b B, err error) (A, B) {
	if err != nil {
		panic(err)
	}
	return a, b
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

// token issues an API token of the administrator with the permissions.
func token(t *testing.T, c *apptest.Client, perms ...[2]string) string {
	t.Helper()
	list := []map[string]string{}
	for _, p := range perms {
		list = append(list, map[string]string{"object": p[0], "action": p[1]})
	}
	var issued struct{ Token string }
	c.Want(http.StatusCreated, "POST", "/api/v1/auth/tokens", map[string]any{"name": "terraform", "permissions": list}, &issued)
	return issued.Token
}

// calendars connects an account with the calendars work and home, as a
// discovery would, and returns the account.
func calendars(t *testing.T, s *apptest.Server) catalog.Account {
	t.Helper()
	ctx := app.System(t.Context(), "test")
	acc, _, err := s.Catalog.CreateAccount(ctx, catalog.NewAccount{
		Provider: "caldav", Name: "Office", Identity: "https://dav.example.com/office/", Email: "me@example.com",
		Config: catalog.AccountConfig{URL: "https://dav.example.com/", Username: "office"}, Credentials: []byte("secret"), Hint: "office",
	})
	if err != nil {
		t.Fatal(err)
	}
	caps := provider.Capabilities{Read: true, Write: true}
	if _, err := s.Catalog.Discovered(ctx, acc.ID, []provider.CalendarInfo{
		{ProviderID: "/office/work/", Name: "Work", Timezone: "Europe/Vilnius", AccessRole: "owner", Primary: true, Capabilities: caps},
		{ProviderID: "/office/home/", Name: "Home", Timezone: "Europe/Vilnius", AccessRole: "owner", Capabilities: caps},
	}); err != nil {
		t.Fatal(err)
	}
	return must(s.Catalog.Account(t.Context(), acc.ID))
}

func services(s *apptest.Server) terralink.Services {
	return terralink.Services{Store: s.Store, Catalog: s.Catalog, Clients: s.Clients, Webhooks: s.Webhooks, Publisher: s.Publisher}
}

// harness runs the Link's handlers with every permission.
func harness(t *testing.T, s *apptest.Server) *linktest.Harness {
	t.Helper()
	svc := services(s)
	svc.Allow = func(ctx context.Context, _ rbac.Permission) (context.Context, error) { return ctx, nil }
	frozen, err := terralink.New(svc)
	if err != nil {
		t.Fatal(err)
	}
	return linktest.New(t, frozen).WithContext(app.System(t.Context(), "terraform"))
}

func restrictions(over map[string]any) map[string]any {
	r := map[string]any{
		"allow_create": true, "allow_update": true, "allow_delete": true, "allow_attendee_changes": true, "allow_series_changes": true,
		"allow_invitations": false, "allow_responses": true, "allow_move_out": true, "own_events_only": false, "approve_destructive": true,
		"conflicts": "warn", "hidden_fields": []any{},
	}
	maps.Copy(r, over)
	return r
}

func publishing(over map[string]any) map[string]any {
	p := map[string]any{"enabled": false, "privacy": "basic", "events": []any{}, "offsets_minutes": []any{}, "at_start": false, "at_end": false}
	maps.Copy(p, over)
	return p
}

func TestConformance(t *testing.T) {
	s := apptest.New(t)
	calendars(t, s)
	tok := token(t, s.Admin(), manager...)
	frozen, err := terralink.New(services(s))
	if err != nil {
		t.Fatal(err)
	}
	fixtures := conformance.Fixtures{
		Resources: map[string]conformance.ResourceFixture{
			"calendar": {
				Create: map[string]any{"calendar": "work", "policy": "read_only"},
				Update: map[string]any{"calendar": "work", "policy": "approval_required", "visible": false,
					"restrictions": map[string]any{"allow_delete": false, "hidden_fields": []any{"attendees"}},
					"publishing":   map[string]any{"enabled": true, "offsets_minutes": []any{60, 15}}},
			},
			"mcp_client": {
				Create: map[string]any{"name": "Conformance", "grants": map[string]any{"work": "read"}},
				Update: map[string]any{"name": "Conformance", "enabled": false, "rate_per_minute": 30, "tools": []any{"list_events"},
					"grants": map[string]any{"work": "propose", "home": "availability"}},
			},
			"webhook": {
				Create: map[string]any{"name": "Hook", "url": "https://hooks.example.com/a"},
				Update: map[string]any{"name": "Hook", "url": "https://hooks.example.com/b", "calendars": []any{"work"}, "event_types": []any{"event.*"}, "privacy": "full"},
			},
			"google_client": {
				Create: map[string]any{"name": "conformance", "client_id": "1234-abc.apps.googleusercontent.com", "secret_wo": "GOCSPX-fixture", "secret_version": 1},
				Update: map[string]any{"name": "conformance", "label": "Conformance", "client_id": "1234-abc.apps.googleusercontent.com", "secret_wo": "GOCSPX-fixture-2", "secret_version": 2},
			},
			"settings": {
				Create: map[string]any{"section": "general", "values": `{"meeting_minutes":45}`},
				Update: map[string]any{"section": "general", "values": `{"meeting_minutes": 60, "timezone": "Europe/Vilnius"}`},
			},
		},
		DataSources: map[string]conformance.DataSourceFixture{
			"calendars": {Config: map[string]any{}},
			"accounts":  {Config: map[string]any{}},
		},
	}
	rep := linktest.Conformance(t, s.Handler(), "", frozen, fixtures, map[string]string{"Authorization": "Bearer " + tok})
	if rep == nil {
		t.Fatal("no report")
	}
	passed := map[string]bool{}
	for _, r := range rep.Results {
		if r.Status == conformance.Pass {
			passed[r.Name] = true
		}
	}
	for typ := range fixtures.Resources {
		for _, check := range []string{"create returns a conforming state that keeps planned values", "read returns the created instance",
			"update returns a conforming state that keeps planned values", "read locates the instance from its identity attributes alone",
			"import by identity returns the instance"} {
			if !passed["resource "+typ+": "+check] {
				t.Errorf("%s: %q did not pass\n%s", typ, check, rep)
			}
		}
	}
	// Destroying the calendar resource hid the calendar again.
	if cal := must(s.Catalog.Calendar(t.Context(), "work")); cal.Policy != policy.Hidden || cal.Publishing.Enabled {
		t.Errorf("after the conformance run: policy %s, publishing %v", cal.Policy, cal.Publishing.Enabled)
	}
}

// post calls a Link operation over HTTP and returns the status and body.
func post(t *testing.T, s *apptest.Server, tok, path, body string) (int, string) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, s.URL+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	if tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func TestPermissions(t *testing.T) {
	s := apptest.New(t)
	calendars(t, s)
	admin := s.Admin()

	// Discovery and the schema are open; the rest needs a token.
	resp := s.Anonymous().Do(t.Context(), "GET", "/.well-known/terralink", nil, nil)
	b, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(b), `"chronicle"`) {
		t.Fatalf("discovery: %d %s", resp.StatusCode, b)
	}
	frozen, err := terralink.New(services(s))
	if err != nil {
		t.Fatal(err)
	}
	contract, _ := json.Marshal(frozen.Contract())
	create := `{"protocol":"1","contract":` + string(contract) + `,"config":{"calendar":"work","policy":"read_only"},` +
		`"planned":{"id":null,"calendar":"work","account_id":null,"account_provider":null,"name":null,"display_name":null,"alias":null,` +
		`"color_override":null,"timezone":null,"sync_enabled":null,"visible":null,"policy":"read_only","restrictions":null,"publishing":null},` +
		`"unknown_paths":["/id","/account_id","/account_provider","/name","/display_name","/alias","/color_override","/timezone","/sync_enabled","/visible","/restrictions","/publishing"]}`
	const path = "/terralink/v1/links/chronicle/resources/calendar/create"

	if code, body := post(t, s, "", path, create); code != http.StatusUnauthorized || !strings.Contains(body, "unauthenticated") {
		t.Fatalf("no token: %d %s", code, body)
	}
	// A token for scripts cannot manage configuration through TerraLink.
	script := token(t, admin, [2]string{"calendars", "read"}, [2]string{"calendars", "manage"})
	if code, body := post(t, s, script, path, create); code != http.StatusForbidden || !strings.Contains(body, "terralink:manage") {
		t.Fatalf("token without terralink:manage: %d %s", code, body)
	}
	// terralink:manage alone does not give what the operation needs.
	reader := token(t, admin, [2]string{"terralink", "manage"}, [2]string{"calendars", "read"})
	if code, body := post(t, s, reader, path, create); code != http.StatusForbidden || !strings.Contains(body, "calendars:manage") {
		t.Fatalf("read-only token: %d %s", code, body)
	}
	if cal := must(s.Catalog.Calendar(t.Context(), "work")); cal.Policy != policy.Hidden {
		t.Fatalf("a refused create changed the policy to %s", cal.Policy)
	}
	writer := token(t, admin, [2]string{"terralink", "manage"}, [2]string{"calendars", "read"}, [2]string{"calendars", "manage"})
	if code, body := post(t, s, writer, path, create); code != http.StatusOK {
		t.Fatalf("create: %d %s", code, body)
	}
	if cal := must(s.Catalog.Calendar(t.Context(), "work")); cal.Policy != policy.ReadOnly {
		t.Fatalf("policy after create: %s", cal.Policy)
	}
	// An unknown calendar points at the attribute.
	bad := strings.ReplaceAll(create, `"calendar":"work"`, `"calendar":"nope"`)
	if code, body := post(t, s, writer, path, bad); code != http.StatusBadRequest || !strings.Contains(body, `"/calendar"`) {
		t.Fatalf("unknown calendar: %d %s", code, body)
	}
}

func TestCalendar(t *testing.T) {
	s := apptest.New(t)
	acc := calendars(t, s)
	h := harness(t, s)
	cfg := map[string]any{
		"calendar": "work", "policy": "approval_required", "alias": "office", "color_override": "#7c3aed",
		"restrictions": restrictions(map[string]any{"allow_delete": false, "conflicts": "reject", "hidden_fields": []any{"attendees", "location"}}),
		"publishing":   publishing(map[string]any{"enabled": true, "privacy": "busy", "events": []any{"created", "deleted"}, "offsets_minutes": []any{15, 60}, "at_start": true}),
	}
	st := h.Create("calendar", cfg)
	cal := must(s.Catalog.Calendar(t.Context(), "office"))
	if st.Values["id"] != cal.ID || st.Values["account_id"] != acc.ID || st.Values["calendar"] != "work" || st.Values["name"] != "Work" {
		t.Fatalf("created: %v", st.Values)
	}
	if cal.Policy != policy.ApprovalRequired || cal.Restrictions.AllowDelete || cal.Restrictions.Conflicts != "reject" || !cal.Restrictions.Hides("location") ||
		!cal.Publishing.Enabled || cal.Publishing.Privacy != "busy" || len(cal.Publishing.Notifications.OffsetsMinutes) != 2 || !cal.Publishing.Notifications.AtStart ||
		cal.ColorOverride != "#7c3aed" || !cal.SyncEnabled || cal.Timezone != "Europe/Vilnius" {
		t.Fatalf("stored: %+v", cal)
	}
	// Refreshing finds the same configuration: no drift.
	st = h.Read("calendar", st)
	if st.Values["policy"] != "approval_required" || st.Values["alias"] != "office" {
		t.Fatalf("read: %v", st.Values)
	}
	// Attributes left out keep what the calendar has.
	st = h.Update("calendar", st, map[string]any{"calendar": "work", "policy": "read_only", "visible": false})
	cal = must(s.Catalog.Calendar(t.Context(), cal.ID))
	if cal.Policy != policy.ReadOnly || cal.Visible || cal.Alias != "office" || cal.Restrictions.AllowDelete || !cal.Publishing.Enabled {
		t.Fatalf("after a partial update: %+v", cal)
	}

	// A change in the web app shows as drift on refresh...
	stale := st
	in := catalog.CalendarUpdate{DisplayName: "Job", Alias: cal.Alias, ColorOverride: cal.ColorOverride, SyncEnabled: true, Visible: cal.Visible,
		Policy: policy.AutoApprove, Restrictions: cal.Restrictions, Publishing: cal.Publishing}
	if _, err := s.Catalog.UpdateCalendar(app.System(t.Context(), "web"), cal.ID, in, nil); err != nil {
		t.Fatal(err)
	}
	// ...and a change from a state read before it is refused.
	if _, err := h.TryUpdate("calendar", stale, map[string]any{"calendar": "work", "policy": "hidden"}); err == nil || !strings.Contains(err.Error(), "changed in Chronicle") {
		t.Fatalf("update over a newer calendar: %v", err)
	}
	st = h.Read("calendar", st)
	if st.Values["policy"] != "auto_approve" || st.Values["display_name"] != "Job" || st.Values["name"] != "Job" {
		t.Fatalf("drift not seen: %v", st.Values)
	}
	st = h.Update("calendar", st, map[string]any{"calendar": "work", "policy": "read_only", "display_name": ""})
	if cal = must(s.Catalog.Calendar(t.Context(), cal.ID)); cal.Policy != policy.ReadOnly || cal.Name != "Work" {
		t.Fatalf("after apply: %s %q", cal.Policy, cal.Name)
	}

	// A time zone override outlives the provider's zone changing; empty goes
	// back to the provider's.
	st = h.Update("calendar", st, map[string]any{"calendar": "work", "policy": "read_only", "timezone_override": "America/New_York"})
	if _, err := s.Catalog.Discovered(app.System(t.Context(), "test"), acc.ID, []provider.CalendarInfo{
		{ProviderID: "/office/work/", Name: "Work", Timezone: "Asia/Tokyo", AccessRole: "owner", Primary: true, Capabilities: provider.Capabilities{Read: true, Write: true}},
		{ProviderID: "/office/home/", Name: "Home", Timezone: "Europe/Vilnius", AccessRole: "owner", Capabilities: provider.Capabilities{Read: true, Write: true}},
	}); err != nil {
		t.Fatal(err)
	}
	cal = must(s.Catalog.Calendar(t.Context(), cal.ID))
	if cal.Timezone != "America/New_York" || cal.ProviderTimezone != "Asia/Tokyo" || cal.TimezoneOverride != "America/New_York" {
		t.Fatalf("after rediscovery: effective %q, provider %q, override %q", cal.Timezone, cal.ProviderTimezone, cal.TimezoneOverride)
	}
	st = h.Read("calendar", st)
	if st.Values["timezone_override"] != "America/New_York" || st.Values["provider_timezone"] != "Asia/Tokyo" || st.Values["timezone"] != "America/New_York" {
		t.Fatalf("read after rediscovery: %v", st.Values)
	}
	st = h.Update("calendar", st, map[string]any{"calendar": "work", "policy": "read_only", "timezone_override": ""})
	if cal = must(s.Catalog.Calendar(t.Context(), cal.ID)); cal.Timezone != "Asia/Tokyo" {
		t.Fatalf("override cleared: effective %q", cal.Timezone)
	}
	if _, err := h.TryUpdate("calendar", st, map[string]any{"calendar": "work", "policy": "read_only", "timezone_override": "Mars/Base"}); err == nil || !strings.Contains(err.Error(), "timezone") {
		t.Fatalf("unknown zone: %v", err)
	}

	// Values Chronicle would change are refused, not rewritten.
	if _, err := h.TryUpdate("calendar", st, map[string]any{"calendar": "work", "policy": "read_only", "display_name": " Work "}); err == nil || !strings.Contains(err.Error(), "/display_name") {
		t.Fatalf("display name with spaces: %v", err)
	}
	if _, err := h.TryUpdate("calendar", st, map[string]any{"calendar": "work", "policy": "read_only",
		"restrictions": restrictions(map[string]any{"hidden_fields": []any{"secrets"}})}); err == nil || !strings.Contains(err.Error(), "/restrictions") {
		t.Fatalf("unknown hidden field: %v", err)
	}
	// Another calendar's alias is a conflict.
	if _, err := h.TryUpdate("calendar", st, map[string]any{"calendar": "work", "policy": "read_only", "alias": "home"}); err == nil || !strings.Contains(err.Error(), "conflict") {
		t.Fatalf("taken alias: %v", err)
	}
	// Calendars cannot be created.
	if _, err := h.TryCreate("calendar", map[string]any{"calendar": "holidays", "policy": "read_only"}); err == nil || !strings.Contains(err.Error(), "/calendar") {
		t.Fatalf("adopting a missing calendar: %v", err)
	}

	// Import by alias.
	imp := h.Import("calendar", "home")
	if imp.Values["calendar"] != "home" || imp.Values["policy"] != nil || imp.Values["effective_policy"] != "hidden" || imp.Values["restrictions"] == nil {
		t.Fatalf("import: %v", imp.Values)
	}

	// Destroying makes the calendar follow its account again; the calendar stays.
	h.Delete("calendar", st)
	cal = must(s.Catalog.Calendar(t.Context(), cal.ID))
	if cal.PolicySource != catalog.PolicyFromAccount || cal.Policy != policy.Hidden || cal.Publishing.Enabled || !cal.Restrictions.AllowDelete ||
		len(cal.Restrictions.HiddenFields) != 0 || cal.Alias != "office" {
		t.Fatalf("after delete: %+v", cal)
	}
	if st = h.Read("calendar", st); st.Values["policy"] != nil || st.Values["effective_policy"] != "hidden" {
		t.Fatalf("read after delete: %v", st.Values)
	}
}

// TestAccountPolicy: an account's policy applies to its calendars without
// one of their own, those discovered later included; a calendar's own wins.
func TestAccountPolicy(t *testing.T) {
	s := apptest.New(t)
	calendars(t, s)
	h := harness(t, s)
	ctx := app.System(t.Context(), "test")
	work := must(s.Catalog.Calendar(ctx, "work"))

	st := h.Create("account", map[string]any{"account": work.AccountSlug, "policy": "read_only",
		"restrictions": restrictions(map[string]any{"hidden_fields": []any{"attendees"}})})
	if st.Values["policy"] != "read_only" || st.Values["id"] != work.AccountID {
		t.Fatalf("create: %v", st.Values)
	}
	for _, c := range must(s.Catalog.Calendars(ctx, catalog.CalendarFilter{AccountID: work.AccountID})) {
		if c.PolicySource == catalog.PolicyFromAccount && (c.Policy != policy.ReadOnly || !slices.Equal(c.Restrictions.HiddenFields, []string{"attendees"})) {
			t.Fatalf("%s follows the account but has %s %v", c.Alias, c.Policy, c.Restrictions.HiddenFields)
		}
	}
	// A calendar found later follows the account.
	caps := provider.Capabilities{Read: true, Write: true}
	if _, err := s.Catalog.Discovered(app.System(ctx, "test"), work.AccountID, []provider.CalendarInfo{
		{ProviderID: "/office/work/", Name: "Work", AccessRole: "owner", Primary: true, Capabilities: caps},
		{ProviderID: "/office/home/", Name: "Home", AccessRole: "owner", Capabilities: caps},
		{ProviderID: "/office/new/", Name: "New", AccessRole: "owner", Capabilities: caps},
	}); err != nil {
		t.Fatal(err)
	}
	var added catalog.Calendar
	for _, c := range must(s.Catalog.Calendars(ctx, catalog.CalendarFilter{AccountID: work.AccountID})) {
		if c.ProviderID == "/office/new/" {
			added = c
		}
	}
	if added.PolicySource != catalog.PolicyFromAccount || added.Policy != policy.ReadOnly {
		t.Fatalf("new calendar: %s from %s", added.Policy, added.PolicySource)
	}
	// A calendar's own policy wins over the account's.
	cs := h.Create("calendar", map[string]any{"calendar": added.ID, "policy": "approval_required"})
	if cs.Values["effective_policy"] != "approval_required" {
		t.Fatalf("own policy: %v", cs.Values)
	}
	st = h.Update("account", st, map[string]any{"account": work.AccountSlug, "policy": "availability_only"})
	if c := must(s.Catalog.Calendar(ctx, added.ID)); c.Policy != policy.ApprovalRequired {
		t.Fatalf("an override followed the account: %s", c.Policy)
	}
	if c := must(s.Catalog.Calendar(ctx, "work")); c.PolicySource == catalog.PolicyFromAccount && c.Policy != policy.AvailabilityOnly {
		t.Fatalf("work did not follow the account: %s", c.Policy)
	}
	// Without its own policy the calendar follows the account again.
	cs = h.Update("calendar", cs, map[string]any{"calendar": added.ID})
	if cs.Values["policy"] != nil || cs.Values["effective_policy"] != "availability_only" {
		t.Fatalf("back to the account: %v", cs.Values)
	}
	// Destroying the account resource hides its calendars again.
	h.Delete("account", st)
	if c := must(s.Catalog.Calendar(ctx, added.ID)); c.Policy != policy.Hidden {
		t.Fatalf("after delete: %s", c.Policy)
	}
}

func TestMCPClient(t *testing.T) {
	s := apptest.New(t)
	calendars(t, s)
	h := harness(t, s)
	ctx := app.System(t.Context(), "test")
	work := must(s.Catalog.Calendar(ctx, "work"))

	// Two grants of one calendar are refused before anything is made.
	if _, err := h.TryCreate("mcp_client", map[string]any{"name": "Twice", "grants": map[string]any{"work": "read", work.ID: "propose"}}); err == nil ||
		!strings.Contains(err.Error(), "same calendar") {
		t.Fatalf("two grants of one calendar: %v", err)
	}
	if _, err := h.TryCreate("mcp_client", map[string]any{"name": "Wrong", "grants": map[string]any{"work": "admin"}}); err == nil ||
		!strings.Contains(err.Error(), "/grants/work") {
		t.Fatalf("unknown access: %v", err)
	}
	if n := len(must(s.Clients.List(ctx))); n != 0 {
		t.Fatalf("refused creates made %d clients", n)
	}

	cfg := map[string]any{"name": "Assistant", "description": "Schedules", "rate_per_minute": 60, "enabled": true,
		"expires_at": "2099-01-01T00:00:00Z", "grants": map[string]any{"work": "propose", "home": "availability"}}
	st := h.Create("mcp_client", cfg)
	tok, _ := st.Values["token"].(string)
	if tok == "" || st.Values["slug"] != "assistant" || st.Values["tools"] != nil || st.Values["expires_at"] != "2099-01-01T00:00:00Z" {
		t.Fatalf("created: %v", st.Values)
	}
	c, err := s.Clients.Authenticate(ctx, tok, netip.MustParseAddr("127.0.0.1"))
	if err != nil || c.Name != "Assistant" || c.RatePerMinute != 60 || len(c.Grants) != 2 {
		t.Fatalf("the token does not work: %v %+v", err, c)
	}
	for _, g := range c.Grants {
		if want := map[string]policy.Grant{"work": policy.GrantPropose, "home": policy.GrantAvailability}[g.Calendar]; g.Access != want {
			t.Fatalf("grant of %s: %s", g.Calendar, g.Access)
		}
	}

	// Refresh keeps the token; Chronicle never shows it again.
	if st = h.Read("mcp_client", st); st.Values["token"] != tok || st.Values["grants"].(map[string]any)["work"] != "propose" {
		t.Fatalf("read: %v", st.Values)
	}
	// A grant changed in the web app shows as drift.
	if _, err := s.Clients.SetGrants(app.System(ctx, "web"), c.ID, []clientsGrant{{Calendar: "work", Access: policy.GrantRead}}, nil, nil); err != nil {
		t.Fatal(err)
	}
	st = h.Read("mcp_client", st)
	if g := st.Values["grants"].(map[string]any); len(g) != 1 || g["work"] != "read" {
		t.Fatalf("drift not seen: %v", st.Values["grants"])
	}

	// Changing what the client may do keeps its token.
	cfg["grants"] = map[string]any{work.ID: "write"}
	cfg["tools"] = []any{"list_events", "get_availability"}
	cfg["rate_per_minute"] = 30
	st = h.Update("mcp_client", st, cfg)
	c = must(s.Clients.Get(ctx, "assistant"))
	if st.Values["token"] != tok || len(c.Grants) != 1 || c.Grants[0].Access != policy.GrantWrite || len(c.Tools) != 2 || c.RatePerMinute != 30 {
		t.Fatalf("after update: %v %+v", st.Values, c)
	}
	if g := st.Values["grants"].(map[string]any); g[work.ID] != "write" {
		t.Fatalf("grants lost their form: %v", g)
	}

	// Raising token_version issues a new token and revokes the old one.
	cfg["token_version"] = 2
	st = h.Update("mcp_client", st, cfg)
	fresh, _ := st.Values["token"].(string)
	if fresh == "" || fresh == tok {
		t.Fatalf("not rotated: %v", st.Values["token"])
	}
	if _, err := s.Clients.Authenticate(ctx, tok, netip.MustParseAddr("127.0.0.1")); err == nil {
		t.Fatal("the replaced token still works")
	}
	if _, err := s.Clients.Authenticate(ctx, fresh, netip.MustParseAddr("127.0.0.1")); err != nil {
		t.Fatalf("the new token: %v", err)
	}

	// Import by slug: the token is not known.
	if imp := h.Import("mcp_client", "assistant"); imp.Values["id"] != c.ID || imp.Values["token"] != nil {
		t.Fatalf("import: %v", imp.Values)
	}
	h.Delete("mcp_client", st)
	if _, err := h.TryRead("mcp_client", st); !link.IsNotFound(err) {
		t.Fatalf("read of a removed client: %v", err)
	}
}

func TestWebhook(t *testing.T) {
	s := apptest.New(t)
	calendars(t, s)
	h := harness(t, s)
	ctx := app.System(t.Context(), "test")
	work := must(s.Catalog.Calendar(ctx, "work"))
	cfg := map[string]any{"name": "Automation", "url": "https://hooks.example.com/chronicle", "calendars": []any{"work"}, "event_types": []any{"event.*"}}
	st := h.Create("webhook", cfg)
	secret, _ := st.Values["secret"].(string)
	w := must(s.Webhooks.Get(ctx, "automation"))
	if secret == "" || !strings.HasSuffix(secret, w.SecretHint) || len(w.Calendars) != 1 || w.Calendars[0] != work.ID || w.Privacy != "basic" {
		t.Fatalf("created: %v %+v", st.Values, w)
	}
	if st = h.Read("webhook", st); st.Values["secret"] != secret || st.Values["calendars"].([]any)[0] != "work" {
		t.Fatalf("read: %v", st.Values)
	}
	if _, err := h.TryUpdate("webhook", st, map[string]any{"name": "Automation", "url": "https://hooks.example.com/chronicle", "event_types": []any{"nothing.here"}}); err == nil ||
		!strings.Contains(err.Error(), "/event_types") {
		t.Fatalf("unknown event type: %v", err)
	}
	cfg["secret_version"] = 1
	st = h.Update("webhook", st, cfg)
	if fresh, _ := st.Values["secret"].(string); fresh == "" || fresh == secret {
		t.Fatalf("not rotated: %v", st.Values["secret"])
	}
	h.Delete("webhook", st)
	if _, err := s.Webhooks.Get(ctx, w.ID); err == nil {
		t.Fatal("the webhook is still there")
	}
}

func TestSettings(t *testing.T) {
	s := apptest.New(t)
	h := harness(t, s)
	ctx := app.System(t.Context(), "test")
	values := `{"timezone": "Europe/Vilnius", "workday_start": "08:30"}`
	st := h.Create("settings", map[string]any{"section": "general", "values": values})
	eff, _ := st.Values["effective"].(string)
	if !strings.Contains(eff, `"meeting_minutes":30`) || !strings.Contains(eff, `"timezone":"Europe/Vilnius"`) {
		t.Fatalf("effective: %s", eff)
	}
	if st = h.Read("settings", st); st.Values["values"] != values {
		t.Fatalf("read changed values: %v", st.Values["values"])
	}
	// A change in the web app shows as drift.
	admin := s.Admin()
	var cur map[string]any
	hdr := admin.Want(http.StatusOK, "GET", "/api/v1/settings/general", nil, &cur)
	cur["meeting_minutes"] = 50
	admin.Want(http.StatusOK, "PUT", "/api/v1/settings/general", cur, nil, http.Header{"If-Match": {hdr.Get("ETag")}})
	st = h.Read("settings", st)
	if !strings.Contains(st.Values["values"].(string), `"meeting_minutes":50`) {
		t.Fatalf("drift not seen: %v", st.Values["values"])
	}
	// A field of another section, and a value the section refuses, point at values.
	if _, err := h.TryUpdate("settings", st, map[string]any{"section": "general", "values": `{"interval_minutes": 3}`}); err == nil || !strings.Contains(err.Error(), "interval_minutes") {
		t.Fatalf("unknown field: %v", err)
	}
	if _, err := h.TryUpdate("settings", st, map[string]any{"section": "general", "values": `{"timezone": "Mars/Base"}`}); err == nil || !strings.Contains(err.Error(), "/values") {
		t.Fatalf("invalid zone: %v", err)
	}
	if _, err := h.TryUpdate("settings", st, map[string]any{"section": "general", "values": values, "secret_wo": "x", "secret_version": 1}); err == nil || !strings.Contains(err.Error(), "secret_wo") {
		t.Fatalf("a secret for general: %v", err)
	}
	// Destroying puts the defaults back.
	h.Delete("settings", st)
	if g := must(settings.Get[settings.General](ctx, s.Store.Read())); g.Timezone != settings.ServerZone() || g.MeetingMinutes != 30 {
		t.Fatalf("after delete: %+v", g)
	}
	if _, err := h.TryRead("settings", st); !link.IsNotFound(err) {
		t.Fatalf("read after delete: %v", err)
	}

	// Secrets go in secret_wo and stay out of state.
	if _, err := h.TryCreate("settings", map[string]any{"section": "google", "values": `{"client_secret": "x"}`}); err == nil || !strings.Contains(err.Error(), "secret_wo") {
		t.Fatalf("secret in values: %v", err)
	}
	g := h.Create("settings", map[string]any{"section": "google", "values": `{"client_id": "1234-abc.apps.googleusercontent.com"}`,
		"secret_wo": "GOCSPX-first", "secret_version": 1})
	raw, _ := json.Marshal(g.Values)
	if strings.Contains(string(raw), "GOCSPX") {
		t.Fatalf("state holds the secret: %s", raw)
	}
	if sec := must(settings.Secret[settings.Google](ctx, s.Store)); sec != "GOCSPX-first" {
		t.Fatalf("stored secret: %q", sec)
	}
	// The same version keeps the stored secret; a new one replaces it.
	g = h.Update("settings", g, map[string]any{"section": "google", "values": `{"client_id": "1234-abc.apps.googleusercontent.com", "write": false}`,
		"secret_wo": "GOCSPX-second", "secret_version": 1})
	if sec := must(settings.Secret[settings.Google](ctx, s.Store)); sec != "GOCSPX-first" {
		t.Fatalf("replaced without a new version: %q", sec)
	}
	g = h.Update("settings", g, map[string]any{"section": "google", "values": `{"client_id": "1234-abc.apps.googleusercontent.com", "write": false}`,
		"secret_wo": "GOCSPX-second", "secret_version": 2})
	if sec := must(settings.Secret[settings.Google](ctx, s.Store)); sec != "GOCSPX-second" {
		t.Fatalf("not replaced: %q", sec)
	}
	// Accounts on the default client keep the section from being destroyed.
	if _, _, err := s.Catalog.CreateAccount(ctx, catalog.NewAccount{Provider: "google", Name: "a@example.com", Identity: "a@example.com",
		Email: "a@example.com", Credentials: []byte(`{"refresh_token":"r"}`), GoogleClient: "default"}); err != nil {
		t.Fatal(err)
	}
	if err := tryResource(t, s, "delete", "settings", g, ""); err == nil || !strings.Contains(err.Error(), "client_secret cannot be cleared") ||
		!strings.Contains(err.Error(), "default Google client") {
		t.Fatalf("delete while in use: %v", err)
	}
	if sec := must(settings.Secret[settings.Google](ctx, s.Store)); sec != "GOCSPX-second" {
		t.Fatalf("the secret did not survive the refused delete: %q", sec)
	}
	if _, err := s.Store.Write().ExecContext(ctx, `DELETE FROM accounts`); err != nil {
		t.Fatal(err)
	}
	h.Delete("settings", g)
	if sec := must(settings.Secret[settings.Google](ctx, s.Store)); sec != "" {
		t.Fatal("the secret survived the delete")
	}

	// Import of a section never set.
	imp := h.Import("settings", "retention")
	if !strings.Contains(imp.Values["effective"].(string), `"audit_days":365`) {
		t.Fatalf("import: %v", imp.Values)
	}
	h.Read("settings", imp)
}

func TestDataSources(t *testing.T) {
	s := apptest.New(t)
	acc := calendars(t, s)
	h := harness(t, s)
	out, err := h.ReadDataSource("calendars", map[string]any{"account": acc.Slug})
	if err != nil {
		t.Fatal(err)
	}
	list, _ := out["calendars"].([]any)
	if len(list) != 2 {
		t.Fatalf("calendars: %v", out)
	}
	first := list[0].(map[string]any)
	if first["alias"] != "work" || first["account"] != acc.Slug || first["policy"] != "hidden" || first["provider"] != "caldav" || first["primary"] != true {
		t.Fatalf("first calendar: %v", first)
	}
	if _, err := h.ReadDataSource("calendars", map[string]any{"account": "nope"}); err == nil {
		t.Fatal("an unknown account was accepted")
	}
	out, err = h.ReadDataSource("accounts", map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	if list, _ := out["accounts"].([]any); len(list) != 1 || list[0].(map[string]any)["id"] != acc.ID {
		t.Fatalf("accounts: %v", out)
	}
}

// TestSettingsPulseURLManagedEventSwitches: with the Pulse URL set by the
// configuration, a Terraform configuration that switches an event kind off
// writes enabled=false (the stored value) and is accepted; changing the URL
// is still refused.
func TestSettingsPulseURLManagedEventSwitches(t *testing.T) {
	s := apptest.New(t, func(c *gcfg.Config) {
		c.Pulse = gcfg.Pulse{URL: "nats://127.0.0.1:4222"}
	})
	h := harness(t, s)

	pv := `{"proposal_events": false}`
	p := h.Create("settings", map[string]any{"section": "pulse", "values": pv})
	if got := h.Read("settings", p); got.Values["values"] != pv || !strings.Contains(got.Values["effective"].(string), `"enabled":true`) {
		t.Fatalf("pulse read differs: %v", got.Values)
	}
	if _, err := h.TryUpdate("settings", p, map[string]any{"section": "pulse", "values": `{"url": "nats://other.example.com:4222"}`}); err == nil || !strings.Contains(err.Error(), "CHRONICLE_PULSE_URL") {
		t.Fatalf("a managed field changed: %v", err)
	}
}

// TestSettingsManagedFieldsPlanNoDifference: a section whose fields the
// configuration sets reads back its effective values, and the values the
// Terraform configuration wrote stay as written, so a plan finds nothing.
func TestSettingsManagedFieldsPlanNoDifference(t *testing.T) {
	const cfgID = "cfg-1234.apps.googleusercontent.com"
	s := apptest.New(t, func(c *gcfg.Config) {
		c.Google = gcfg.Google{ClientID: cfgID}
		c.Pulse = gcfg.Pulse{Prefix: "evt.cfg"}
	})
	h := harness(t, s)

	values := `{"write": false}`
	g := h.Create("settings", map[string]any{"section": "google", "values": values})
	if !strings.Contains(g.Values["effective"].(string), cfgID) {
		t.Fatalf("effective does not show the configured client: %v", g.Values["effective"])
	}
	if got := h.Read("settings", g); got.Values["values"] != values || got.Values["effective"] != g.Values["effective"] {
		t.Fatalf("read after create differs: %v", got.Values)
	}
	// Writing the managed value itself is accepted too, and changes nothing.
	same := `{"client_id": "` + cfgID + `", "write": false}`
	g = h.Update("settings", g, map[string]any{"section": "google", "values": same})
	if got := h.Read("settings", g); got.Values["values"] != same {
		t.Fatalf("read after update differs: %v", got.Values)
	}
	// A different value for a managed field is refused.
	if _, err := h.TryUpdate("settings", g, map[string]any{"section": "google", "values": `{"client_id": "other-1.apps.googleusercontent.com"}`}); err == nil || !strings.Contains(err.Error(), "CHRONICLE_GOOGLE_CLIENT_ID") {
		t.Fatalf("a managed field changed: %v", err)
	}

	pv := `{"enabled": true, "prefix": "evt.cfg"}`
	p := h.Create("settings", map[string]any{"section": "pulse", "values": pv})
	if got := h.Read("settings", p); got.Values["values"] != pv || !strings.Contains(got.Values["effective"].(string), `"prefix":"evt.cfg"`) {
		t.Fatalf("pulse read differs: %v", got.Values)
	}
}

// tryResource runs a delete or an import that may be refused, which the
// harness treats as a failure of the test.
func tryResource(t *testing.T, s *apptest.Server, op, typeID string, prior *linktest.State, importID string) error {
	t.Helper()
	svc := services(s)
	svc.Allow = func(ctx context.Context, _ rbac.Permission) (context.Context, error) { return ctx, nil }
	frozen, err := terralink.New(svc)
	if err != nil {
		t.Fatal(err)
	}
	req := &protocol.ResourceRequest{Protocol: protocol.Version, Contract: frozen.Contract(), RequestID: "test", ImportID: importID}
	if prior != nil {
		if req.Prior, err = json.Marshal(prior.Values); err != nil {
			t.Fatal(err)
		}
		req.Private = prior.Private
	}
	_, err = frozen.ServeResource(app.System(t.Context(), "terraform"), typeID, op, req)
	return err
}

func TestGoogleClientResource(t *testing.T) {
	s := apptest.New(t, func(c *gcfg.Config) {
		c.Google.Clients = []gcfg.GoogleClient{{Name: "cfg", ClientID: "9999-cfg.apps.googleusercontent.com", ClientSecret: config.NewSecret("GOCSPX-cfg")}}
	})
	h := harness(t, s)
	ctx := app.System(t.Context(), "test")
	const id = "1234-abc.apps.googleusercontent.com"

	// A new client needs its secret, and the secret stays out of state.
	if _, err := h.TryCreate("google_client", map[string]any{"name": "work", "client_id": id}); err == nil || !strings.Contains(err.Error(), "secret_wo") {
		t.Fatalf("create without a secret: %v", err)
	}
	st := h.Create("google_client", map[string]any{"name": "work", "label": "Work (Example Corp)", "client_id": id,
		"secret_wo": "GOCSPX-first", "secret_version": 1})
	raw, _ := json.Marshal(st.Values)
	if strings.Contains(string(raw), "GOCSPX") || st.Values["label"] != "Work (Example Corp)" {
		t.Fatalf("state: %s", raw)
	}
	if sec := must(settings.GoogleClientSecret(ctx, s.Store, "work")); sec != "GOCSPX-first" {
		t.Fatalf("stored secret: %q", sec)
	}
	// The same version keeps the secret; a new one replaces it.
	st = h.Update("google_client", st, map[string]any{"name": "work", "label": "Work", "client_id": id, "secret_wo": "GOCSPX-second", "secret_version": 1})
	if sec := must(settings.GoogleClientSecret(ctx, s.Store, "work")); sec != "GOCSPX-first" {
		t.Fatalf("replaced without a new version: %q", sec)
	}
	st = h.Update("google_client", st, map[string]any{"name": "work", "label": "Work", "client_id": id, "secret_wo": "GOCSPX-second", "secret_version": 2})
	if sec := must(settings.GoogleClientSecret(ctx, s.Store, "work")); sec != "GOCSPX-second" {
		t.Fatalf("not replaced: %q", sec)
	}
	if v := h.Read("google_client", st); v.Values["label"] != "Work" {
		t.Fatalf("read: %v", v.Values)
	}
	// An existing name is not taken over by a create.
	if _, err := h.TryCreate("google_client", map[string]any{"name": "work", "client_id": id, "secret_wo": "x"}); err == nil {
		t.Fatal("create over an existing client")
	}
	// A change in Chronicle since the last read is not overwritten.
	if _, err := settings.PutGoogleClient(ctx, s.Store, settings.GoogleClientInput{Name: "work", Label: "Changed", ClientID: id}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := h.TryUpdate("google_client", st, map[string]any{"name": "work", "label": "Mine", "client_id": id, "secret_version": 2}); err == nil {
		t.Fatal("update over a change made elsewhere")
	}

	// Import by name; the secret is not part of it.
	imp := h.Import("google_client", "work")
	raw, _ = json.Marshal(imp.Values)
	if imp.Values["client_id"] != id || strings.Contains(string(raw), "GOCSPX") {
		t.Fatalf("import: %s", raw)
	}

	// Managed names are refused: default, configuration, and unknown ones.
	for _, name := range []string{"default", "cfg"} {
		if _, err := h.TryCreate("google_client", map[string]any{"name": name, "client_id": "5555-x.apps.googleusercontent.com", "secret_wo": "x"}); err == nil {
			t.Fatalf("create of %s", name)
		}
		if err := tryResource(t, s, protocol.OpImport, "google_client", nil, name); err == nil {
			t.Fatalf("import of %s", name)
		}
	}
	if err := tryResource(t, s, protocol.OpImport, "google_client", nil, "nope"); !link.IsNotFound(err) {
		t.Fatalf("import of an unknown client: %v", err)
	}

	// A client in use is not removed (409); free, it is.
	if _, _, err := s.Catalog.CreateAccount(ctx, catalog.NewAccount{Provider: "google", Name: "G", Identity: "g@example.com", Email: "g@example.com",
		Credentials: []byte(`{"refresh_token":"r"}`), GoogleClient: "work"}); err != nil {
		t.Fatal(err)
	}
	if err := tryResource(t, s, protocol.OpDelete, "google_client", imp, ""); err == nil {
		t.Fatal("deleted a client in use")
	}
	if _, err := s.Store.Write().ExecContext(ctx, `DELETE FROM accounts WHERE google_client = 'work'`); err != nil {
		t.Fatal(err)
	}
	h.Delete("google_client", imp)
	if _, ok := must2(settings.GoogleClientByName(ctx, s.Store, "work")); ok {
		t.Fatal("client survived the delete")
	}
	h.Delete("google_client", imp) // already gone: fine
}
