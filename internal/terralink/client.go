package terralink

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/aurimasniekis/go-x/apperr"

	"github.com/aurimasniekis/terraform-provider-terralink/sdk/link"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/schema"

	"github.com/aurimasniekis/go-chronicle/internal/catalog"
	"github.com/aurimasniekis/go-chronicle/internal/clients"
	"github.com/aurimasniekis/go-chronicle/internal/identity"
	"github.com/aurimasniekis/go-chronicle/internal/policy"
	"github.com/aurimasniekis/go-chronicle/internal/store"
)

func grantNames() []string {
	out := make([]string, 0, len(policy.Grants))
	for _, g := range policy.Grants {
		out = append(out, string(g))
	}
	return out
}

func clientSchema() schema.Resource {
	return schema.Resource{
		Docs: schema.Docs{
			Summary:  "An MCP client: an agent that reaches Chronicle's calendar tools with a bearer token.",
			Category: "MCP",
			DescriptionMD: "A client sees only the calendars it has a grant for, and on each does the lower of its grant and the " +
				"calendar's policy. `account_grants` maps an account's slug or ID to the access given on every calendar of the account, " +
				"those connected later included: availability, read, propose or write. `grants` maps a calendar's alias or ID to the " +
				"access on that calendar, which wins over its account's; `none` keeps one calendar of a granted account from the client.\n\n" +
				"Creating the client issues its token, which `token` holds: Chronicle shows a token only once, so Terraform keeps it " +
				"in state to hand it to the agent. Raise `token_version` to issue a new token; the one Terraform issued before is revoked. " +
				"Tokens issued in the web app are left alone.",
			Examples: []schema.Example{{Title: "An assistant that may propose changes to the work calendar", HCL: `resource "tl_chronicle_mcp_client" "assistant" {
  name            = "Assistant"
  description     = "The team's scheduling agent"
  rate_per_minute = 60
  account_grants = {
    "work-google" = "propose"
  }
  grants = {
    (tl_chronicle_calendar.personal.alias) = "availability"
    holidays                               = "none"
  }
}

output "assistant_token" {
  value     = tl_chronicle_mcp_client.assistant.token
  sensitive = true
}`}},
			Notes: []schema.Note{{Kind: "warning", MD: "The client's `token` is kept in Terraform state, which is how Terraform can hand it to the agent. Protect the state, and raise `token_version` to replace the token."}},
		},
		Identity:  schema.Identity{Attributes: []string{"id"}, ImportIDDescription: "the client's ID or slug"},
		Lifecycle: schema.Lifecycle{Update: true, Import: true},
		Attributes: map[string]*schema.Attribute{
			"id": {Type: schema.TypeString, Computed: true, Stable: true, Description: "The client's ID."},
			"slug": {Type: schema.TypeString, Optional: true, Computed: true, KeepPrior: &schema.KeepPrior{},
				Validators: &schema.Validators{Pattern: `^[a-z0-9][a-z0-9_-]{0,62}$`}, Description: "A unique short name; unset: made from the name when created."},
			"name":            {Type: schema.TypeString, Required: true, Validators: &schema.Validators{MinLength: ptr(int64(1)), MaxLength: ptr(int64(100))}, Description: "A name for people."},
			"description":     {Type: schema.TypeString, Optional: true, Validators: &schema.Validators{MaxLength: ptr(int64(1000))}, Description: "What the client is for."},
			"enabled":         {Type: schema.TypeBool, Optional: true, Computed: true, Default: true, Description: "A disabled client's tokens are refused."},
			"tools":           {Type: schema.TypeSet, Element: &schema.TypeSpec{Type: schema.TypeString}, Optional: true, Description: "The tools the client may call, such as list_events; unset: all."},
			"rate_per_minute": {Type: schema.TypeInt64, Optional: true, Computed: true, Default: int64(120), Validators: &schema.Validators{Min: ptr(int64(0)), Max: ptr(int64(10000))}, Description: "Tool calls allowed per minute; 0: no limit."},
			"expires_at":      {Type: schema.TypeString, Optional: true, Description: "When the client stops working, as RFC 3339 such as 2027-01-01T00:00:00Z; unset: never.", Example: "2027-01-01T00:00:00Z"},
			"grants": {Type: schema.TypeMap, Element: &schema.TypeSpec{Type: schema.TypeString}, Optional: true,
				Description: "Calendar alias or ID → access: none, availability, read, propose or write; wins over the account's grant. Unset: no calendar grants."},
			"account_grants": {Type: schema.TypeMap, Element: &schema.TypeSpec{Type: schema.TypeString}, Optional: true,
				Description: "Account slug or ID → access on every calendar of the account without a grant of its own: availability, read, propose or write. Unset: no account grants."},
			"token": {Type: schema.TypeString, Computed: true, Sensitive: true, KeepPrior: &schema.KeepPrior{UnlessChanged: []string{"token_version"}},
				Description: "The bearer token Terraform issued for the client, for its MCP connection. Null after an import."},
			"token_version": {Type: schema.TypeInt64, Optional: true, Description: "Raise it to issue a new token and revoke the one Terraform issued before."},
		},
	}
}

