package httpapi

import (
	"context"
	"database/sql"
	"net/http"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/aurimasniekis/go-x/apperr"
	"github.com/aurimasniekis/go-x/humakit"
	"github.com/aurimasniekis/go-x/sqlitedb"

	"github.com/aurimasniekis/go-chronicle/internal/agenda"
	"github.com/aurimasniekis/go-chronicle/internal/calendar"
	"github.com/aurimasniekis/go-chronicle/internal/catalog"
	"github.com/aurimasniekis/go-chronicle/internal/connector"
	"github.com/aurimasniekis/go-chronicle/internal/identity"
	"github.com/aurimasniekis/go-chronicle/internal/publish"
	"github.com/aurimasniekis/go-chronicle/internal/settings"
	"github.com/aurimasniekis/go-chronicle/internal/store"
	"github.com/aurimasniekis/go-chronicle/internal/syncer"
)

// Calendars is what the calendar operations need.
type Calendars struct {
	Store     *store.Store
	Catalog   *catalog.Catalog
	Connector *connector.Connector
	Syncer    *syncer.Syncer
	Agenda    *agenda.Agenda
	Publisher *publish.Publisher
}

type accountUpdateBody struct {
	Name     string `json:"name" minLength:"1" maxLength:"100"`
	Email    string `json:"email" maxLength:"320"`
	Enabled  bool   `json:"enabled"`
	Password string `json:"password,omitempty" writeOnly:"true" maxLength:"1000" doc:"CalDAV only: a new password, checked before it is stored"`
}

type createCalDAVBody struct {
	Body connector.CalDAVInput
}

type googleStartBody struct {
	Client string `json:"client,omitempty" maxLength:"32" doc:"Name of the Google OAuth client to connect with (see list-google-connection-clients); default: default"`
}

type googleStart struct {
	Body struct {
		URL string `json:"url" doc:"Send the browser here"`
	}
}

