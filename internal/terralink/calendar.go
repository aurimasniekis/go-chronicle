package terralink

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/aurimasniekis/go-x/apperr"
	"github.com/aurimasniekis/go-x/sqlitedb"

	"github.com/aurimasniekis/terraform-provider-terralink/sdk/link"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/schema"

	"github.com/aurimasniekis/go-chronicle/internal/catalog"
	"github.com/aurimasniekis/go-chronicle/internal/identity"
	"github.com/aurimasniekis/go-chronicle/internal/policy"
	"github.com/aurimasniekis/go-chronicle/internal/store"
)

func levels() []string {
	out := make([]string, 0, len(policy.Levels))
	for _, l := range policy.Levels {
		out = append(out, string(l))
	}
	return out
}

// restrictionsAttribute is the restrictions block of calendars and accounts.
func restrictionsAttribute(description string) *schema.Attribute {
	d := policy.DefaultRestrictions()
	flag := func(def bool, desc string) *schema.Attribute {
		return &schema.Attribute{Type: schema.TypeBool, Optional: true, Computed: true, Default: def, Description: desc}
	}
	return &schema.Attribute{Type: schema.TypeNested, Nesting: schema.NestingSingle, Optional: true, Computed: true, KeepPrior: &schema.KeepPrior{},
		Description: description,
		Attributes: map[string]*schema.Attribute{
			"allow_create":           flag(d.AllowCreate, "Clients may create events."),
			"allow_update":           flag(d.AllowUpdate, "Clients may change events."),
			"allow_delete":           flag(d.AllowDelete, "Clients may delete events."),
			"allow_attendee_changes": flag(d.AllowAttendeeChanges, "Clients may change guest lists."),
			"allow_series_changes":   flag(d.AllowSeriesChanges, "Clients may change more than one occurrence of a series."),
			"allow_invitations":      flag(d.AllowInvitations, "Changes may e-mail attendees."),
			"allow_responses":        flag(d.AllowResponses, "Clients may answer invitations."),
			"allow_move_out":         flag(d.AllowMoveOut, "Clients may move events to another calendar."),
			"own_events_only":        flag(d.OwnEventsOnly, "Clients may change and delete only events they created through Chronicle."),
			"approve_destructive":    flag(d.ApproveDestructive, "Deletes wait for approval even where other changes apply at once."),
			"conflicts": {Type: schema.TypeString, Optional: true, Computed: true, Default: d.Conflicts,
				Validators:  &schema.Validators{OneOf: []string{policy.ConflictsWarn, policy.ConflictsRequireApproval, policy.ConflictsReject}},
				Description: "A change that makes a scheduling conflict: warn, require_approval or reject."},
			"hidden_fields": {Type: schema.TypeSet, Element: &schema.TypeSpec{Type: schema.TypeString}, Optional: true, Computed: true, Default: []any{},
				Description: "Event fields clients never read: description, location, attendees, conference, organizer."},
		},
	}
}

// policyDocs explains each policy level.
//
//nolint:gochecknoglobals // read-only table
var policyDocs = map[string]string{
	"hidden":            "MCP clients do not see the calendar.",
	"availability_only": "Clients see busy time only.",
	"read_only":         "Clients read events.",
	"approval_required": "Clients propose changes, which wait for a person.",
	"auto_approve":      "Clients' changes apply at once.",
}

