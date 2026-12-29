package terralink

import (
	"context"
	"strings"

	"github.com/aurimasniekis/terraform-provider-terralink/sdk/link"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/schema"

	"github.com/aurimasniekis/go-chronicle/internal/catalog"
	"github.com/aurimasniekis/go-chronicle/internal/identity"
	"github.com/aurimasniekis/go-chronicle/internal/publish"
	"github.com/aurimasniekis/go-chronicle/internal/store"
)

func webhookSchema() schema.Resource {
	rotated := &schema.KeepPrior{UnlessChanged: []string{"secret_version"}}
	return schema.Resource{
		Docs: schema.Docs{
			Summary:  "A webhook: an HTTP endpoint Chronicle posts calendar and proposal events to, signed with a secret.",
			Category: "Publishing",
			DescriptionMD: "Chronicle delivers the events of calendars that publish (see the calendar's `publishing`), and of proposals, " +
				"retrying failed deliveries. Each delivery is signed with the webhook's secret. A destination on a private network " +
				"must be allowed in the `webhooks` settings section first.",
			Examples: []schema.Example{{Title: "Event changes of the work calendar", HCL: `resource "tl_chronicle_webhook" "automation" {
  name        = "Automation"
  url         = "https://hooks.example.com/chronicle"
  calendars   = [tl_chronicle_calendar.work.alias]
  event_types = ["event.*"]
  privacy     = "basic"
}

output "webhook_secret" {
  value     = tl_chronicle_webhook.automation.secret
  sensitive = true
}`}},
			Notes: []schema.Note{{Kind: "warning", MD: "The webhook's `secret` is kept in Terraform state, which is how Terraform can hand it to the receiver. Raise `secret_version` to replace it."}},
		},
		Identity:  schema.Identity{Attributes: []string{"id"}, ImportIDDescription: "the webhook's ID or slug"},
		Lifecycle: schema.Lifecycle{Update: true, Import: true},
		Attributes: map[string]*schema.Attribute{
			"id": {Type: schema.TypeString, Computed: true, Stable: true, Description: "The webhook's ID."},
			"slug": {Type: schema.TypeString, Optional: true, Computed: true, KeepPrior: &schema.KeepPrior{},
				Validators: &schema.Validators{Pattern: `^[a-z0-9][a-z0-9_-]{0,62}$`}, Description: "A unique short name; unset: made from the name when created."},
			"name":    {Type: schema.TypeString, Required: true, Validators: &schema.Validators{MinLength: ptr(int64(1)), MaxLength: ptr(int64(100))}, Description: "A name for people."},
			"url":     {Type: schema.TypeString, Required: true, Validators: &schema.Validators{MaxLength: ptr(int64(2000))}, Description: "The http(s) address deliveries are posted to."},
			"enabled": {Type: schema.TypeBool, Optional: true, Computed: true, Default: true, Description: "A disabled webhook receives nothing."},
			"calendars": {Type: schema.TypeSet, Element: &schema.TypeSpec{Type: schema.TypeString}, Optional: true,
				Description: "Aliases or IDs of the calendars whose events are delivered; unset: every calendar that publishes."},
			"event_types": {Type: schema.TypeSet, Element: &schema.TypeSpec{Type: schema.TypeString}, Optional: true,
				Description: "Event names or patterns, such as event.* or proposal.applied; unset: all."},
			"privacy": {Type: schema.TypeString, Optional: true, Computed: true, Default: catalog.PrivacyBasic,
				Validators:  &schema.Validators{OneOf: []string{catalog.PrivacyBusy, catalog.PrivacyBasic, catalog.PrivacyFull}},
				Description: "The most a delivery reveals: busy, basic or full. The calendar's own level still applies."},
			"timeout_s":      {Type: schema.TypeInt64, Optional: true, Computed: true, Default: int64(10), Validators: &schema.Validators{Min: ptr(int64(1)), Max: ptr(int64(60))}, Description: "Seconds to wait for the endpoint."},
			"max_attempts":   {Type: schema.TypeInt64, Optional: true, Computed: true, Default: int64(8), Validators: &schema.Validators{Min: ptr(int64(1)), Max: ptr(int64(20))}, Description: "Attempts before a delivery is given up."},
			"secret":         {Type: schema.TypeString, Computed: true, Sensitive: true, KeepPrior: rotated, Description: "The signing secret. Null after an import."},
			"secret_version": {Type: schema.TypeInt64, Optional: true, Description: "Raise it to replace the secret."},
			"secret_hint":    {Type: schema.TypeString, Computed: true, KeepPrior: rotated, Description: "The secret's last characters."},
		},
	}
}