// AddCalendars declares accounts, calendars and events.
func AddCalendars(ops *Operations, c Calendars) {
	read, manageAcc, manageCal := Can(identity.CalendarsRead), Can(identity.AccountsManage), Can(identity.CalendarsManage)
	tags := []string{"Accounts"}
	Add(ops, huma.Operation{OperationID: "list-accounts", Method: http.MethodGet, Path: "/accounts", Summary: "List connected accounts", Tags: tags}, read,
		func(ctx context.Context, _ *struct{}) (*List[catalog.Account], error) {
			items, err := c.Catalog.Accounts(ctx)
			return listOf(items), err
		})
	Add(ops, huma.Operation{OperationID: "get-account", Method: http.MethodGet, Path: "/accounts/{id}", Summary: "Get an account", Tags: tags}, read,
		func(ctx context.Context, in *ByID) (*Versioned[catalog.Account], error) {
			return versioned(c.Catalog.Account(ctx, in.ID))
		})
	Add(ops, huma.Operation{OperationID: "connect-caldav-account", Method: http.MethodPost, Path: "/accounts/caldav", Summary: "Connect a CalDAV account",
		Description: "Checks the server and credentials by discovery, stores the account and lists its calendars. New calendars are hidden from MCP clients.",
		Tags:        tags, DefaultStatus: http.StatusCreated}, manageAcc,
		func(ctx context.Context, in *createCalDAVBody) (*Versioned[catalog.Account], error) {
			acc, err := c.Connector.ConnectCalDAV(ctx, in.Body)
			if err == nil {
				c.Syncer.Wake()
			}
			return versioned(acc, err)
		})
	Add(ops, huma.Operation{OperationID: "start-google-connection", Method: http.MethodPost, Path: "/accounts/google/start", Summary: "Start connecting a Google account",
		Description: "Returns Google's consent page URL. Google sends the browser back to /api/v1/accounts/google/callback in the same session. " +
			"Signing in to an address already connected through another client moves the account to this one and revokes the old authorization.", Tags: tags}, manageAcc,
		func(ctx context.Context, in *struct {
			Body *googleStartBody
		}) (*googleStart, error) {
			uid, sid := sessionOf(ctx)
			if sid == "" {
				return nil, apperr.New(apperr.CodeForbidden, "connect Google accounts from a browser session")
			}
			client := ""
			if in.Body != nil {
				client = in.Body.Client
			}
			u, err := c.Connector.StartGoogle(ctx, uid, sid, client)
			out := &googleStart{}
			out.Body.URL = u
			return out, err
		})
	addGoogleClientChoices(ops, c.Store)
	Add(ops, huma.Operation{OperationID: "update-account", Method: http.MethodPut, Path: "/accounts/{id}", Summary: "Change an account", Tags: tags}, manageAcc,
		func(ctx context.Context, in *struct {
			ByID
			humakit.IfMatchInput
			Body accountUpdateBody
		}) (*Versioned[catalog.Account], error) {
			up := catalog.AccountUpdate{Name: in.Body.Name, Email: in.Body.Email, Enabled: in.Body.Enabled}
			var acc catalog.Account
			var err error
			if in.Body.Password == "" {
				acc, err = c.Catalog.UpdateAccount(ctx, in.ID, up, matches[catalog.Account](in.IfMatchInput))
			} else {
				acc, err = c.Connector.UpdateCalDAVAccount(ctx, in.ID, up, in.Body.Password, matches[catalog.Account](in.IfMatchInput))
			}
			if err != nil {
				return nil, err
			}
			c.Connector.Invalidate(acc.ID)
			c.Syncer.Wake()
			return versioned(acc, nil)
		})
	Add(ops, huma.Operation{OperationID: "delete-account", Method: http.MethodDelete, Path: "/accounts/{id}", Summary: "Remove an account",
		Description: "Removes its calendars, events and proposals, and revokes a Google authorization.", Tags: tags}, manageAcc,
		func(ctx context.Context, in *ByID) (*struct{}, error) {
			acc, err := c.Catalog.Account(ctx, in.ID)
			if err != nil {
				return nil, err
			}
			revoke := c.Connector.GoogleRevoker(ctx, acc)
			if err := c.Catalog.DeleteAccount(ctx, acc.ID); err != nil {
				return nil, err
			}
			c.Connector.Invalidate(acc.ID)
			revoke(ctx)
			return nil, nil
		})
	Add(ops, huma.Operation{OperationID: "test-account", Method: http.MethodPost, Path: "/accounts/{id}/test", Summary: "Check an account's credentials", Tags: tags}, manageAcc,
		func(ctx context.Context, in *ByID) (*struct{}, error) { return nil, c.Connector.Test(ctx, in.ID) })
	Add(ops, huma.Operation{OperationID: "sync-account", Method: http.MethodPost, Path: "/accounts/{id}/sync", Summary: "Synchronize an account's calendars now",
		Tags: tags, DefaultStatus: http.StatusAccepted}, Can(identity.CalendarsManage),
		func(ctx context.Context, in *ByID) (*struct{}, error) {
			acc, err := c.Catalog.Account(ctx, in.ID)
			if err != nil {
				return nil, err
			}
			cals, err := c.Catalog.Calendars(ctx, catalog.CalendarFilter{AccountID: acc.ID, Active: true})
			if err != nil {
				return nil, err
			}
			for _, cal := range cals {
				if err := c.Catalog.RequestSync(ctx, cal.ID); err != nil {
					return nil, err
				}
			}
			c.Syncer.Wake()
			return nil, nil
		})
	Add(ops, huma.Operation{OperationID: "refresh-account", Method: http.MethodPost, Path: "/accounts/{id}/refresh", Summary: "List an account's calendars again", Tags: tags}, manageAcc,
		func(ctx context.Context, in *ByID) (*List[catalog.Calendar], error) {
			acc, err := c.Catalog.Account(ctx, in.ID)
			if err != nil {
				return nil, err
			}
			if err := c.Connector.Refresh(ctx, acc.ID); err != nil {
				return nil, err
			}
			c.Syncer.Wake()
			items, err := c.Catalog.Calendars(ctx, catalog.CalendarFilter{AccountID: acc.ID})
			return listOf(items), err
		})

	tags = []string{"Calendars"}
	Add(ops, huma.Operation{OperationID: "list-calendars", Method: http.MethodGet, Path: "/calendars", Summary: "List calendars", Tags: tags}, read,
		func(ctx context.Context, in *struct {
			Account string `query:"account" doc:"Only this account's"`
		}) (*List[catalog.Calendar], error) {
			items, err := c.Catalog.Calendars(ctx, catalog.CalendarFilter{AccountID: in.Account})
			return listOf(items), err
		})
	Add(ops, huma.Operation{OperationID: "get-calendar", Method: http.MethodGet, Path: "/calendars/{id}", Summary: "Get a calendar", Tags: tags}, read,
		func(ctx context.Context, in *ByID) (*Versioned[catalog.Calendar], error) {
			return versioned(c.Catalog.Calendar(ctx, in.ID))
		})
	Add(ops, huma.Operation{OperationID: "update-calendar", Method: http.MethodPut, Path: "/calendars/{id}", Summary: "Configure a calendar",
		Description: "Alias, display, synchronization, MCP policy, restrictions and publishing.", Tags: tags}, manageCal,
		func(ctx context.Context, in *struct {
			ByID
			humakit.IfMatchInput
			Body catalog.CalendarUpdate
		}) (*Versioned[catalog.Calendar], error) {
			before, err := c.Catalog.Calendar(ctx, in.ID)
			if err != nil {
				return nil, err
			}
			cal, err := c.Catalog.UpdateCalendar(ctx, in.ID, in.Body, matches[catalog.Calendar](in.IfMatchInput))
			if err != nil {
				return nil, err
			}
			if before.Policy != cal.Policy {
				c.policyChanged(ctx, catalog.PolicyChange{Calendar: cal, From: before.Policy})
			}
			c.Syncer.Wake()
			return versioned(cal, nil)
		})
	Add(ops, huma.Operation{OperationID: "update-account-policy", Method: http.MethodPut, Path: "/accounts/{id}/policy", Summary: "Set an account's MCP policy",
		Description: "The policy and restrictions of every calendar of the account that does not override them, including calendars found later.",
		Tags:        tags}, manageCal,
		func(ctx context.Context, in *struct {
			ByID
			humakit.IfMatchInput
			Body catalog.AccountPolicy
		}) (*Versioned[catalog.Account], error) {
			acc, changed, err := c.Catalog.UpdateAccountPolicy(ctx, in.ID, in.Body, matches[catalog.Account](in.IfMatchInput))
			if err != nil {
				return nil, err
			}
			for _, ch := range changed {
				c.policyChanged(ctx, ch)
			}
			return versioned(acc, nil)
		})
	Add(ops, huma.Operation{OperationID: "sync-calendar", Method: http.MethodPost, Path: "/calendars/{id}/sync", Summary: "Synchronize a calendar now", Tags: tags,
		DefaultStatus: http.StatusAccepted}, manageCal,
		func(ctx context.Context, in *ByID) (*struct{}, error) {
			cal, err := c.Catalog.Calendar(ctx, in.ID)
			if err != nil {
				return nil, err
			}
			return nil, c.Syncer.Request(ctx, cal.ID)
		})
	Add(ops, huma.Operation{OperationID: "sync-all-calendars", Method: http.MethodPost, Path: "/calendars/sync", Summary: "Synchronize every calendar now", Tags: tags,
		DefaultStatus: http.StatusAccepted}, manageCal,
		func(ctx context.Context, _ *struct{}) (*struct{}, error) {
			cals, err := c.Catalog.Calendars(ctx, catalog.CalendarFilter{Active: true})
			if err != nil {
				return nil, err
			}
			for _, cal := range cals {
				if err := c.Catalog.RequestSync(ctx, cal.ID); err != nil {
					return nil, err
				}
			}
			c.Syncer.Wake()
			return nil, nil
		})

	tags = []string{"Events"}
	Add(ops, huma.Operation{OperationID: "list-occurrences", Method: http.MethodGet, Path: "/occurrences", Summary: "List event occurrences in a range",
		Description: "Occurrences of the synchronized calendars overlapping [from, to), by start. Private events show as busy without `events:private`.", Tags: tags}, read,
		func(ctx context.Context, in *struct {
			From      time.Time `query:"from" required:"true"`
			To        time.Time `query:"to" required:"true"`
			Calendars []string  `query:"calendar" doc:"Calendar IDs; default: every visible synchronized calendar"`
			Q         string    `query:"q" doc:"Text in the title, location or description"`
			Cancelled bool      `query:"cancelled" doc:"Include cancelled occurrences"`
		}) (*List[agenda.Occurrence], error) {
			ids, err := userCalendars(ctx, c.Catalog, in.Calendars)
			if err != nil {
				return nil, err
			}
			private := Can(identity.EventsPrivate).Check(ctx) == nil
			occ, err := c.Agenda.List(ctx, agenda.Query{CalendarIDs: ids, From: in.From, To: in.To, Text: strings.TrimSpace(in.Q),
				NoPrivate: !private, IncludeCancelled: in.Cancelled})
			if err != nil {
				return nil, err
			}
			for i := range occ {
				if !private {
					occ[i].Event = maskPrivate(occ[i].Event)
				}
			}
			return listOf(occ), nil
		})
	Add(ops, huma.Operation{OperationID: "get-occurrence", Method: http.MethodGet, Path: "/occurrences/{ref}", Summary: "Get an occurrence",
		Description: "ref is an event ID, or an event ID, a colon and a recurrence ID.", Tags: tags}, read,
		func(ctx context.Context, in *struct {
			Ref string `path:"ref"`
		}) (*struct{ Body agenda.Occurrence }, error) {
			o, err := c.Agenda.Occurrence(ctx, in.Ref)
			if err != nil {
				return nil, err
			}
			if Can(identity.EventsPrivate).Check(ctx) != nil {
				o.Event = maskPrivate(o.Event)
			}
			return &struct{ Body agenda.Occurrence }{o}, nil
		})
}