func calendarSchema() schema.Resource {
	keep := &schema.KeepPrior{}
	return schema.Resource{
		Docs: schema.Docs{
			Summary:  "The configuration of a calendar Chronicle discovered in a connected account: alias, display, sync, MCP policy, restrictions and publishing.",
			Category: "Calendars",
			DescriptionMD: "Calendars come from the accounts connected in the web app; Terraform cannot create or remove one. " +
				"Creating this resource adopts an existing calendar, named by its ID or alias in `calendar`, and applies the " +
				"configuration. Attributes left out keep what the calendar has, except `policy`: unset, the calendar follows its " +
				"account's policy and restrictions (set with `tl_chronicle_account`), as calendars discovered later do. " +
				"Destroying the resource does not remove the calendar: it follows its account's policy again and stops " +
				"publishing. Alias, display name, color, time zone, sync and visibility stay as they are.\n\n" +
				"`timezone_override` sets the calendar's zone; the provider's (`provider_timezone`) is kept apart and never overwrites it. `timezone` is the zone in effect.\n\n" +
				"A change is refused when the calendar changed in Chronicle since Terraform last read it; apply again to see the difference first.",
			Examples: []schema.Example{
				{Title: "Let agents propose changes to the work calendar", HCL: `resource "tl_chronicle_calendar" "work" {
  calendar = "work"
  policy   = "approval_required"
  restrictions = {
    allow_delete  = false
    conflicts     = "require_approval"
    hidden_fields = ["attendees"]
  }
  publishing = {
    enabled         = true
    privacy         = "basic"
    offsets_minutes = [15]
  }
}`},
				{Title: "Show only busy time of a personal calendar", HCL: `resource "tl_chronicle_calendar" "personal" {
  calendar       = "personal"
  alias          = "home"
  color_override = "#7c3aed"
  policy         = "availability_only"
}`},
			},
			Notes: []schema.Note{{Kind: "note", MD: "Accounts (Google OAuth, CalDAV) are connected in the web app, not with Terraform: connecting one needs a person at the provider's consent screen. Use the `tl_chronicle_accounts` and `tl_chronicle_calendars` data sources to look them up."}},
		},
		Identity:  schema.Identity{Attributes: []string{"id"}, ImportIDDescription: "the calendar's ID or alias"},
		Lifecycle: schema.Lifecycle{Update: true, Import: true, DetachOnDelete: true},
		Attributes: map[string]*schema.Attribute{
			"id":               {Type: schema.TypeString, Computed: true, Stable: true, Description: "The calendar's ID."},
			"calendar":         {Type: schema.TypeString, Required: true, ReplaceOnChange: true, Description: "The calendar to manage: its ID or its alias when it is adopted."},
			"account_id":       {Type: schema.TypeString, Computed: true, Stable: true, Description: "The ID of the account the calendar belongs to."},
			"account_provider": {Type: schema.TypeString, Computed: true, Stable: true, Description: "The account's provider: google or caldav."},
			"name":             {Type: schema.TypeString, Computed: true, KeepPrior: &schema.KeepPrior{UnlessChanged: []string{"display_name"}}, Description: "The display name, or the provider's name when none is set."},
			"display_name": {Type: schema.TypeString, Optional: true, Computed: true, KeepPrior: keep, Validators: &schema.Validators{MaxLength: ptr(int64(200))},
				Description: "A name shown instead of the provider's; empty: the provider's. Unset: kept as it is."},
			"alias": {Type: schema.TypeString, Optional: true, Computed: true, KeepPrior: keep, Validators: &schema.Validators{Pattern: `^[a-z0-9][a-z0-9_-]{0,62}$`},
				Description: "The stable short name MCP clients and event subjects use. Unset: kept as it is."},
			"color_override": {Type: schema.TypeString, Optional: true, Computed: true, KeepPrior: keep, Validators: &schema.Validators{Pattern: `^(#[0-9a-fA-F]{6})?$`},
				Description: "#rrggbb, or empty for the provider's color. Unset: kept as it is."},
			"timezone_override": {Type: schema.TypeString, Optional: true, Computed: true, KeepPrior: keep,
				Description: "An IANA zone such as Europe/Vilnius, or empty for the provider's. Unset: kept as it is."},
			"provider_timezone": {Type: schema.TypeString, Computed: true, KeepPrior: keep, Description: "The provider's zone for the calendar."},
			"timezone": {Type: schema.TypeString, Computed: true, KeepPrior: &schema.KeepPrior{UnlessChanged: []string{"timezone_override"}},
				Description: "The zone in effect: the override, else the provider's; empty: Chronicle's general time zone."},
			"sync_enabled": {Type: schema.TypeBool, Optional: true, Computed: true, KeepPrior: keep, Description: "Synchronize the calendar's events. Unset: kept as it is."},
			"visible":      {Type: schema.TypeBool, Optional: true, Computed: true, KeepPrior: keep, Description: "Shown in the web app's calendar views. Unset: kept as it is."},
			"policy": {Type: schema.TypeString, Optional: true, Validators: &schema.Validators{OneOf: levels(), OneOfDocs: policyDocs},
				Description: "The calendar's own policy: the most any MCP client may do on it; a client's grant can only lower it. " +
					"Unset: the calendar follows its account's policy and restrictions (`tl_chronicle_account`)."},
			"effective_policy": {Type: schema.TypeString, Computed: true, KeepPrior: &schema.KeepPrior{UnlessChanged: []string{"policy"}},
				Description: "The policy in effect: `policy`, else the account's."},
			"restrictions": restrictionsAttribute("What changes clients may make beyond the policy, used only with `policy` set; without it the account's apply. " +
				"Unset: kept as they are; set: what it leaves out takes the default."),
			"publishing": {Type: schema.TypeNested, Nesting: schema.NestingSingle, Optional: true, Computed: true, KeepPrior: keep,
				Description: "What the calendar publishes to Pulse and webhooks. Unset: kept as it is; set: what it leaves out takes the default.",
				Attributes: map[string]*schema.Attribute{
					"enabled": {Type: schema.TypeBool, Optional: true, Computed: true, Default: false, Description: "Publish the calendar's events."},
					"privacy": {Type: schema.TypeString, Optional: true, Computed: true, Default: catalog.PrivacyBasic,
						Validators:  &schema.Validators{OneOf: []string{catalog.PrivacyBusy, catalog.PrivacyBasic, catalog.PrivacyFull}},
						Description: "busy (times only), basic (title, times, location, status) or full (everything, attendees included)."},
					"events": {Type: schema.TypeSet, Element: &schema.TypeSpec{Type: schema.TypeString}, Optional: true, Computed: true, Default: []any{},
						Description: "Event actions published: created, updated, deleted, cancelled, rescheduled, upcoming, started, ended. Empty: all."},
					"offsets_minutes": {Type: schema.TypeSet, Element: &schema.TypeSpec{Type: schema.TypeInt64}, Optional: true, Computed: true, Default: []any{},
						Description: "Minutes before the start at which an upcoming event is published, such as [15, 60]; at most 5."},
					"at_start": {Type: schema.TypeBool, Optional: true, Computed: true, Default: false, Description: "Publish when an event starts."},
					"at_end":   {Type: schema.TypeBool, Optional: true, Computed: true, Default: false, Description: "Publish when an event ends."},
				}},
		},
	}
}

