package terralink

import (
	"context"
	"encoding/json"
	"slices"
	"strings"

	"github.com/aurimasniekis/go-x/auth/rbac"
	"github.com/aurimasniekis/go-x/sqlitedb"

	"github.com/aurimasniekis/terraform-provider-terralink/sdk/link"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/protocol"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/schema"

	"github.com/aurimasniekis/go-chronicle/internal/identity"
	"github.com/aurimasniekis/go-chronicle/internal/settings"
	"github.com/aurimasniekis/go-chronicle/internal/store"
)

// section reads and writes one settings section as JSON.
type section struct {
	// read and manage are the permissions of the section, as in the API.
	read, manage rbac.Permission
	// secret names the section's write-only secret, or "" when it has none.
	secret string
	// hook is what runs after the section changed.
	hook   func(Hooks) func()
	get    func(ctx context.Context, st *store.Store) (any, error)
	stored func(ctx context.Context, st *store.Store) (bool, error)
	reset  func(ctx context.Context, st *store.Store) error
	// put stores values given over the section's defaults; secret, when not
	// nil, replaces the section's secret ("" removes it).
	put func(ctx context.Context, st *store.Store, values string, secret *string) (any, error)
}

func sectionOf[T settings.Section](secret string, hook func(Hooks) func()) section {
	name := settings.Name[T]()
	s := section{read: identity.SettingsRead, manage: identity.SettingsManage, secret: secret, hook: hook}
	if name == "pulse" {
		s.read, s.manage = identity.PublishingRead, identity.PublishingManage
	}
	s.get = func(ctx context.Context, st *store.Store) (any, error) {
		// The values in effect, so a configuration that sets a managed field
		// agrees with the server and plans no difference.
		v, err := settings.Effective[T](ctx, st)
		return shown(v), err
	}
	s.stored = func(ctx context.Context, st *store.Store) (bool, error) {
		var n int
		err := st.Read().QueryRowContext(ctx, `SELECT COUNT(*) FROM settings WHERE section = ?`, name).Scan(&n)
		return n > 0, err
	}
	// reset removes the section's row, its secret with it: the section has
	// its defaults again, as on a new installation. The google section is
	// refused (409) while accounts use the default client.
	s.reset = func(ctx context.Context, st *store.Store) error {
		return st.Tx(ctx, "settings.reset", func(tx *sqlitedb.Tx) error {
			if name == settings.Name[settings.Google]() {
				if err := settings.GoogleResetAllowed(ctx, tx); err != nil {
					return err
				}
			}
			res, err := tx.ExecContext(ctx, `DELETE FROM settings WHERE section = ?`, name)
			if err != nil {
				return err
			}
			if n, _ := res.RowsAffected(); n == 0 {
				return nil
			}
			return st.Record(ctx, tx, store.Change{Kind: "settings", Action: "reset", ID: name, Name: name})
		})
	}
	s.put = func(ctx context.Context, st *store.Store, values string, secret *string) (any, error) {
		v := settings.Default[T]()
		if values != "" {
			if err := decodeStrict(values, &v); err != nil {
				return nil, link.InvalidArgument("/values", "values do not fit the section", err.Error())
			}
		}
		switch p := any(&v).(type) {
		case *settings.Pulse:
			if p.Credentials != "" || p.ClearCredentials {
				return nil, link.InvalidArgument("/values", "set Pulse credentials with secret_wo", "values are kept in Terraform state; secret_wo is not.")
			}
			if secret != nil {
				p.Credentials, p.ClearCredentials = *secret, *secret == ""
			}
		case *settings.Google:
			if p.ClientSecret != "" || p.ClearClientSecret {
				return nil, link.InvalidArgument("/values", "set the Google client secret with secret_wo", "values are kept in Terraform state; secret_wo is not.")
			}
			if secret != nil {
				p.ClientSecret, p.ClearClientSecret = *secret, *secret == ""
			}
		}
		if err := settings.Guard(ctx, st, &v); err != nil {
			return nil, err
		}
		if _, err := settings.Put(ctx, st, v, nil); err != nil {
			return nil, err
		}
		out, err := settings.Effective[T](ctx, st)
		return shown(out), err
	}
	return s
}

// shown is a section without what the server keeps for itself.
func shown(v any) any {
	switch p := v.(type) {
	case settings.Pulse:
		p.HasCredentials = false
		return p
	case settings.Google:
		p.HasClientSecret = false
		return p
	}
	return v
}

//nolint:gochecknoglobals // read-only table
var sections = map[string]section{
	"general":   sectionOf[settings.General]("", nil),
	"sync":      sectionOf[settings.Sync]("", func(h Hooks) func() { return h.Sync }),
	"approvals": sectionOf[settings.Approvals]("", nil),
	"retention": sectionOf[settings.Retention]("", nil),
	"pulse":     sectionOf[settings.Pulse]("the NATS .creds file", func(h Hooks) func() { return h.Pulse }),
	"google":    sectionOf[settings.Google]("the OAuth client secret", func(h Hooks) func() { return h.Providers }),
	"caldav":    sectionOf[settings.CalDAV]("", func(h Hooks) func() { return h.Providers }),
	"webhooks":  sectionOf[settings.Webhooks]("", nil),
}