// userCalendars returns the requested calendar IDs, or every visible
// active calendar.
func userCalendars(ctx context.Context, cat *catalog.Catalog, want []string) ([]string, error) {
	cals, err := cat.Calendars(ctx, catalog.CalendarFilter{Active: true})
	if err != nil {
		return nil, err
	}
	ids := []string{}
	for _, cal := range cals {
		if len(want) == 0 && cal.Visible {
			ids = append(ids, cal.ID)
			continue
		}
		for _, w := range want {
			if w == cal.ID || w == cal.Alias {
				ids = append(ids, cal.ID)
			}
		}
	}
	return ids, nil
}

// maskPrivate shows a private event as busy time.
func maskPrivate(e calendar.Event) calendar.Event {
	if !e.Private() {
		return e
	}
	return calendar.Event{UID: e.UID, RecurrenceID: e.RecurrenceID, Status: e.Status, Title: "Busy", Start: e.Start, End: e.End,
		Visibility: e.Visibility, Transparency: e.Transparency}
}

// PublishedEvent is a row of the published events log.
type PublishedEvent struct {
	ID         string    `json:"id"`
	Type       string    `json:"type"`
	Subject    string    `json:"subject"`
	CalendarID string    `json:"calendar_id"`
	EventID    string    `json:"event_id"`
	Summary    string    `json:"summary"`
	Pulse      string    `json:"pulse" enum:"queued,skipped"`
	Webhooks   int       `json:"webhooks"`
	CreatedAt  time.Time `json:"created_at"`
}