type restrictionsBlock struct {
	AllowCreate          bool     `json:"allow_create"`
	AllowUpdate          bool     `json:"allow_update"`
	AllowDelete          bool     `json:"allow_delete"`
	AllowAttendeeChanges bool     `json:"allow_attendee_changes"`
	AllowSeriesChanges   bool     `json:"allow_series_changes"`
	AllowInvitations     bool     `json:"allow_invitations"`
	AllowResponses       bool     `json:"allow_responses"`
	AllowMoveOut         bool     `json:"allow_move_out"`
	OwnEventsOnly        bool     `json:"own_events_only"`
	ApproveDestructive   bool     `json:"approve_destructive"`
	Conflicts            string   `json:"conflicts"`
	HiddenFields         []string `json:"hidden_fields"`
}

func restrictionsOf(r policy.Restrictions) *restrictionsBlock {
	b := restrictionsBlock(r)
	if b.HiddenFields == nil {
		b.HiddenFields = []string{}
	}
	return &b
}

type publishingBlock struct {
	Enabled        bool     `json:"enabled"`
	Privacy        string   `json:"privacy"`
	Events         []string `json:"events"`
	OffsetsMinutes []int64  `json:"offsets_minutes"`
	AtStart        bool     `json:"at_start"`
	AtEnd          bool     `json:"at_end"`
}

func publishingOf(p catalog.Publishing) *publishingBlock {
	b := &publishingBlock{Enabled: p.Enabled, Privacy: p.Privacy, Events: p.Events, OffsetsMinutes: []int64{},
		AtStart: p.Notifications.AtStart, AtEnd: p.Notifications.AtEnd}
	if b.Events == nil {
		b.Events = []string{}
	}
	for _, m := range p.Notifications.OffsetsMinutes {
		b.OffsetsMinutes = append(b.OffsetsMinutes, int64(m))
	}
	return b
}