type webhookState struct {
	ID            string   `json:"id"`
	Slug          *string  `json:"slug"`
	Name          string   `json:"name"`
	URL           string   `json:"url"`
	Enabled       bool     `json:"enabled"`
	Calendars     []string `json:"calendars"`
	EventTypes    []string `json:"event_types"`
	Privacy       string   `json:"privacy"`
	TimeoutS      int64    `json:"timeout_s"`
	MaxAttempts   int64    `json:"max_attempts"`
	Secret        *string  `json:"secret"`
	SecretVersion *int64   `json:"secret_version"`
	SecretHint    string   `json:"secret_hint"`
}

func webhookOf(w publish.Webhook, prior webhookState, secret *string, cals map[string]catalog.Calendar) webhookState {
	s := webhookState{ID: w.ID, Slug: ptr(w.Slug), Name: w.Name, URL: w.URL, Enabled: w.Enabled,
		EventTypes: optionalList(w.EventTypes, prior.EventTypes), Privacy: w.Privacy, TimeoutS: int64(w.TimeoutS), MaxAttempts: int64(w.MaxAttempts),
		Secret: secret, SecretVersion: prior.SecretVersion, SecretHint: w.SecretHint}
	if len(w.Calendars) > 0 || prior.Calendars != nil {
		s.Calendars = []string{}
		for _, id := range w.Calendars {
			s.Calendars = append(s.Calendars, calendarRef(id, cals, prior.Calendars))
		}
	}
	return s
}

func webhookInput(c webhookState, cals map[string]catalog.Calendar) (publish.WebhookInput, error) {
	if strings.TrimSpace(c.Name) != c.Name {
		return publish.WebhookInput{}, link.InvalidArgument("/name", "name starts or ends with spaces", "Chronicle would store it without them.")
	}
	in := publish.WebhookInput{Name: c.Name, Slug: deref(c.Slug), URL: c.URL, Enabled: c.Enabled, Calendars: []string{},
		EventTypes: c.EventTypes, Privacy: c.Privacy, TimeoutS: int(c.TimeoutS), MaxAttempts: int(c.MaxAttempts)}
	named := map[string]string{}
	for _, ref := range c.Calendars {
		cal, ok := resolveCalendar(cals, ref)
		if !ok {
			return in, link.InvalidArgument("/calendars", "no calendar "+ref, "Name calendars by their alias or ID.")
		}
		if other, dup := named[cal.ID]; dup {
			return in, link.InvalidArgument("/calendars", ref+" and "+other+" are the same calendar", "")
		}
		named[cal.ID] = ref
		in.Calendars = append(in.Calendars, cal.ID)
	}
	return in, nil
}

type webhookHandler struct{ *handlers }

func (h *webhookHandler) Create(ctx context.Context, req *link.CreateRequest) (*link.CreateResponse, error) {
	ctx, err := h.allow(ctx, identity.PublishingManage)
	if err != nil {
		return nil, err
	}
	var cfg webhookState
	if err := req.Planned.Decode(&cfg); err != nil {
		return nil, err
	}
	cals, err := h.calendarIndex(ctx)
	if err != nil {
		return nil, h.fail(ctx, "list calendars", err, nil)
	}
	in, err := webhookInput(cfg, cals)
	if err != nil {
		return nil, err
	}
	w, secret, err := h.s.Webhooks.Create(ctx, in)
	if err != nil {
		return nil, h.fail(ctx, "create a webhook", err, webhookSchema().Attributes)
	}
	return &link.CreateResponse{State: webhookOf(w, cfg, str(secret), cals)}, nil
}

