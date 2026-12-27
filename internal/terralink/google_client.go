package terralink

import (
	"context"
	"encoding/json"

	"github.com/aurimasniekis/go-x/apperr"

	"github.com/aurimasniekis/terraform-provider-terralink/sdk/link"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/schema"

	"github.com/aurimasniekis/go-chronicle/internal/identity"
	"github.com/aurimasniekis/go-chronicle/internal/settings"
)

func googleClientSchema() schema.Resource {
	return schema.Resource{
		Docs: schema.Docs{
			Summary:  "An extra Google OAuth client, such as a work Cloud project's, that accounts can be connected through.",
			Category: "Settings",
			DescriptionMD: "The client Settings → Google edits is the client named `default` (the `google` settings section). " +
				"This resource stores more of them, each under a fixed `name`; accounts are then connected through one of them in the " +
				"web app. Clients set by `google.clients` in the configuration file and `default` cannot be managed here. " +
				"A client cannot be removed, lose its secret or change its `client_id` while accounts use it; a new secret for the same client is fine.",
			Examples: []schema.Example{{Title: "A work client", HCL: `resource "tl_chronicle_google_client" "work" {
  name           = "work"
  label          = "Work (Example Corp)"
  client_id      = "1234-abc.apps.googleusercontent.com"
  secret_wo      = var.work_client_secret
  secret_version = 1
}`}},
			Notes: []schema.Note{{Kind: "note", MD: "The secret is `secret_wo`: Terraform never stores it. Raise `secret_version` to send it again, for a rotation."}},
		},
		Identity:  schema.Identity{Attributes: []string{"name"}, ImportIDDescription: "the client's name"},
		Lifecycle: schema.Lifecycle{Update: true, Import: true},
		Attributes: map[string]*schema.Attribute{
			"name": {Type: schema.TypeString, Required: true, ReplaceOnChange: true,
				Validators:  &schema.Validators{Pattern: `^[a-z0-9][a-z0-9_-]{0,31}$`},
				Description: "The client's name: lowercase letters, digits, - and _. It cannot change; default is reserved."},
			"label": {Type: schema.TypeString, Optional: true, Computed: true, KeepPrior: &schema.KeepPrior{},
				Validators: &schema.Validators{MaxLength: ptr(int64(100))}, Description: "Shown when connecting an account; unset: the name."},
			"client_id": {Type: schema.TypeString, Required: true, Validators: &schema.Validators{MaxLength: ptr(int64(512))},
				Description: "The OAuth client ID, ending in .apps.googleusercontent.com."},
			"secret_wo": {Type: schema.TypeString, Optional: true, Sensitive: true, WriteOnly: true,
				Description: "The OAuth client secret; required to create the client. Never stored by Terraform."},
			"secret_version": {Type: schema.TypeInt64, Optional: true, Description: "Raise it to send secret_wo again."},
		},
	}
}

type googleClientState struct {
	Name          string `json:"name"`
	Label         string `json:"label"`
	ClientID      string `json:"client_id"`
	SecretVersion *int64 `json:"secret_version"`
}

// googleClientApplied is the private state: the stored client's version when
// Terraform last saw it.
type googleClientApplied struct {
	Version int64 `json:"version"`
}

func googleClientOf(v settings.GoogleClientView, prior googleClientState) (googleClientState, googleClientApplied) {
	return googleClientState{Name: v.Name, Label: v.Label, ClientID: v.ClientID, SecretVersion: prior.SecretVersion}, googleClientApplied{Version: v.Version}
}

type googleClientHandler struct{ *handlers }

func (h *googleClientHandler) changed() {
	if h.s.Hooks.Providers != nil {
		h.s.Hooks.Providers()
	}
}