func (b *publishingBlock) publishing() catalog.Publishing {
	p := catalog.Publishing{Enabled: b.Enabled, Privacy: b.Privacy, Events: b.Events,
		Notifications: catalog.Notifications{OffsetsMinutes: []int{}, AtStart: b.AtStart, AtEnd: b.AtEnd}}
	if p.Events == nil {
		p.Events = []string{}
	}
	for _, m := range b.OffsetsMinutes {
		p.Notifications.OffsetsMinutes = append(p.Notifications.OffsetsMinutes, int(m))
	}
	return p
}

// calendarState is the resource's state; the configurable attributes that
// may be left out are pointers, nil while unknown in a plan.
type calendarState struct {
	ID               string             `json:"id"`
	Calendar         string             `json:"calendar"`
	AccountID        string             `json:"account_id"`
	Provider         string             `json:"account_provider"`
	Name             string             `json:"name"`
	DisplayName      *string            `json:"display_name"`
	Alias            *string            `json:"alias"`
	ColorOverride    *string            `json:"color_override"`
	TimezoneOverride *string            `json:"timezone_override"`
	ProviderTZ       string             `json:"provider_timezone"`
	Timezone         string             `json:"timezone"`
	SyncEnabled      *bool              `json:"sync_enabled"`
	Visible          *bool              `json:"visible"`
	Policy           *string            `json:"policy"`
	EffectivePolicy  string             `json:"effective_policy"`
	Restrictions     *restrictionsBlock `json:"restrictions"`
	Publishing       *publishingBlock   `json:"publishing"`
}

// calendarApplied is the private state: the calendar's version when
// Terraform last saw it, for the version check of the next change.
type calendarApplied struct {
	Version int64 `json:"version"`
}

func readCalendarApplied(raw json.RawMessage) calendarApplied {
	var a calendarApplied
	_ = json.Unmarshal(raw, &a)
	return a
}

// calendarOf describes a calendar; ref is how the configuration names it.
func calendarOf(c catalog.Calendar, ref string) (calendarState, calendarApplied) {
	if ref == "" {
		ref = c.ID
	}
	return calendarState{
		ID: c.ID, Calendar: ref, AccountID: c.AccountID, Provider: c.Provider, Name: c.Name,
		DisplayName: ptr(c.DisplayName), Alias: ptr(c.Alias), ColorOverride: ptr(c.ColorOverride),
		TimezoneOverride: ptr(c.TimezoneOverride), ProviderTZ: c.ProviderTimezone, Timezone: c.Timezone,
		SyncEnabled: ptr(c.SyncEnabled), Visible: ptr(c.Visible), Policy: ownPolicy(c), EffectivePolicy: string(c.Policy),
		Restrictions: restrictionsOf(c.Restrictions), Publishing: publishingOf(c.Publishing),
	}, calendarApplied{Version: c.Version}
}

// ownPolicy is the calendar's own policy, null when it follows its account.
func ownPolicy(c catalog.Calendar) *string {
	if c.PolicySource != catalog.PolicyFromCalendar {
		return nil
	}
	return ptr(string(c.Policy))
}

