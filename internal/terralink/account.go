package terralink

import (
	"context"
	"encoding/json"

	"github.com/aurimasniekis/go-x/apperr"

	"github.com/aurimasniekis/terraform-provider-terralink/sdk/link"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/schema"

	"github.com/aurimasniekis/go-chronicle/internal/catalog"
	"github.com/aurimasniekis/go-chronicle/internal/identity"
	"github.com/aurimasniekis/go-chronicle/internal/policy"
	"github.com/aurimasniekis/go-chronicle/internal/settings"
)

func accountSchema() schema.Resource {
	return schema.Resource{
		Docs: schema.Docs{
			Summary:  "The MCP policy of a connected calendar account, which its calendars follow unless they set their own.",
			Category: "Calendars",
			DescriptionMD: "Accounts are connected in the web app; Terraform cannot connect or remove one. Creating this resource adopts " +
				"an existing account, named by its slug or ID in `account`, and sets the policy and restrictions of every calendar " +
				"of the account that does not set its own (a `tl_chronicle_calendar` without `policy`), calendars discovered later " +
				"included. Destroying the resource hides the account's calendars from MCP clients again (policy `hidden`) and puts the " +
				"default restrictions back; calendars with a policy of their own keep it.\n\n" +
				"Clients still need a grant: `account_grants` of `tl_chronicle_mcp_client` grants every calendar of an account.",
			Examples: []schema.Example{{Title: "Agents may propose changes to every work calendar", HCL: `resource "tl_chronicle_account" "work" {
  account = "work-google"
  policy  = "approval_required"
  restrictions = {
    allow_delete = false
    conflicts    = "require_approval"
  }
}

# One calendar of the account is kept read-only.
resource "tl_chronicle_calendar" "holidays" {
  calendar = "holidays"
  policy   = "read_only"
}`}},
		},
		Identity:  schema.Identity{Attributes: []string{"id"}, ImportIDDescription: "the account's slug or ID"},
		Lifecycle: schema.Lifecycle{Update: true, Import: true, DetachOnDelete: true},
		Attributes: map[string]*schema.Attribute{
			"id":               {Type: schema.TypeString, Computed: true, Stable: true, Description: "The account's ID."},
			"account":          {Type: schema.TypeString, Required: true, ReplaceOnChange: true, Description: "The account to manage: its slug or ID when it is adopted."},
			"slug":             {Type: schema.TypeString, Computed: true, KeepPrior: &schema.KeepPrior{}, Description: "The account's short name."},
			"name":             {Type: schema.TypeString, Computed: true, KeepPrior: &schema.KeepPrior{}, Description: "A name for people."},
			"account_provider": {Type: schema.TypeString, Computed: true, Stable: true, Description: "The account's provider: google or caldav."},
			"google_client":    {Type: schema.TypeString, Computed: true, KeepPrior: &schema.KeepPrior{}, Description: "The Google OAuth client the account was connected through (Google accounts only)."},
			"policy": {Type: schema.TypeString, Required: true, Validators: &schema.Validators{OneOf: levels(), OneOfDocs: policyDocs},
				Description: "The most any MCP client may do on the account's calendars that do not set their own policy; a client's grant can only lower it."},
			"restrictions": restrictionsAttribute("What changes clients may make beyond the policy on those calendars. " +
				"Unset: kept as they are; set: what it leaves out takes the default."),
		},
	}
}

type accountState struct {
	ID           string             `json:"id"`
	Account      string             `json:"account"`
	Slug         string             `json:"slug"`
	Name         string             `json:"name"`
	Provider     string             `json:"account_provider"`
	GoogleClient *string            `json:"google_client"`
	Policy       string             `json:"policy"`
	Restrictions *restrictionsBlock `json:"restrictions"`
}

// accountApplied is the private state: the account's version when
// Terraform last saw it.
type accountApplied struct {
	Version int64 `json:"version"`
}

func accountOf(a catalog.Account, ref string) (accountState, accountApplied) {
	if ref == "" {
		ref = a.Slug
	}
	return accountState{ID: a.ID, Account: ref, Slug: a.Slug, Name: a.Name, Provider: a.Provider, GoogleClient: str(a.GoogleClient), Policy: string(a.Policy),
		Restrictions: restrictionsOf(a.Restrictions)}, accountApplied{Version: a.Version}
}

type accountHandler struct{ *handlers }

// apply sets the policy of the account ref. version, when not zero, is the
// version Terraform last saw: an account changed since then is not
// overwritten.
func (h *accountHandler) apply(ctx context.Context, ref string, in catalog.AccountPolicy, version int64) (catalog.Account, error) {
	check := func(now catalog.Account) error {
		if version != 0 && now.Version != version {
			return apperr.New(apperr.CodeConflict, "the account %s changed in Chronicle since Terraform read it; refresh and apply again", now.Slug)
		}
		return nil
	}
	acc, changed, err := h.s.Catalog.UpdateAccountPolicy(ctx, ref, in, check)
	if err != nil {
		return acc, h.fail(ctx, "set an account's policy", err, accountSchema().Attributes)
	}
	for _, ch := range changed {
		h.policyChanged(ctx, ch)
	}
	if h.s.Hooks.Calendars != nil {
		h.s.Hooks.Calendars()
	}
	return acc, nil
}