type clientState struct {
	ID            string            `json:"id"`
	Slug          *string           `json:"slug"`
	Name          string            `json:"name"`
	Description   *string           `json:"description"`
	Enabled       bool              `json:"enabled"`
	Tools         []string          `json:"tools"`
	RatePerMinute int64             `json:"rate_per_minute"`
	ExpiresAt     *string           `json:"expires_at"`
	Grants        map[string]string `json:"grants"`
	AccountGrants map[string]string `json:"account_grants"`
	Token         *string           `json:"token"`
	TokenVersion  *int64            `json:"token_version"`
}

// clientApplied is the private state: the token Terraform issued, revoked
// when it is replaced.
type clientApplied struct {
	TokenID string `json:"token_id,omitempty"`
}

func readClientApplied(raw json.RawMessage) clientApplied {
	var a clientApplied
	_ = json.Unmarshal(raw, &a)
	return a
}

// optStr is an optional string in the prior's form: "" stays "" when it was
// configured so, else empty is null.
func optStr(server string, prior *string) *string {
	if prior != nil && *prior == server {
		return prior
	}
	return str(server)
}

func clientOf(c clients.Client, prior clientState, token *string, cals map[string]catalog.Calendar, accs map[string]catalog.Account) clientState {
	s := clientState{ID: c.ID, Slug: ptr(c.Slug), Name: c.Name, Description: optStr(c.Description, prior.Description), Enabled: c.Enabled,
		Tools: optionalList(c.Tools, prior.Tools), RatePerMinute: int64(c.RatePerMinute), Token: token, TokenVersion: prior.TokenVersion}
	if !c.ExpiresAt.IsZero() {
		s.ExpiresAt = ptr(c.ExpiresAt.UTC().Format(time.RFC3339))
		if prior.ExpiresAt != nil {
			if t, err := time.Parse(time.RFC3339, *prior.ExpiresAt); err == nil && t.UnixMilli() == c.ExpiresAt.UnixMilli() {
				s.ExpiresAt = prior.ExpiresAt
			}
		}
	}
	if len(c.Grants) > 0 || prior.Grants != nil {
		keys := slices.Collect(maps.Keys(prior.Grants))
		s.Grants = map[string]string{}
		for _, g := range c.Grants {
			s.Grants[calendarRef(g.CalendarID, cals, keys)] = string(g.Access)
		}
	}
	if len(c.AccountGrants) > 0 || prior.AccountGrants != nil {
		keys := slices.Collect(maps.Keys(prior.AccountGrants))
		s.AccountGrants = map[string]string{}
		for _, g := range c.AccountGrants {
			s.AccountGrants[accountRef(g.AccountID, accs, keys)] = string(g.Access)
		}
	}
	return s
}