// calendarUpdate is the calendar's configuration with what cfg sets over it.
func calendarUpdate(cur catalog.Calendar, cfg calendarState) (catalog.CalendarUpdate, error) {
	u := catalog.CalendarUpdate{
		DisplayName: cur.DisplayName, Alias: cur.Alias, ColorOverride: cur.ColorOverride, TimezoneOverride: cur.TimezoneOverride,
		SyncEnabled: cur.SyncEnabled, Visible: cur.Visible, PolicySource: catalog.PolicyFromAccount,
		Restrictions: cur.Restrictions, Publishing: cur.Publishing,
	}
	if cfg.Policy != nil {
		u.PolicySource, u.Policy = catalog.PolicyFromCalendar, policy.Access(*cfg.Policy)
	}
	if cfg.DisplayName != nil {
		if strings.TrimSpace(*cfg.DisplayName) != *cfg.DisplayName {
			return u, link.InvalidArgument("/display_name", "display_name starts or ends with spaces", "Chronicle would store it without them.")
		}
		u.DisplayName = *cfg.DisplayName
	}
	if cfg.Alias != nil {
		u.Alias = *cfg.Alias
	}
	if cfg.ColorOverride != nil {
		u.ColorOverride = *cfg.ColorOverride
	}
	if cfg.TimezoneOverride != nil {
		if strings.TrimSpace(*cfg.TimezoneOverride) != *cfg.TimezoneOverride {
			return u, link.InvalidArgument("/timezone_override", "timezone_override starts or ends with spaces", "Chronicle would store it without them.")
		}
		u.TimezoneOverride = *cfg.TimezoneOverride
	}
	if cfg.SyncEnabled != nil {
		u.SyncEnabled = *cfg.SyncEnabled
	}
	if cfg.Visible != nil {
		u.Visible = *cfg.Visible
	}
	if cfg.Restrictions != nil {
		u.Restrictions = policy.Restrictions(*cfg.Restrictions)
		if u.Restrictions.HiddenFields == nil {
			u.Restrictions.HiddenFields = []string{}
		}
	}
	if cfg.Publishing != nil {
		u.Publishing = cfg.Publishing.publishing()
	}
	return u, nil
}

type calendarHandler struct{ *handlers }

// apply writes the configuration over the calendar ref. version, when not
// zero, is the version Terraform last saw: a calendar changed since then is
// not overwritten.
func (h *calendarHandler) apply(ctx context.Context, ref string, cfg calendarState, version int64) (catalog.Calendar, error) {
	cur, err := h.s.Catalog.Calendar(ctx, ref)
	if err != nil {
		return cur, h.fail(ctx, "read a calendar", err, nil)
	}
	in, err := calendarUpdate(cur, cfg)
	if err != nil {
		return cur, err
	}
	return h.write(ctx, cur, in, version)
}

// write stores in over cur, as the API does, and tells who needs to know.
func (h *calendarHandler) write(ctx context.Context, cur catalog.Calendar, in catalog.CalendarUpdate, version int64) (catalog.Calendar, error) {
	check := func(now catalog.Calendar) error {
		if now.Version != cur.Version || version != 0 && now.Version != version {
			return apperr.New(apperr.CodeConflict, "the calendar %s changed in Chronicle since Terraform read it; refresh and apply again", cur.Alias)
		}
		return nil
	}
	cal, err := h.s.Catalog.UpdateCalendar(ctx, cur.ID, in, check)
	if err != nil {
		return cal, h.fail(ctx, "configure a calendar", err, calendarSchema().Attributes)
	}
	if cur.Policy != cal.Policy {
		h.policyChanged(ctx, catalog.PolicyChange{Calendar: cal, From: cur.Policy})
	}
	if h.s.Hooks.Calendars != nil {
		h.s.Hooks.Calendars()
	}
	return cal, nil
}

func (h *calendarHandler) Create(ctx context.Context, req *link.CreateRequest) (*link.CreateResponse, error) {
	ctx, err := h.allow(ctx, identity.CalendarsManage)
	if err != nil {
		return nil, err
	}
	var cfg calendarState
	if err := req.Planned.Decode(&cfg); err != nil {
		return nil, err
	}
	cal, err := h.apply(ctx, cfg.Calendar, cfg, 0)
	if err != nil {
		if link.IsNotFound(err) {
			return nil, link.InvalidArgument("/calendar", "no calendar "+cfg.Calendar,
				"Calendars come from the accounts connected in Chronicle; the tl_chronicle_calendars data source lists them.")
		}
		return nil, err
	}
	st, priv := calendarOf(cal, cfg.Calendar)
	return &link.CreateResponse{State: st, Private: priv}, nil
}