// Publishing is what the publishing operations need.
type Publishing struct {
	Store    *store.Store
	Pulse    *publish.Pulse
	Webhooks *publish.Webhooks
}

type webhookCreated struct {
	Body struct {
		Webhook publish.Webhook `json:"webhook"`
		Secret  string          `json:"secret" doc:"Signing secret; shown only now"`
	}
}

// managesWebhooks says whether the caller may see whole webhook addresses.
func managesWebhooks(ctx context.Context) bool {
	return Can(identity.PublishingManage).Check(ctx) == nil
}

// AddPublishing declares Pulse status, webhooks and the event log.
func AddPublishing(ops *Operations, p Publishing) {
	read, manage, tags := Can(identity.PublishingRead), Can(identity.PublishingManage), []string{"Publishing"}
	Add(ops, huma.Operation{OperationID: "list-event-types", Method: http.MethodGet, Path: "/publishing/event-types", Summary: "List published event types", Tags: tags}, read,
		func(context.Context, *struct{}) (*List[publish.TypeInfo], error) { return listOf(publish.Types), nil })
	Add(ops, huma.Operation{OperationID: "get-pulse-status", Method: http.MethodGet, Path: "/publishing/pulse", Summary: "Pulse connection and outbox", Tags: tags}, read,
		func(ctx context.Context, _ *struct{}) (*struct{ Body publish.PulseStatus }, error) {
			return &struct{ Body publish.PulseStatus }{p.Pulse.Status(ctx)}, nil
		})
	Add(ops, huma.Operation{OperationID: "test-pulse", Method: http.MethodPost, Path: "/publishing/pulse/test", Summary: "Connect to Pulse with the current settings", Tags: tags}, manage,
		func(ctx context.Context, _ *struct{}) (*struct{ Body publish.PulseStatus }, error) {
			return &struct{ Body publish.PulseStatus }{p.Pulse.Test(ctx)}, nil
		})
	Add(ops, huma.Operation{OperationID: "list-published-events", Method: http.MethodGet, Path: "/publishing/events", Summary: "List recently published events", Tags: tags}, read,
		func(ctx context.Context, in *struct {
			Calendar string `query:"calendar"`
			Limit    int    `query:"limit" minimum:"1" maximum:"500" default:"100"`
		}) (*List[PublishedEvent], error) {
			q := `SELECT id, type, subject, calendar_id, event_id, summary, pulse, webhooks, created_at FROM published_events`
			var args []any
			if in.Calendar != "" {
				q += ` WHERE calendar_id = ?`
				args = append(args, in.Calendar)
			}
			if in.Limit == 0 {
				in.Limit = 100
			}
			rows, err := p.Store.Read().QueryContext(ctx, q+` ORDER BY created_at DESC, id DESC LIMIT ?`, append(args, in.Limit)...)
			items, err := store.Collect(rows, err, func(r *sql.Rows) (PublishedEvent, error) {
				var e PublishedEvent
				var at int64
				err := r.Scan(&e.ID, &e.Type, &e.Subject, &e.CalendarID, &e.EventID, &e.Summary, &e.Pulse, &e.Webhooks, &at)
				e.CreatedAt = sqlitedb.FromMillis(at)
				return e, err
			})
			return listOf(items), err
		})
	tags = []string{"Webhooks"}
	Add(ops, huma.Operation{OperationID: "list-webhooks", Method: http.MethodGet, Path: "/webhooks", Summary: "List webhooks", Tags: tags}, read,
		func(ctx context.Context, _ *struct{}) (*List[publish.Webhook], error) {
			items, err := p.Webhooks.List(ctx)
			if !managesWebhooks(ctx) {
				for i := range items {
					items[i] = items[i].WithoutAddress()
				}
			}
			return listOf(items), err
		})
	Add(ops, huma.Operation{OperationID: "create-webhook", Method: http.MethodPost, Path: "/webhooks", Summary: "Add a webhook", Tags: tags, DefaultStatus: http.StatusCreated}, manage,
		func(ctx context.Context, in *struct{ Body publish.WebhookInput }) (*webhookCreated, error) {
			h, secret, err := p.Webhooks.Create(ctx, in.Body)
			out := &webhookCreated{}
			out.Body.Webhook, out.Body.Secret = h, secret
			return out, err
		})
	Add(ops, huma.Operation{OperationID: "get-webhook", Method: http.MethodGet, Path: "/webhooks/{id}", Summary: "Get a webhook", Tags: tags}, read,
		func(ctx context.Context, in *ByID) (*Versioned[publish.Webhook], error) {
			h, err := p.Webhooks.Get(ctx, in.ID)
			if !managesWebhooks(ctx) {
				h = h.WithoutAddress()
			}
			return versioned(h, err)
		})
	Add(ops, huma.Operation{OperationID: "update-webhook", Method: http.MethodPut, Path: "/webhooks/{id}", Summary: "Change a webhook", Tags: tags}, manage,
		func(ctx context.Context, in *struct {
			ByID
			humakit.IfMatchInput
			Body publish.WebhookInput
		}) (*Versioned[publish.Webhook], error) {
			return versioned(p.Webhooks.Update(ctx, in.ID, in.Body, matches[publish.Webhook](in.IfMatchInput)))
		})
	Add(ops, huma.Operation{OperationID: "delete-webhook", Method: http.MethodDelete, Path: "/webhooks/{id}", Summary: "Remove a webhook", Tags: tags}, manage,
		func(ctx context.Context, in *ByID) (*struct{}, error) { return nil, p.Webhooks.Delete(ctx, in.ID) })
	Add(ops, huma.Operation{OperationID: "rotate-webhook-secret", Method: http.MethodPost, Path: "/webhooks/{id}/rotate-secret", Summary: "Replace a webhook's signing secret", Tags: tags}, manage,
		func(ctx context.Context, in *ByID) (*struct {
			Body struct {
				Secret string `json:"secret"`
			}
		}, error) {
			s, err := p.Webhooks.RotateSecret(ctx, in.ID)
			out := &struct {
				Body struct {
					Secret string `json:"secret"`
				}
			}{}
			out.Body.Secret = s
			return out, err
		})
	Add(ops, huma.Operation{OperationID: "test-webhook", Method: http.MethodPost, Path: "/webhooks/{id}/test", Summary: "Send a test delivery", Tags: tags}, manage,
		func(ctx context.Context, in *ByID) (*struct{ Body publish.Delivery }, error) {
			d, err := p.Webhooks.Test(ctx, in.ID)
			return &struct{ Body publish.Delivery }{d}, err
		})
	Add(ops, huma.Operation{OperationID: "list-webhook-deliveries", Method: http.MethodGet, Path: "/webhooks/{id}/deliveries", Summary: "List a webhook's deliveries", Tags: tags}, read,
		func(ctx context.Context, in *ByID) (*List[publish.Delivery], error) {
			h, err := p.Webhooks.Get(ctx, in.ID)
			if err != nil {
				return nil, err
			}
			items, err := p.Webhooks.Deliveries(ctx, h.ID, 100)
			if !managesWebhooks(ctx) {
				for i := range items {
					items[i] = items[i].WithoutAddress()
				}
			}
			return listOf(items), err
		})
	Add(ops, huma.Operation{OperationID: "redeliver-webhook-delivery", Method: http.MethodPost, Path: "/webhook-deliveries/{id}/redeliver", Summary: "Send a delivery again", Tags: tags}, manage,
		func(ctx context.Context, in *ByID) (*struct{ Body publish.Delivery }, error) {
			d, err := p.Webhooks.Redeliver(ctx, in.ID)
			return &struct{ Body publish.Delivery }{d}, err
		})
}