// policyOf is the configured policy, with the restrictions the account has
// when the configuration leaves them out.
func (h *accountHandler) policyOf(ctx context.Context, ref string, cfg accountState) (catalog.AccountPolicy, error) {
	cur, err := h.s.Catalog.Account(ctx, ref)
	if err != nil {
		return catalog.AccountPolicy{}, err
	}
	in := catalog.AccountPolicy{Policy: policy.Access(cfg.Policy), Restrictions: cur.Restrictions}
	if cfg.Restrictions != nil {
		in.Restrictions = policy.Restrictions(*cfg.Restrictions)
	}
	return in, nil
}

func (h *accountHandler) Create(ctx context.Context, req *link.CreateRequest) (*link.CreateResponse, error) {
	ctx, err := h.allow(ctx, identity.CalendarsManage)
	if err != nil {
		return nil, err
	}
	var cfg accountState
	if err := req.Planned.Decode(&cfg); err != nil {
		return nil, err
	}
	in, err := h.policyOf(ctx, cfg.Account, cfg)
	if err != nil {
		if apperr.CodeOf(err) == apperr.CodeNotFound {
			return nil, link.InvalidArgument("/account", "no account "+cfg.Account,
				"Accounts are connected in Chronicle's web app; the tl_chronicle_accounts data source lists them.")
		}
		return nil, h.fail(ctx, "read an account", err, nil)
	}
	acc, err := h.apply(ctx, cfg.Account, in, 0)
	if err != nil {
		return nil, err
	}
	st, priv := accountOf(acc, cfg.Account)
	return &link.CreateResponse{State: st, Private: priv}, nil
}

func (h *accountHandler) Read(ctx context.Context, req *link.ReadRequest) (*link.ReadResponse, error) {
	ctx, err := h.allow(ctx, identity.CalendarsRead)
	if err != nil {
		return nil, err
	}
	var prior accountState
	if err := req.Prior.Decode(&prior); err != nil {
		return nil, err
	}
	ref := prior.ID
	if ref == "" {
		ref = prior.Account
	}
	acc, err := h.s.Catalog.Account(ctx, ref)
	if err != nil {
		return nil, h.fail(ctx, "read an account", err, nil)
	}
	st, priv := accountOf(acc, prior.Account)
	return &link.ReadResponse{State: st, Private: priv}, nil
}

func (h *accountHandler) Update(ctx context.Context, req *link.UpdateRequest) (*link.UpdateResponse, error) {
	ctx, err := h.allow(ctx, identity.CalendarsManage)
	if err != nil {
		return nil, err
	}
	var cfg, prior accountState
	if err := req.Planned.Decode(&cfg); err != nil {
		return nil, err
	}
	if err := req.Prior.Decode(&prior); err != nil {
		return nil, err
	}
	in, err := h.policyOf(ctx, prior.ID, cfg)
	if err != nil {
		return nil, h.fail(ctx, "read an account", err, nil)
	}
	var applied accountApplied
	_ = json.Unmarshal(req.Private, &applied)
	acc, err := h.apply(ctx, prior.ID, in, applied.Version)
	if err != nil {
		return nil, err
	}
	st, priv := accountOf(acc, cfg.Account)
	return &link.UpdateResponse{State: st, Private: priv}, nil
}

// Delete hides the account's calendars from clients again; the account
// itself stays.
func (h *accountHandler) Delete(ctx context.Context, req *link.DeleteRequest) error {
	ctx, err := h.allow(ctx, identity.CalendarsManage)
	if err != nil {
		return err
	}
	id, _ := req.Prior.String("id")
	if _, err := h.s.Catalog.Account(ctx, id); err != nil {
		if apperr.CodeOf(err) == apperr.CodeNotFound {
			return nil
		}
		return h.fail(ctx, "read an account", err, nil)
	}
	defaults, err := settings.Get[settings.Approvals](ctx, h.s.Store.Read())
	if err != nil {
		return h.fail(ctx, "read the approval settings", err, nil)
	}
	_, err = h.apply(ctx, id, catalog.AccountPolicy{Policy: policy.Hidden, Restrictions: defaults.DefaultRestrictions}, 0)
	return err
}

func (h *accountHandler) Import(ctx context.Context, req *link.ImportRequest) (*link.ImportResponse, error) {
	ctx, err := h.allow(ctx, identity.CalendarsRead)
	if err != nil {
		return nil, err
	}
	acc, err := h.s.Catalog.Account(ctx, req.ID)
	if err != nil {
		return nil, h.fail(ctx, "import an account", err, nil)
	}
	st, priv := accountOf(acc, req.ID)
	return &link.ImportResponse{State: st, Private: priv}, nil
}