func (h *webhookHandler) Read(ctx context.Context, req *link.ReadRequest) (*link.ReadResponse, error) {
	ctx, err := h.allow(ctx, identity.PublishingRead)
	if err != nil {
		return nil, err
	}
	var prior webhookState
	if err := req.Prior.Decode(&prior); err != nil {
		return nil, err
	}
	ref := prior.ID
	if ref == "" {
		ref = deref(prior.Slug)
	}
	w, err := h.s.Webhooks.Get(ctx, ref)
	if err != nil {
		return nil, h.fail(ctx, "read a webhook", err, nil)
	}
	cals, err := h.calendarIndex(ctx)
	if err != nil {
		return nil, h.fail(ctx, "list calendars", err, nil)
	}
	// Who may not manage webhooks keeps the address Terraform holds when it is
	// the stored one, so that a plan shows only a real change.
	if w.URL != prior.URL {
		if w, err = h.toldTo(ctx, w); err != nil {
			return nil, h.fail(ctx, "confirm the caller", err, nil)
		}
	}
	return &link.ReadResponse{State: webhookOf(w, prior, prior.Secret, cals)}, nil
}

func (h *webhookHandler) Update(ctx context.Context, req *link.UpdateRequest) (*link.UpdateResponse, error) {
	ctx, err := h.allow(ctx, identity.PublishingManage)
	if err != nil {
		return nil, err
	}
	var cfg, prior webhookState
	if err := req.Planned.Decode(&cfg); err != nil {
		return nil, err
	}
	if err := req.Prior.Decode(&prior); err != nil {
		return nil, err
	}
	cals, err := h.calendarIndex(ctx)
	if err != nil {
		return nil, h.fail(ctx, "list calendars", err, nil)
	}
	in, err := webhookInput(cfg, cals)
	if err != nil {
		return nil, err
	}
	if in.Slug == "" {
		in.Slug = deref(prior.Slug)
	}
	var w publish.Webhook
	secret := prior.Secret
	if deref64(cfg.SecretVersion) != deref64(prior.SecretVersion) {
		var s string
		w, s, err = h.s.Webhooks.UpdateAndRotate(ctx, prior.ID, in, nil)
		secret = &s
	} else {
		w, err = h.s.Webhooks.Update(ctx, prior.ID, in, nil)
	}
	if err != nil {
		return nil, h.fail(ctx, "change a webhook", err, webhookSchema().Attributes)
	}
	return &link.UpdateResponse{State: webhookOf(w, cfg, secret, cals)}, nil
}

func (h *webhookHandler) Delete(ctx context.Context, req *link.DeleteRequest) error {
	ctx, err := h.allow(ctx, identity.PublishingManage)
	if err != nil {
		return err
	}
	id, _ := req.Prior.String("id")
	return h.fail(ctx, "remove a webhook", h.s.Webhooks.Delete(ctx, id), nil)
}

func (h *webhookHandler) Import(ctx context.Context, req *link.ImportRequest) (*link.ImportResponse, error) {
	ctx, err := h.allow(ctx, identity.PublishingRead)
	if err != nil {
		return nil, err
	}
	w, err := h.s.Webhooks.Get(ctx, req.ID)
	if err != nil {
		return nil, h.fail(ctx, "import a webhook", err, nil)
	}
	cals, err := h.calendarIndex(ctx)
	if err != nil {
		return nil, h.fail(ctx, "list calendars", err, nil)
	}
	if w, err = h.toldTo(ctx, w); err != nil {
		return nil, h.fail(ctx, "confirm the caller", err, nil)
	}
	return &link.ImportResponse{State: webhookOf(w, webhookState{}, nil, cals)}, nil
}

// toldTo is w as the caller may see it: whole for those who may manage
// webhooks, decided like allow, and else without its address.
func (h *webhookHandler) toldTo(ctx context.Context, w publish.Webhook) (publish.Webhook, error) {
	var refusal error
	if h.s.Allow != nil {
		_, refusal = h.s.Allow(ctx, identity.PublishingManage)
	} else if refusal = allow(ctx, identity.PublishingManage); refusal == nil {
		refusal = h.confirm(ctx, identity.Terralink, identity.PublishingManage)
		if refusal != nil && !store.IsRefused(refusal) {
			return w, refusal
		}
	}
	manages := refusal == nil
	if !manages {
		w = w.WithoutAddress()
	}
	return w, nil
}