func sectionNames() []string {
	names := make([]string, 0, len(sections))
	for n := range sections {
		names = append(names, n)
	}
	slices.Sort(names)
	return names
}

func joinNames() string { return strings.Join(sectionNames(), ", ") }

func settingsSchema() schema.Resource {
	return schema.Resource{
		Docs: schema.Docs{
			Summary:  "One section of Chronicle's settings: general, sync, approvals, retention, pulse, google, caldav or webhooks.",
			Category: "Settings",
			DescriptionMD: "`values` is the section as JSON, written with `jsonencode()`. What it leaves out takes the default, " +
				"so write only what you change. The fields are those of the API's `GET /api/v1/settings/<section>`. " +
				"Each section exists once: creating one takes it over, and destroying it puts the defaults back, secrets included.\n\n" +
				"Two sections have a secret, which goes in `secret_wo`: Terraform does not store it. Raise `secret_version` to send it again. " +
				"`pulse` takes the NATS .creds file Pulse issued for Chronicle; `google` the OAuth client's secret.",
			Examples: []schema.Example{
				{Title: "Working hours", HCL: `resource "tl_chronicle_settings" "general" {
  section = "general"
  values = jsonencode({
    timezone      = "Europe/Vilnius"
    working_days  = ["monday", "tuesday", "wednesday", "thursday", "friday"]
    workday_start = "08:30"
    workday_end   = "17:30"
  })
}`},
				{Title: "Pulse", HCL: `resource "tl_chronicle_settings" "pulse" {
  section        = "pulse"
  values         = jsonencode({ enabled = true, url = "tls://pulse.example.com:4222" })
  secret_wo      = file("chronicle.creds")
  secret_version = 1
}`},
				{Title: "Google OAuth client", HCL: `resource "tl_chronicle_settings" "google" {
  section        = "google"
  values         = jsonencode({ client_id = "1234-abc.apps.googleusercontent.com", write = true })
  secret_wo      = var.google_client_secret
  secret_version = 1
}`},
			},
		},
		Identity:  schema.Identity{Attributes: []string{"section"}, ImportIDDescription: "the section's name, such as general"},
		Lifecycle: schema.Lifecycle{Update: true, Import: true},
		Attributes: map[string]*schema.Attribute{
			"section":        {Type: schema.TypeString, Required: true, ReplaceOnChange: true, Validators: &schema.Validators{OneOf: sectionNames()}, Description: "The section: " + joinNames() + "."},
			"values":         {Type: schema.TypeString, Optional: true, Description: "The section as JSON; what it leaves out takes the default."},
			"secret_wo":      {Type: schema.TypeString, Optional: true, Sensitive: true, WriteOnly: true, Description: "pulse: the NATS .creds file; google: the OAuth client secret. Never stored by Terraform."},
			"secret_version": {Type: schema.TypeInt64, Optional: true, Description: "Raise it to send secret_wo again."},
			"effective":      {Type: schema.TypeString, Computed: true, Description: "The whole section as Chronicle uses it, defaults included, as JSON."},
		},
	}
}

type settingsHandler struct{ *handlers }

type settingsState struct {
	Section       string  `json:"section"`
	Values        *string `json:"values"`
	SecretVersion *int64  `json:"secret_version"`
	Effective     string  `json:"effective"`
}

// applied is the private state: what the server stored at the last create
// or update, so a read can tell drift from the server's own normalizing.
type applied struct {
	Stored string `json:"stored,omitempty"`
}

// stateOf describes a section. values stay as written while the section is
// what they gave; when it changed elsewhere they become the whole section,
// which shows as a difference to put back.
func stateOf(name string, cur any, prior settingsState, private applied) (settingsState, applied) {
	eff := canonical(cur)
	s := settingsState{Section: name, Values: prior.Values, SecretVersion: prior.SecretVersion, Effective: eff}
	if private.Stored != "" && private.Stored != eff {
		s.Values = &eff
	}
	return s, applied{Stored: eff}
}

func (h *settingsHandler) changed(sec section) {
	if sec.hook == nil {
		return
	}
	if f := sec.hook(h.s.Hooks); f != nil {
		f()
	}
}

