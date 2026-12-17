package apptest_test

import (
	"net/http"
	"slices"
	"testing"

	"github.com/aurimasniekis/go-chronicle/internal/app"
	"github.com/aurimasniekis/go-chronicle/internal/apptest"
	"github.com/aurimasniekis/go-chronicle/internal/catalog"
	"github.com/aurimasniekis/go-chronicle/internal/policy"
	"github.com/aurimasniekis/go-chronicle/internal/provider"
)

// TestAccountPolicyAndGrants: a client granted an account sees every
// calendar of it under the account's policy, calendars discovered later
// included; a calendar's own policy and grant (none included) win.
func TestAccountPolicyAndGrants(t *testing.T) {
	s := apptest.New(t)
	admin := s.Admin()
	ctx := app.System(t.Context(), "test")
	acc, _, err := s.Catalog.CreateAccount(ctx, catalog.NewAccount{Provider: provider.CalDAV, Name: "Office", Identity: "https://dav.example.com/office/",
		Config: catalog.AccountConfig{URL: "https://dav.example.com/", Username: "office"}, Credentials: []byte("secret"), Hint: "office"})
	if err != nil {
		t.Fatal(err)
	}
	caps := provider.Capabilities{Read: true, Write: true}
	infos := []provider.CalendarInfo{
		{ProviderID: "/office/work/", Name: "Work", AccessRole: "owner", Primary: true, Capabilities: caps},
		{ProviderID: "/office/home/", Name: "Home", AccessRole: "owner", Capabilities: caps},
	}
	if _, err := s.Catalog.Discovered(ctx, acc.ID, infos); err != nil {
		t.Fatal(err)
	}
	// The calendars must be synchronized to be usable.
	if _, err := s.Store.Write().ExecContext(t.Context(), `UPDATE accounts SET status = 'ok'`); err != nil {
		t.Fatal(err)
	}

	var made struct {
		Token  string `json:"token"`
		Client struct {
			ID   string `json:"id"`
			ETag string `json:"etag"`
		} `json:"client"`
	}
	admin.Want(201, "POST", "/api/v1/mcp-clients", map[string]any{"name": "Agent", "enabled": true}, &made)
	agent := s.WithToken(made.Token)
	sees := func() map[string]string {
		t.Helper()
		var out struct {
			Calendars []struct {
				ID     string `json:"id"`
				Access string `json:"access"`
			} `json:"calendars"`
		}
		agent.Want(200, "GET", "/agent/v1/calendars", nil, &out)
		m := map[string]string{}
		for _, c := range out.Calendars {
			m[c.ID] = c.Access
		}
		return m
	}

	// A new account hides its calendars.
	var account struct {
		ETag   string `json:"etag"`
		Policy string `json:"policy"`
	}
	admin.Want(200, "GET", "/api/v1/accounts/"+acc.ID, nil, &account)
	if account.Policy != "hidden" {
		t.Fatalf("new account policy %q", account.Policy)
	}
	h := admin.Want(200, "PUT", "/api/v1/accounts/"+acc.ID+"/policy", map[string]any{"policy": "approval_required", "restrictions": policy.DefaultRestrictions()},
		&account, http.Header{"If-Match": {account.ETag}})
	if account.Policy != "approval_required" || h.Get("ETag") != account.ETag {
		t.Fatalf("account policy: %+v (ETag %s)", account, h.Get("ETag"))
	}
	if got := sees(); len(got) != 0 {
		t.Fatalf("without a grant the client sees %v", got)
	}

	var client struct {
		ETag string `json:"etag"`
	}
	admin.Want(200, "PUT", "/api/v1/mcp-clients/"+made.Client.ID+"/grants",
		map[string]any{"grants": []any{}, "account_grants": []any{map[string]any{"account": acc.Slug, "access": "write"}}},
		&client, http.Header{"If-Match": {made.Client.ETag}})
	if got := sees(); got["work"] != "approval_required" || got["home"] != "approval_required" {
		t.Fatalf("account grant: %v", got)
	}

	// A calendar found later is granted too.
	if _, err := s.Catalog.Discovered(ctx, acc.ID, append(infos, provider.CalendarInfo{ProviderID: "/office/team/", Name: "Team", AccessRole: "owner", Capabilities: caps})); err != nil {
		t.Fatal(err)
	}
	if got := sees(); got["team"] != "approval_required" {
		t.Fatalf("new calendar: %v", got)
	}

	// A calendar's own policy wins; a grant of none keeps one calendar out,
	// and granting only calendars (account_grants left out) keeps the account grant.
	var home struct {
		ETag       string             `json:"etag"`
		Publishing catalog.Publishing `json:"publishing"`
	}
	admin.Want(200, "GET", "/api/v1/calendars/home", nil, &home)
	publishing := home.Publishing
	admin.Want(200, "PUT", "/api/v1/calendars/home", map[string]any{"alias": "home", "display_name": "", "color_override": "", "timezone_override": "", "sync_enabled": true, "visible": true, "policy_source": "calendar",
		"policy": "read_only", "restrictions": policy.DefaultRestrictions(), "publishing": publishing}, nil, http.Header{"If-Match": {home.ETag}})
	admin.Want(200, "PUT", "/api/v1/mcp-clients/"+made.Client.ID+"/grants",
		map[string]any{"grants": []any{map[string]any{"calendar": "team", "access": "none"}}}, &client, http.Header{"If-Match": {client.ETag}})
	got := sees()
	if got["work"] != "approval_required" || got["home"] != "read_only" || got["team"] != "" {
		t.Fatalf("overrides: %v", got)
	}

	// Following the account again.
	admin.Want(200, "GET", "/api/v1/calendars/home", nil, &home)
	var cal catalog.Calendar
	admin.Want(200, "PUT", "/api/v1/calendars/home", map[string]any{"alias": "home", "display_name": "", "color_override": "", "timezone_override": "", "sync_enabled": true, "visible": true, "policy_source": "account",
		"restrictions": policy.DefaultRestrictions(), "publishing": publishing}, &cal, http.Header{"If-Match": {home.ETag}})
	if cal.PolicySource != "account" || cal.Policy != "approval_required" {
		t.Fatalf("back to the account: %s from %s", cal.Policy, cal.PolicySource)
	}
	var list struct {
		Items []struct {
			Calendar string `json:"calendar"`
			Access   string `json:"access"`
		} `json:"grants"`
		Accounts []struct {
			Account string `json:"account"`
			Access  string `json:"access"`
		} `json:"account_grants"`
	}
	admin.Want(200, "GET", "/api/v1/mcp-clients/"+made.Client.ID, nil, &list)
	if len(list.Accounts) != 1 || list.Accounts[0].Account != acc.Slug || list.Accounts[0].Access != "write" ||
		!slices.ContainsFunc(list.Items, func(g struct {
			Calendar string `json:"calendar"`
			Access   string `json:"access"`
		}) bool {
			return g.Calendar == "team" && g.Access == "none"
		}) {
		t.Fatalf("client grants: %+v", list)
	}
}