// accountRef names an account as the configuration did, else by its slug.
func accountRef(id string, accs map[string]catalog.Account, prior []string) string {
	acc, ok := accs[id]
	for _, p := range prior {
		if p == id || ok && p == acc.Slug {
			return p
		}
	}
	if ok {
		return acc.Slug
	}
	return id
}

// accountIndex maps every account's ID to it.
func (h *handlers) accountIndex(ctx context.Context) (map[string]catalog.Account, error) {
	all, err := h.s.Catalog.Accounts(ctx)
	if err != nil {
		return nil, err
	}
	out := make(map[string]catalog.Account, len(all))
	for _, a := range all {
		out[a.ID] = a
	}
	return out, nil
}

// accountGrantsInput resolves the configured account grants to account IDs.
func accountGrantsInput(grants map[string]string, accs map[string]catalog.Account) ([]clients.AccountGrantInput, map[string]policy.Grant, error) {
	byID := map[string]policy.Grant{}
	named := map[string]string{}
	in := []clients.AccountGrantInput{}
	for _, ref := range slices.Sorted(maps.Keys(grants)) {
		at := "/account_grants/" + strings.NewReplacer("~", "~0", "/", "~1").Replace(ref)
		access := policy.Grant(grants[ref])
		if !access.Valid() {
			return nil, nil, link.InvalidArgument(at, fmt.Sprintf("%q is not an access", grants[ref]), "One of "+strings.Join(grantNames(), ", ")+".")
		}
		var acc catalog.Account
		found := false
		for _, a := range accs {
			if a.ID == ref || a.Slug == ref {
				acc, found = a, true
				break
			}
		}
		if !found {
			return nil, nil, link.InvalidArgument(at, "no account "+ref, "Name an account by its slug or ID; the tl_chronicle_accounts data source lists them.")
		}
		if other, dup := named[acc.ID]; dup {
			return nil, nil, link.InvalidArgument(at, ref+" and "+other+" are the same account", "Give each account one grant.")
		}
		named[acc.ID] = ref
		byID[acc.ID] = access
		in = append(in, clients.AccountGrantInput{Account: acc.ID, Access: access})
	}
	return in, byID, nil
}

func clientInput(c clientState) (clients.Input, error) {
	if strings.TrimSpace(c.Name) != c.Name {
		return clients.Input{}, link.InvalidArgument("/name", "name starts or ends with spaces", "Chronicle would store it without them.")
	}
	in := clients.Input{Name: c.Name, Slug: deref(c.Slug), Description: deref(c.Description), Enabled: c.Enabled,
		Tools: c.Tools, RatePerMinute: ptr(int(c.RatePerMinute))}
	if c.ExpiresAt != nil {
		t, err := time.Parse(time.RFC3339, *c.ExpiresAt)
		if err != nil {
			return in, link.InvalidArgument("/expires_at", "expires_at is not an RFC 3339 time", "Write it as 2027-01-01T00:00:00Z.")
		}
		in.ExpiresAt = t
	}
	return in, nil
}

// grantsInput resolves the configured grants to calendar IDs, refusing what
// SetGrants would, before anything changes.
func grantsInput(grants map[string]string, cals map[string]catalog.Calendar) ([]clients.GrantInput, map[string]policy.Grant, error) {
	byID := map[string]policy.Grant{}
	named := map[string]string{}
	var in []clients.GrantInput
	for _, ref := range slices.Sorted(maps.Keys(grants)) {
		at := "/grants/" + strings.NewReplacer("~", "~0", "/", "~1").Replace(ref)
		access := policy.Grant(grants[ref])
		if !access.ValidForCalendar() {
			return nil, nil, link.InvalidArgument(at, fmt.Sprintf("%q is not an access", grants[ref]), "One of none, "+strings.Join(grantNames(), ", ")+".")
		}
		cal, ok := resolveCalendar(cals, ref)
		if !ok {
			return nil, nil, link.InvalidArgument(at, "no calendar "+ref, "Name a calendar by its alias or ID.")
		}
		if other, dup := named[cal.ID]; dup {
			return nil, nil, link.InvalidArgument(at, ref+" and "+other+" are the same calendar", "Give each calendar one grant.")
		}
		named[cal.ID] = ref
		byID[cal.ID] = access
		in = append(in, clients.GrantInput{Calendar: cal.ID, Access: access})
	}
	return in, byID, nil
}