// put stores the client; sendSecret says secret_wo is to be sent (a new
// client always sends it). version, when not zero, is what Terraform last saw.
func (h *googleClientHandler) put(ctx context.Context, cfg googleClientState, config configDecoder, sendSecret, create bool, version int64) (settings.GoogleClientView, error) {
	in := settings.GoogleClientInput{Name: cfg.Name, Label: cfg.Label, ClientID: cfg.ClientID}
	if sendSecret {
		var c struct {
			Secret *string `json:"secret_wo"`
		}
		_ = config.Decode(&c)
		if deref(c.Secret) == "" {
			return settings.GoogleClientView{}, link.InvalidArgument("/secret_wo", "give the client's secret in secret_wo",
				"A new client needs one, and raising secret_version sends it again.")
		}
		in.ClientSecret = *c.Secret
	}
	v, err := settings.PutGoogleClient(ctx, h.s.Store, in, func(cur *settings.GoogleClientView) error {
		switch {
		case create && cur != nil:
			return apperr.New(apperr.CodeConflict, "the Google client %q exists already: import it (terraform import) to manage it", cfg.Name)
		case !create && cur == nil:
			return apperr.New(apperr.CodeNotFound, "Google client %q not found", cfg.Name)
		case !create && version != 0 && cur.Version != version:
			return apperr.New(apperr.CodeConflict, "the Google client %s changed in Chronicle since Terraform read it; refresh and apply again", cfg.Name)
		}
		return nil
	})
	if err != nil {
		return v, h.fail(ctx, "store a Google client", err, googleClientSchema().Attributes)
	}
	h.changed()
	return v, nil
}

func (h *googleClientHandler) Create(ctx context.Context, req *link.CreateRequest) (*link.CreateResponse, error) {
	ctx, err := h.allow(ctx, identity.SettingsManage)
	if err != nil {
		return nil, err
	}
	var cfg googleClientState
	if err := req.Planned.Decode(&cfg); err != nil {
		return nil, err
	}
	v, err := h.put(ctx, cfg, req.Config, true, true, 0)
	if err != nil {
		return nil, err
	}
	st, priv := googleClientOf(v, cfg)
	return &link.CreateResponse{State: st, Private: priv}, nil
}

func (h *googleClientHandler) Read(ctx context.Context, req *link.ReadRequest) (*link.ReadResponse, error) {
	ctx, err := h.allow(ctx, identity.SettingsRead)
	if err != nil {
		return nil, err
	}
	var prior googleClientState
	if err := req.Prior.Decode(&prior); err != nil {
		return nil, err
	}
	v, ok, err := settings.GoogleClientByName(ctx, h.s.Store, prior.Name)
	if err != nil {
		return nil, h.fail(ctx, "read a Google client", err, nil)
	}
	if !ok || v.Source != settings.GoogleSourceSettings {
		return nil, link.NotFound("no stored Google client %q", prior.Name)
	}
	st, priv := googleClientOf(v, prior)
	return &link.ReadResponse{State: st, Private: priv}, nil
}

func (h *googleClientHandler) Update(ctx context.Context, req *link.UpdateRequest) (*link.UpdateResponse, error) {
	ctx, err := h.allow(ctx, identity.SettingsManage)
	if err != nil {
		return nil, err
	}
	var cfg, prior googleClientState
	if err := req.Planned.Decode(&cfg); err != nil {
		return nil, err
	}
	if err := req.Prior.Decode(&prior); err != nil {
		return nil, err
	}
	var applied googleClientApplied
	_ = json.Unmarshal(req.Private, &applied)
	v, err := h.put(ctx, cfg, req.Config, deref64(cfg.SecretVersion) != deref64(prior.SecretVersion), false, applied.Version)
	if err != nil {
		return nil, err
	}
	st, priv := googleClientOf(v, cfg)
	return &link.UpdateResponse{State: st, Private: priv}, nil
}

func (h *googleClientHandler) Delete(ctx context.Context, req *link.DeleteRequest) error {
	ctx, err := h.allow(ctx, identity.SettingsManage)
	if err != nil {
		return err
	}
	name, _ := req.Prior.String("name")
	err = settings.DeleteGoogleClient(ctx, h.s.Store, name, nil)
	if apperr.CodeOf(err) == apperr.CodeNotFound {
		return nil
	}
	if err = h.fail(ctx, "remove a Google client", err, nil); err != nil {
		return err
	}
	h.changed()
	return nil
}

func (h *googleClientHandler) Import(ctx context.Context, req *link.ImportRequest) (*link.ImportResponse, error) {
	ctx, err := h.allow(ctx, identity.SettingsRead)
	if err != nil {
		return nil, err
	}
	if err := settings.GuardGoogleClient(h.s.Store, req.ID); err != nil {
		return nil, h.fail(ctx, "import a Google client", err, nil)
	}
	v, ok, err := settings.GoogleClientByName(ctx, h.s.Store, req.ID)
	if err != nil {
		return nil, h.fail(ctx, "import a Google client", err, nil)
	}
	if !ok {
		return nil, link.NotFound("no stored Google client %q", req.ID)
	}
	st, priv := googleClientOf(v, googleClientState{})
	return &link.ImportResponse{State: st, Private: priv}, nil
}