func (h *calendarHandler) Read(ctx context.Context, req *link.ReadRequest) (*link.ReadResponse, error) {
	ctx, err := h.allow(ctx, identity.CalendarsRead)
	if err != nil {
		return nil, err
	}
	var prior calendarState
	if err := req.Prior.Decode(&prior); err != nil {
		return nil, err
	}
	ref := prior.ID
	if ref == "" {
		ref = prior.Calendar
	}
	cal, err := h.s.Catalog.Calendar(ctx, ref)
	if err != nil {
		return nil, h.fail(ctx, "read a calendar", err, nil)
	}
	st, priv := calendarOf(cal, prior.Calendar)
	return &link.ReadResponse{State: st, Private: priv}, nil
}

func (h *calendarHandler) Update(ctx context.Context, req *link.UpdateRequest) (*link.UpdateResponse, error) {
	ctx, err := h.allow(ctx, identity.CalendarsManage)
	if err != nil {
		return nil, err
	}
	var cfg, prior calendarState
	if err := req.Planned.Decode(&cfg); err != nil {
		return nil, err
	}
	if err := req.Prior.Decode(&prior); err != nil {
		return nil, err
	}
	cal, err := h.apply(ctx, prior.ID, cfg, readCalendarApplied(req.Private).Version)
	if err != nil {
		return nil, err
	}
	st, priv := calendarOf(cal, cfg.Calendar)
	return &link.UpdateResponse{State: st, Private: priv}, nil
}

// policyChanged publishes a calendar's new policy level.
func (h *handlers) policyChanged(ctx context.Context, ch catalog.PolicyChange) {
	if h.s.Publisher == nil {
		return
	}
	cal := ch.Calendar
	// The policy is stored: telling about it is the server's own work.
	if err := h.s.Store.Tx(store.OwnWork(ctx), "calendar.policy-event", func(tx *sqlitedb.Tx) error {
		return h.s.Publisher.CalendarEvent(ctx, tx, "policy_changed", cal, "policy of "+cal.Name+": "+string(ch.From)+" → "+string(cal.Policy),
			map[string]any{"from": ch.From, "to": cal.Policy})
	}); err != nil {
		h.s.Log.WarnContext(ctx, "terralink: publish a policy change", "error", err)
	}
}

// Delete makes the calendar follow its account's policy again and stops
// publishing it; the calendar itself stays.
func (h *calendarHandler) Delete(ctx context.Context, req *link.DeleteRequest) error {
	ctx, err := h.allow(ctx, identity.CalendarsManage)
	if err != nil {
		return err
	}
	id, _ := req.Prior.String("id")
	cur, err := h.s.Catalog.Calendar(ctx, id)
	if err != nil {
		if apperr.CodeOf(err) == apperr.CodeNotFound {
			return nil
		}
		return h.fail(ctx, "read a calendar", err, nil)
	}
	in := catalog.CalendarUpdate{
		DisplayName: cur.DisplayName, Alias: cur.Alias, ColorOverride: cur.ColorOverride, TimezoneOverride: cur.TimezoneOverride,
		SyncEnabled: cur.SyncEnabled, Visible: cur.Visible, PolicySource: catalog.PolicyFromAccount, Restrictions: cur.Restrictions,
		Publishing: catalog.Publishing{Privacy: catalog.PrivacyBasic, Events: []string{}, Notifications: catalog.Notifications{OffsetsMinutes: []int{}}},
	}
	_, err = h.write(ctx, cur, in, 0)
	return err
}

func (h *calendarHandler) Import(ctx context.Context, req *link.ImportRequest) (*link.ImportResponse, error) {
	ctx, err := h.allow(ctx, identity.CalendarsRead)
	if err != nil {
		return nil, err
	}
	cal, err := h.s.Catalog.Calendar(ctx, req.ID)
	if err != nil {
		return nil, h.fail(ctx, "import a calendar", err, nil)
	}
	st, priv := calendarOf(cal, req.ID)
	return &link.ImportResponse{State: st, Private: priv}, nil
}

// calendarRef is how a configuration names a calendar: the form it had
// before (an ID or an alias) while that still names the calendar, else its
// alias, or its ID when it is gone.
func calendarRef(id string, cals map[string]catalog.Calendar, prior []string) string {
	cal, ok := cals[id]
	for _, p := range prior {
		if p == id || ok && p == cal.Alias {
			return p
		}
	}
	if ok && cal.Alias != "" {
		return cal.Alias
	}
	return id
}