func (h *settingsHandler) apply(ctx context.Context, cfg settingsState, config configDecoder, sendSecret bool) (settingsState, applied, error) {
	sec, ok := sections[cfg.Section]
	if !ok {
		return settingsState{}, applied{}, link.InvalidArgument("/section", "no such section", "One of "+joinNames()+".")
	}
	ctx, err := h.allow(ctx, sec.manage)
	if err != nil {
		return settingsState{}, applied{}, err
	}
	var secret *string
	if sendSecret {
		var c struct {
			Secret *string `json:"secret_wo"`
		}
		_ = config.Decode(&c)
		if sec.secret == "" && c.Secret != nil {
			return settingsState{}, applied{}, link.InvalidArgument("/secret_wo", "only the pulse and google sections have a secret", "")
		}
		if sec.secret != "" {
			v := deref(c.Secret)
			secret = &v
		}
	}
	cur, err := sec.put(ctx, h.s.Store, deref(cfg.Values), secret)
	if err != nil {
		err = h.fail(ctx, "change settings", err, nil)
		// The service's field errors concern fields of values.
		if le, ok := err.(*link.Error); ok && le.Code == protocol.CodeInvalidArgument && le.Path == "" {
			err = le.AtPath("/values")
		}
		return settingsState{}, applied{}, err
	}
	h.changed(sec)
	s, priv := stateOf(cfg.Section, cur, cfg, applied{})
	return s, priv, nil
}

func (h *settingsHandler) Create(ctx context.Context, req *link.CreateRequest) (*link.CreateResponse, error) {
	var cfg settingsState
	if err := req.Planned.Decode(&cfg); err != nil {
		return nil, err
	}
	s, priv, err := h.apply(ctx, cfg, req.Config, true)
	if err != nil {
		return nil, err
	}
	return &link.CreateResponse{State: s, Private: priv}, nil
}

func (h *settingsHandler) Read(ctx context.Context, req *link.ReadRequest) (*link.ReadResponse, error) {
	var prior settingsState
	if err := req.Prior.Decode(&prior); err != nil {
		return nil, err
	}
	sec, ok := sections[prior.Section]
	if !ok {
		return nil, link.NotFound("no settings section %q", prior.Section)
	}
	ctx, err := h.allow(ctx, sec.read)
	if err != nil {
		return nil, err
	}
	if set, err := sec.stored(ctx, h.s.Store); err != nil || !set {
		if err != nil {
			return nil, h.fail(ctx, "read settings", err, nil)
		}
		return nil, link.NotFound("the %s settings have their defaults", prior.Section)
	}
	cur, err := sec.get(ctx, h.s.Store)
	if err != nil {
		return nil, h.fail(ctx, "read settings", err, nil)
	}
	s, priv := stateOf(prior.Section, cur, prior, readApplied(req.Private))
	return &link.ReadResponse{State: s, Private: priv}, nil
}

func readApplied(raw []byte) applied {
	var a applied
	_ = json.Unmarshal(raw, &a)
	return a
}

func (h *settingsHandler) Update(ctx context.Context, req *link.UpdateRequest) (*link.UpdateResponse, error) {
	var cfg, prior settingsState
	if err := req.Planned.Decode(&cfg); err != nil {
		return nil, err
	}
	if err := req.Prior.Decode(&prior); err != nil {
		return nil, err
	}
	s, priv, err := h.apply(ctx, cfg, req.Config, deref64(cfg.SecretVersion) != deref64(prior.SecretVersion))
	if err != nil {
		return nil, err
	}
	return &link.UpdateResponse{State: s, Private: priv}, nil
}

// Delete puts the section's defaults back, its secret removed.
func (h *settingsHandler) Delete(ctx context.Context, req *link.DeleteRequest) error {
	name, _ := req.Prior.String("section")
	sec, ok := sections[name]
	if !ok {
		return nil
	}
	ctx, err := h.allow(ctx, sec.manage)
	if err != nil {
		return err
	}
	if err := sec.reset(ctx, h.s.Store); err != nil {
		return h.fail(ctx, "reset settings", err, nil)
	}
	h.changed(sec)
	return nil
}

func (h *settingsHandler) Import(ctx context.Context, req *link.ImportRequest) (*link.ImportResponse, error) {
	sec, ok := sections[req.ID]
	if !ok {
		return nil, link.NotFound("no settings section %q; import one of %s", req.ID, joinNames())
	}
	ctx, err := h.allow(ctx, sec.read)
	if err != nil {
		return nil, err
	}
	cur, err := sec.get(ctx, h.s.Store)
	if err != nil {
		return nil, h.fail(ctx, "import settings", err, nil)
	}
	// A section never set has its defaults and no row; store them, the same
	// values, so the section exists for Terraform from now on.
	if set, err := sec.stored(ctx, h.s.Store); err != nil {
		return nil, h.fail(ctx, "import settings", err, nil)
	} else if !set {
		ctx, err := h.allow(ctx, sec.manage)
		if err != nil {
			return nil, err
		}
		if cur, err = sec.put(ctx, h.s.Store, canonical(cur), nil); err != nil {
			return nil, h.fail(ctx, "import settings", err, nil)
		}
	}
	eff := canonical(cur)
	return &link.ImportResponse{State: settingsState{Section: req.ID, Values: &eff, Effective: eff}, Private: applied{Stored: eff}}, nil
}