// addSection declares reading and replacing one settings section; changed
// runs after a successful change.
func addSection[T settings.Section](ops *Operations, st *store.Store, path, summary string, changed func()) {
	read, manage, tags := Can(identity.SettingsRead), Can(identity.SettingsManage), []string{"Settings"}
	if path == "pulse" {
		read, manage = Can(identity.PublishingRead), Can(identity.PublishingManage)
	}
	Add(ops, huma.Operation{OperationID: "get-settings-" + path, Method: http.MethodGet, Path: "/settings/" + path, Summary: "Get " + summary, Tags: tags}, read,
		func(ctx context.Context, _ *struct{}) (*Versioned[T], error) {
			return effective[T](ctx, st)
		})
	Add(ops, huma.Operation{OperationID: "update-settings-" + path, Method: http.MethodPut, Path: "/settings/" + path, Summary: "Change " + summary, Tags: tags}, manage,
		func(ctx context.Context, in *struct {
			humakit.IfMatchInput
			Body T
		}) (*Versioned[T], error) {
			body := in.Body
			if err := settings.Guard(ctx, st, &body); err != nil {
				return nil, err
			}
			if _, err := settings.Put(ctx, st, body, matches[T](in.IfMatchInput)); err != nil {
				return nil, err
			}
			if changed != nil {
				changed()
			}
			return effective[T](ctx, st)
		})
}