// calendarIndex maps every calendar's ID to it.
func (h *handlers) calendarIndex(ctx context.Context) (map[string]catalog.Calendar, error) {
	all, err := h.s.Catalog.Calendars(ctx, catalog.CalendarFilter{})
	if err != nil {
		return nil, err
	}
	out := make(map[string]catalog.Calendar, len(all))
	for _, c := range all {
		out[c.ID] = c
	}
	return out, nil
}

// resolveCalendar finds a calendar by ID or alias in the index.
func resolveCalendar(cals map[string]catalog.Calendar, ref string) (catalog.Calendar, bool) {
	if c, ok := cals[ref]; ok {
		return c, true
	}
	for _, c := range cals {
		if c.Alias == ref {
			return c, true
		}
	}
	return catalog.Calendar{}, false
}

// ---- Data sources -------------------------------------------------------------

func calendarsSchema() schema.DataSource {
	return schema.DataSource{
		Docs: schema.Docs{
			Summary:  "The calendars of the connected accounts.",
			Category: "Calendars",
			Examples: []schema.Example{{Title: "Every calendar of an account", HCL: `data "tl_chronicle_calendars" "work" {
  account = "work-google"
}

output "aliases" {
  value = [for c in data.tl_chronicle_calendars.work.calendars : c.alias]
}`}},
		},
		Attributes: map[string]*schema.Attribute{
			"account": {Type: schema.TypeString, Optional: true, Description: "Only the calendars of this account: its ID or slug."},
			"calendars": {Type: schema.TypeNested, Nesting: schema.NestingList, Computed: true, Description: "The calendars.",
				Attributes: map[string]*schema.Attribute{
					"id":           {Type: schema.TypeString, Computed: true, Description: "The calendar's ID."},
					"alias":        {Type: schema.TypeString, Computed: true, Description: "The calendar's alias."},
					"name":         {Type: schema.TypeString, Computed: true, Description: "The display name, or the provider's name."},
					"account":      {Type: schema.TypeString, Computed: true, Description: "The account's slug."},
					"account_id":   {Type: schema.TypeString, Computed: true, Description: "The account's ID."},
					"provider":     {Type: schema.TypeString, Computed: true, Description: "google or caldav."},
					"policy":       {Type: schema.TypeString, Computed: true, Description: "The calendar's MCP policy."},
					"primary":      {Type: schema.TypeBool, Computed: true, Description: "The account's primary calendar."},
					"sync_enabled": {Type: schema.TypeBool, Computed: true, Description: "The calendar is synchronized."},
					"removed":      {Type: schema.TypeBool, Computed: true, Description: "The provider no longer lists the calendar."},
				}},
		},
	}
}

type calendarItem struct {
	ID          string `json:"id"`
	Alias       string `json:"alias"`
	Name        string `json:"name"`
	Account     string `json:"account"`
	AccountID   string `json:"account_id"`
	Provider    string `json:"provider"`
	Policy      string `json:"policy"`
	Primary     bool   `json:"primary"`
	SyncEnabled bool   `json:"sync_enabled"`
	Removed     bool   `json:"removed"`
}

type calendarsSource struct{ *handlers }

func (h *calendarsSource) Read(ctx context.Context, req *link.DataSourceReadRequest) (*link.DataSourceReadResponse, error) {
	ctx, err := h.allow(ctx, identity.CalendarsRead)
	if err != nil {
		return nil, err
	}
	var cfg struct {
		Account *string `json:"account"`
	}
	if err := req.Config.Decode(&cfg); err != nil {
		return nil, err
	}
	f := catalog.CalendarFilter{}
	if cfg.Account != nil && *cfg.Account != "" {
		a, err := h.s.Catalog.Account(ctx, *cfg.Account)
		if err != nil {
			if apperr.CodeOf(err) == apperr.CodeNotFound {
				return nil, link.InvalidArgument("/account", "no account "+*cfg.Account, "")
			}
			return nil, h.fail(ctx, "read an account", err, nil)
		}
		f.AccountID = a.ID
	}
	list, err := h.s.Catalog.Calendars(ctx, f)
	if err != nil {
		return nil, h.fail(ctx, "list calendars", err, nil)
	}
	items := make([]calendarItem, 0, len(list))
	for _, c := range list {
		items = append(items, calendarItem{ID: c.ID, Alias: c.Alias, Name: c.Name, Account: c.AccountSlug, AccountID: c.AccountID,
			Provider: c.Provider, Policy: string(c.Policy), Primary: c.Primary, SyncEnabled: c.SyncEnabled, Removed: c.Removed})
	}
	return &link.DataSourceReadResponse{State: map[string]any{"account": cfg.Account, "calendars": items}}, nil
}