func sameGrants(c clients.Client, want, wantAccounts map[string]policy.Grant) bool {
	if len(c.Grants) != len(want) || len(c.AccountGrants) != len(wantAccounts) {
		return false
	}
	for _, g := range c.Grants {
		if want[g.CalendarID] != g.Access {
			return false
		}
	}
	for _, g := range c.AccountGrants {
		if wantAccounts[g.AccountID] != g.Access {
			return false
		}
	}
	return true
}

func versionIs(v int64) func(clients.Client) error {
	return func(c clients.Client) error {
		if c.Version != v {
			return apperr.New(apperr.CodeConflict, "the client changed meanwhile; apply again")
		}
		return nil
	}
}

type clientHandler struct{ *handlers }

func (h *clientHandler) Create(ctx context.Context, req *link.CreateRequest) (*link.CreateResponse, error) {
	ctx, err := h.allow(ctx, identity.ClientsManage)
	if err != nil {
		return nil, err
	}
	var cfg clientState
	if err := req.Planned.Decode(&cfg); err != nil {
		return nil, err
	}
	in, err := clientInput(cfg)
	if err != nil {
		return nil, err
	}
	cals, err := h.calendarIndex(ctx)
	if err != nil {
		return nil, h.fail(ctx, "list calendars", err, nil)
	}
	grants, _, err := grantsInput(cfg.Grants, cals)
	if err != nil {
		return nil, err
	}
	accs, err := h.accountIndex(ctx)
	if err != nil {
		return nil, h.fail(ctx, "list accounts", err, nil)
	}
	accGrants, _, err := accountGrantsInput(cfg.AccountGrants, accs)
	if err != nil {
		return nil, err
	}
	created, err := h.s.Clients.Create(ctx, in)
	if err != nil {
		return nil, h.fail(ctx, "create an MCP client", err, clientSchema().Attributes)
	}
	c := created.Client
	if len(grants) > 0 || len(accGrants) > 0 {
		if c, err = h.s.Clients.SetGrants(ctx, c.ID, grants, &accGrants, versionIs(c.Version)); err != nil {
			// Leave nothing behind that Terraform does not know about.
			if derr := h.s.Clients.Delete(store.OwnWork(ctx), created.Client.ID); derr != nil {
				h.s.Log.ErrorContext(ctx, "terralink: remove a half-created MCP client", "error", derr, "client", created.Client.ID)
			}
			return nil, h.fail(ctx, "grant an MCP client calendars", err, clientSchema().Attributes)
		}
	}
	var priv clientApplied
	if len(c.Tokens) == 1 {
		priv.TokenID = c.Tokens[0].ID
	}
	return &link.CreateResponse{State: clientOf(c, cfg, str(created.Token), cals, accs), Private: priv}, nil
}

func (h *clientHandler) Read(ctx context.Context, req *link.ReadRequest) (*link.ReadResponse, error) {
	ctx, err := h.allow(ctx, identity.ClientsRead)
	if err != nil {
		return nil, err
	}
	var prior clientState
	if err := req.Prior.Decode(&prior); err != nil {
		return nil, err
	}
	ref := prior.ID
	if ref == "" {
		ref = deref(prior.Slug)
	}
	c, err := h.s.Clients.Get(ctx, ref)
	if err != nil {
		return nil, h.fail(ctx, "read an MCP client", err, nil)
	}
	cals, err := h.calendarIndex(ctx)
	if err != nil {
		return nil, h.fail(ctx, "list calendars", err, nil)
	}
	accs, err := h.accountIndex(ctx)
	if err != nil {
		return nil, h.fail(ctx, "list accounts", err, nil)
	}
	return &link.ReadResponse{State: clientOf(c, prior, prior.Token, cals, accs), Private: readClientApplied(req.Private)}, nil
}