// effective is a section as it is in effect, configuration overrides
// included, versioned by the stored section: overrides change with the
// configuration, not with an edit, and a PUT is checked against the stored one.
func effective[T settings.Section](ctx context.Context, st *store.Store) (*Versioned[T], error) {
	out, err := versioned(settings.Get[T](ctx, st.Read()))
	if err != nil {
		return nil, err
	}
	if out.Body, err = settings.Effective[T](ctx, st); err != nil {
		return nil, err
	}
	tag(&out.Body)
	return out, nil
}

// SettingsHooks run after a section changes.
type SettingsHooks struct {
	Providers func()
	Pulse     func()
	Sync      func()
}

// AddSettings declares the settings sections.
func AddSettings(ops *Operations, st *store.Store, h SettingsHooks) {
	addSection[settings.General](ops, st, "general", "general settings", nil)
	addSection[settings.Sync](ops, st, "sync", "synchronization settings", h.Sync)
	addSection[settings.Approvals](ops, st, "approvals", "approval settings", nil)
	addSection[settings.Retention](ops, st, "retention", "retention settings", nil)
	addSection[settings.Pulse](ops, st, "pulse", "the Pulse connection", h.Pulse)
	addSection[settings.Google](ops, st, "google", "the Google OAuth client", h.Providers)
	addGoogleClients(ops, st, h.Providers)
	addSection[settings.CalDAV](ops, st, "caldav", "CalDAV network rules", h.Providers)
	addSection[settings.Webhooks](ops, st, "webhooks", "webhook network rules", nil)
	Add(ops, huma.Operation{OperationID: "get-preferences", Method: http.MethodGet, Path: "/preferences", Summary: "Display preferences",
		Description: "The owner's time zone, formats and working hours, for everyone who may see calendars.", Tags: []string{"Settings"}},
		Can(identity.CalendarsRead),
		func(ctx context.Context, _ *struct{}) (*preferencesOut, error) {
			g, err := settings.Get[settings.General](ctx, st.Read())
			if err != nil {
				return nil, err
			}
			return &preferencesOut{Body: Preferences{ServiceName: g.ServiceName, Timezone: g.Timezone, DateFormat: g.DateFormat,
				TimeFormat: g.TimeFormat, WeekStart: g.WeekStart, DefaultView: g.DefaultView, WorkingDays: g.WorkingDays,
				WorkdayStart: g.WorkdayStart, WorkdayEnd: g.WorkdayEnd}}, nil
		})
}