func accountsSchema() schema.DataSource {
	return schema.DataSource{
		Docs: schema.Docs{
			Summary:       "The calendar accounts connected in Chronicle.",
			Category:      "Calendars",
			DescriptionMD: "Accounts are connected in the web app (Google needs a person at its consent screen); Terraform only reads them.",
			Examples: []schema.Example{{Title: "Every account", HCL: `data "tl_chronicle_accounts" "all" {}

output "accounts" {
  value = { for a in data.tl_chronicle_accounts.all.accounts : a.slug => a.status }
}`}},
		},
		Attributes: map[string]*schema.Attribute{
			"accounts": {Type: schema.TypeNested, Nesting: schema.NestingList, Computed: true, Description: "The accounts.",
				Attributes: map[string]*schema.Attribute{
					"id":            {Type: schema.TypeString, Computed: true, Description: "The account's ID."},
					"slug":          {Type: schema.TypeString, Computed: true, Description: "The account's short name."},
					"name":          {Type: schema.TypeString, Computed: true, Description: "A name for people."},
					"provider":      {Type: schema.TypeString, Computed: true, Description: "google or caldav."},
					"identity":      {Type: schema.TypeString, Computed: true, Description: "The Google address or the CalDAV principal."},
					"email":         {Type: schema.TypeString, Computed: true, Description: "The account's calendar address."},
					"enabled":       {Type: schema.TypeBool, Computed: true, Description: "The account is synchronized."},
					"status":        {Type: schema.TypeString, Computed: true, Description: "pending, ok, error or needs_reauth."},
					"calendars":     {Type: schema.TypeInt64, Computed: true, Description: "How many calendars the account has."},
					"policy":        {Type: schema.TypeString, Computed: true, Description: "The MCP policy of the account's calendars that do not set their own."},
					"google_client": {Type: schema.TypeString, Computed: true, Description: "The Google OAuth client the account was connected through; null for other providers."},
				}},
		},
	}
}

type accountItem struct {
	ID        string `json:"id"`
	Slug      string `json:"slug"`
	Name      string `json:"name"`
	Provider  string `json:"provider"`
	Identity  string `json:"identity"`
	Email     string `json:"email"`
	Enabled   bool   `json:"enabled"`
	Status    string `json:"status"`
	Calendars int64  `json:"calendars"`
	Policy    string `json:"policy"`
	// GoogleClient is null for an account that is not Google's.
	GoogleClient *string `json:"google_client"`
}

type accountsSource struct{ *handlers }

func (h *accountsSource) Read(ctx context.Context, _ *link.DataSourceReadRequest) (*link.DataSourceReadResponse, error) {
	ctx, err := h.allow(ctx, identity.CalendarsRead)
	if err != nil {
		return nil, err
	}
	list, err := h.s.Catalog.Accounts(ctx)
	if err != nil {
		return nil, h.fail(ctx, "list accounts", err, nil)
	}
	items := make([]accountItem, 0, len(list))
	for _, a := range list {
		items = append(items, accountItem{ID: a.ID, Slug: a.Slug, Name: a.Name, Provider: a.Provider, Identity: a.Identity, Email: a.Email,
			Enabled: a.Enabled, Status: a.Status, Calendars: int64(a.Calendars), Policy: string(a.Policy), GoogleClient: str(a.GoogleClient)})
	}
	return &link.DataSourceReadResponse{State: map[string]any{"accounts": items}}, nil
}