func (h *clientHandler) Update(ctx context.Context, req *link.UpdateRequest) (*link.UpdateResponse, error) {
	ctx, err := h.allow(ctx, identity.ClientsManage)
	if err != nil {
		return nil, err
	}
	var cfg, prior clientState
	if err := req.Planned.Decode(&cfg); err != nil {
		return nil, err
	}
	if err := req.Prior.Decode(&prior); err != nil {
		return nil, err
	}
	in, err := clientInput(cfg)
	if err != nil {
		return nil, err
	}
	if in.Slug == "" {
		in.Slug = deref(prior.Slug)
	}
	cals, err := h.calendarIndex(ctx)
	if err != nil {
		return nil, h.fail(ctx, "list calendars", err, nil)
	}
	grants, want, err := grantsInput(cfg.Grants, cals)
	if err != nil {
		return nil, err
	}
	accs, err := h.accountIndex(ctx)
	if err != nil {
		return nil, h.fail(ctx, "list accounts", err, nil)
	}
	accGrants, wantAccounts, err := accountGrantsInput(cfg.AccountGrants, accs)
	if err != nil {
		return nil, err
	}
	c, err := h.s.Clients.Update(ctx, prior.ID, in, nil)
	if err != nil {
		return nil, h.fail(ctx, "change an MCP client", err, clientSchema().Attributes)
	}
	if !sameGrants(c, want, wantAccounts) {
		if c, err = h.s.Clients.SetGrants(ctx, c.ID, grants, &accGrants, versionIs(c.Version)); err != nil {
			return nil, h.fail(ctx, "grant an MCP client calendars", err, clientSchema().Attributes)
		}
	}
	priv := readClientApplied(req.Private)
	token := prior.Token
	if deref64(cfg.TokenVersion) != deref64(prior.TokenVersion) {
		raw, tok, err := h.s.Clients.IssueToken(ctx, c.ID, "terraform", 0)
		if err != nil {
			return nil, h.fail(ctx, "issue an MCP client token", err, nil)
		}
		if priv.TokenID != "" {
			// The new token replaced it: this is the server's own work.
			if err := h.s.Clients.RevokeToken(store.OwnWork(ctx), c.ID, priv.TokenID); err != nil && apperr.CodeOf(err) != apperr.CodeNotFound {
				h.s.Log.WarnContext(ctx, "terralink: revoke a replaced MCP client token", "error", err, "client", c.ID)
			}
		}
		token, priv.TokenID = &raw, tok.ID
		if c, err = h.s.Clients.Get(ctx, c.ID); err != nil {
			return nil, h.fail(ctx, "read an MCP client", err, nil)
		}
	}
	return &link.UpdateResponse{State: clientOf(c, cfg, token, cals, accs), Private: priv}, nil
}

func (h *clientHandler) Delete(ctx context.Context, req *link.DeleteRequest) error {
	ctx, err := h.allow(ctx, identity.ClientsManage)
	if err != nil {
		return err
	}
	id, _ := req.Prior.String("id")
	return h.fail(ctx, "remove an MCP client", h.s.Clients.Delete(ctx, id), nil)
}

func (h *clientHandler) Import(ctx context.Context, req *link.ImportRequest) (*link.ImportResponse, error) {
	ctx, err := h.allow(ctx, identity.ClientsRead)
	if err != nil {
		return nil, err
	}
	c, err := h.s.Clients.Get(ctx, req.ID)
	if err != nil {
		return nil, h.fail(ctx, "import an MCP client", err, nil)
	}
	cals, err := h.calendarIndex(ctx)
	if err != nil {
		return nil, h.fail(ctx, "list calendars", err, nil)
	}
	accs, err := h.accountIndex(ctx)
	if err != nil {
		return nil, h.fail(ctx, "list accounts", err, nil)
	}
	return &link.ImportResponse{State: clientOf(c, clientState{}, nil, cals, accs)}, nil
}