// Preferences are the display part of the general settings.
type Preferences struct {
	ServiceName  string   `json:"service_name"`
	Timezone     string   `json:"timezone"`
	DateFormat   string   `json:"date_format" enum:"iso,eu,us"`
	TimeFormat   string   `json:"time_format" enum:"24h,12h"`
	WeekStart    string   `json:"week_start" enum:"monday,sunday,saturday"`
	DefaultView  string   `json:"default_view" enum:"week,agenda"`
	WorkingDays  []string `json:"working_days"`
	WorkdayStart string   `json:"workday_start"`
	WorkdayEnd   string   `json:"workday_end"`
}

type preferencesOut struct {
	Body Preferences
}

// policyChanged publishes a calendar's new policy level.
func (c Calendars) policyChanged(ctx context.Context, ch catalog.PolicyChange) {
	cal := ch.Calendar
	// The policy is stored: telling about it is the server's own work.
	_ = c.Store.Tx(store.OwnWork(ctx), "calendar.policy-event", func(tx *sqlitedb.Tx) error {
		return c.Publisher.CalendarEvent(ctx, tx, "policy_changed", cal, "policy of "+cal.Name+": "+string(ch.From)+" → "+string(cal.Policy),
			map[string]any{"from": ch.From, "to": cal.Policy})
	})
}
