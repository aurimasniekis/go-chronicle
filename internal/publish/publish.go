// Package publish turns what happens in Chronicle into events: calendar
// event changes, upcoming-event notifications, proposal decisions and
// calendar health. Each event is written in the transaction of the change
// that caused it, to the outbox (relayed to Pulse) and to the delivery queue
// of matching webhooks, so none is lost and none is sent for a change that
// rolled back.
//
// What an event reveals follows the calendar's privacy level (busy, basic,
// full) and, for webhooks, the lower of that and the webhook's.
package publish

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log/slog"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/aurimasniekis/go-x/outbox"
	"github.com/aurimasniekis/go-x/sqlitedb"
	"github.com/aurimasniekis/go-x/ulid"

	"github.com/aurimasniekis/go-chronicle/internal/calendar"
	"github.com/aurimasniekis/go-chronicle/internal/catalog"
	"github.com/aurimasniekis/go-chronicle/internal/eventstore"
	"github.com/aurimasniekis/go-chronicle/internal/settings"
	"github.com/aurimasniekis/go-chronicle/internal/store"
)

// Domains of events.
const (
	DomainEvent    = "event"
	DomainProposal = "proposal"
	DomainCalendar = "calendar"
)

// TypeInfo documents one event type.
type TypeInfo struct {
	Type        string `json:"type" doc:"CloudEvents type, such as chronicle.event.created.v1"`
	Name        string `json:"name" doc:"Short name used in webhook filters, such as event.created"`
	Subject     string `json:"subject" doc:"Subject pattern; <prefix> is the configured prefix, <calendar> the calendar alias"`
	Description string `json:"description"`
}

// Types is the catalog of published events.
//
//nolint:gochecknoglobals // read-only catalog
var Types = []TypeInfo{
	{"chronicle.event.created.v1", "event.created", "<prefix>.event.created.<calendar>", "An event appeared in a calendar (synchronized or created through Chronicle)."},
	{"chronicle.event.updated.v1", "event.updated", "<prefix>.event.updated.<calendar>", "An event changed other than its time or status."},
	{"chronicle.event.rescheduled.v1", "event.rescheduled", "<prefix>.event.rescheduled.<calendar>", "An event's start or end changed."},
	{"chronicle.event.cancelled.v1", "event.cancelled", "<prefix>.event.cancelled.<calendar>", "An event or one occurrence was cancelled."},
	{"chronicle.event.deleted.v1", "event.deleted", "<prefix>.event.deleted.<calendar>", "An event was removed from a calendar."},
	{"chronicle.event.upcoming.v1", "event.upcoming", "<prefix>.event.upcoming.<calendar>", "An occurrence starts in the configured number of minutes."},
	{"chronicle.event.started.v1", "event.started", "<prefix>.event.started.<calendar>", "An occurrence started."},
	{"chronicle.event.ended.v1", "event.ended", "<prefix>.event.ended.<calendar>", "An occurrence ended."},
	{"chronicle.proposal.created.v1", "proposal.created", "<prefix>.proposal.created.<calendar>", "A client proposed a change that waits for approval."},
	{"chronicle.proposal.approved.v1", "proposal.approved", "<prefix>.proposal.approved.<calendar>", "A person (or an auto-approve policy) approved a proposal."},
	{"chronicle.proposal.rejected.v1", "proposal.rejected", "<prefix>.proposal.rejected.<calendar>", "A person rejected a proposal."},
	{"chronicle.proposal.applied.v1", "proposal.applied", "<prefix>.proposal.applied.<calendar>", "An approved change reached the provider."},
	{"chronicle.proposal.failed.v1", "proposal.failed", "<prefix>.proposal.failed.<calendar>", "Applying an approved change failed, or a change with an earlier attempt was withdrawn or stopped."},
	{"chronicle.proposal.stale.v1", "proposal.stale", "<prefix>.proposal.stale.<calendar>", "The event changed after the proposal was made; it can no longer be applied."},
	{"chronicle.proposal.expired.v1", "proposal.expired", "<prefix>.proposal.expired.<calendar>", "A proposal was not decided in time."},
	{"chronicle.proposal.withdrawn.v1", "proposal.withdrawn", "<prefix>.proposal.withdrawn.<calendar>", "The client or a person withdrew a proposal, or an approved change was stopped before it was written."},
	{"chronicle.calendar.sync_failed.v1", "calendar.sync_failed", "<prefix>.calendar.sync_failed.<calendar>", "Synchronizing a calendar started failing."},
	{"chronicle.calendar.sync_recovered.v1", "calendar.sync_recovered", "<prefix>.calendar.sync_recovered.<calendar>", "A failing calendar synchronized again."},
	{"chronicle.calendar.policy_changed.v1", "calendar.policy_changed", "<prefix>.calendar.policy_changed.<calendar>", "A calendar's MCP policy changed."},
	{"chronicle.webhook.test.v1", "webhook.test", "", "Sent by the Test button of a webhook; never to Pulse."},
}

// Event is one event to publish.
type Event struct {
	// Domain and Action make the name (event.created).
	Domain, Action string
	Calendar       *catalog.Calendar
	EventID        string
	// Summary is a short line for the publishing screen, without content
	// above busy privacy.
	Summary string
	// Data returns the payload at a privacy level.
	Data func(privacy string) any
	// Privacy caps what the event reveals (calendar health is always full).
	Privacy string
	// Time is when it happened (default: now).
	Time time.Time
}

// Name is domain.action.
func (e Event) Name() string { return e.Domain + "." + e.Action }

// Type is the CloudEvents type.
func (e Event) Type() string { return "chronicle." + e.Name() + ".v1" }

// Envelope is the body of a webhook delivery: the CloudEvents attributes
// Pulse also sets, around the data.
type Envelope struct {
	ID          string    `json:"id"`
	Source      string    `json:"source"`
	Type        string    `json:"type"`
	Subject     string    `json:"subject"`
	Time        time.Time `json:"time"`
	SpecVersion string    `json:"specversion"`
	Data        any       `json:"data"`
}

// Publisher writes events. It implements eventstore.Emitter.
type Publisher struct {
	st    *store.Store
	log   *slog.Logger
	relay *outbox.Relay
	// Webhooks are woken after a commit that queued deliveries.
	wakeWebhooks func()
	// Now is the clock (tests).
	Now func() time.Time
}

// NewPublisher returns a publisher.
func NewPublisher(st *store.Store, log *slog.Logger) *Publisher {
	return &Publisher{st: st, log: log, Now: time.Now}
}

// SetRelay makes enqueued messages publish without waiting for a timer.
func (p *Publisher) SetRelay(r *outbox.Relay) { p.relay = r }

func subjectToken(s string) string {
	s = strings.ToLower(s)
	var b strings.Builder
	for _, r := range s {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '_' || r == '-' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	if b.Len() == 0 {
		return "_"
	}
	return b.String()
}

// Emit writes an event to Pulse's outbox and to matching webhooks.
func (p *Publisher) Emit(ctx context.Context, tx *sqlitedb.Tx, e Event) error {
	ps, err := settings.Get[settings.Pulse](ctx, tx)
	if err != nil {
		return err
	}
	ps = settings.Apply(p.st, ps)
	if e.Time.IsZero() {
		e.Time = p.Now()
	}
	id, err := ulid.NewPrefixed("pev")
	if err != nil {
		return err
	}
	calRef, calID := "_", ""
	if e.Calendar != nil {
		calRef, calID = subjectToken(e.Calendar.Ref()), e.Calendar.ID
	}
	subject := ps.Prefix + "." + e.Domain + "." + subjectToken(e.Action) + "." + calRef
	privacy := e.Privacy
	if privacy == "" {
		privacy = catalog.PrivacyFull
	}
	pulseState := "skipped"
	if ps.Enabled && p.pulseWants(ps, e) {
		data, err := json.Marshal(e.Data(privacy))
		if err != nil {
			return err
		}
		if _, err := outbox.Enqueue(ctx, tx, outbox.Message{ID: id, Subject: subject, Type: e.Type(), Payload: data,
			Headers: map[string]string{"time": e.Time.UTC().Format(time.RFC3339Nano)}}, outbox.WithRelay(p.relay)); err != nil {
			return err
		}
		pulseState = "queued"
	}
	hooks, err := p.matchingWebhooks(ctx, tx, e)
	if err != nil {
		return err
	}
	for _, h := range hooks {
		level := privacy
		if catalog.PrivacyRank(h.Privacy) < catalog.PrivacyRank(level) {
			level = h.Privacy
		}
		body, err := json.Marshal(Envelope{ID: id, Source: "chronicle", Type: e.Type(), Subject: subject, Time: e.Time.UTC(), SpecVersion: "1.0", Data: e.Data(level)})
		if err != nil {
			return err
		}
		did, err := ulid.NewPrefixed("whd")
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO webhook_deliveries (id, webhook_id, event_id, event_type, payload, status, next_attempt_at, created_at)
			VALUES (?, ?, ?, ?, ?, 'pending', ?, ?) ON CONFLICT (webhook_id, event_id) DO NOTHING`,
			did, h.ID, id, e.Name(), body, tx.NowMillis(), tx.NowMillis()); err != nil {
			return err
		}
	}
	if len(hooks) > 0 && p.wakeWebhooks != nil {
		tx.AfterCommit(p.wakeWebhooks)
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO published_events (id, type, subject, calendar_id, event_id, summary, pulse, webhooks, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`, id, e.Type(), subject, calID, e.EventID, e.Summary, pulseState, len(hooks), tx.NowMillis())
	if err != nil {
		return err
	}
	return p.st.Notify(ctx, tx, store.Change{Kind: "published_event", Action: "create", ID: id})
}

func (p *Publisher) pulseWants(ps settings.Pulse, e Event) bool {
	switch e.Domain {
	case DomainEvent:
		return e.Calendar != nil && e.Calendar.Publishing.Publishes(e.Action)
	case DomainProposal:
		return ps.ProposalEvents
	case DomainCalendar:
		return ps.SystemEvents
	}
	return false
}

type hookTarget struct {
	ID, Privacy string
}

func (p *Publisher) matchingWebhooks(ctx context.Context, tx *sqlitedb.Tx, e Event) ([]hookTarget, error) {
	rows, err := tx.QueryContext(ctx, `SELECT id, calendars, event_types, privacy FROM webhooks WHERE enabled = 1`)
	type hook struct {
		id, privacy        string
		calendars, filters []string
	}
	list, err := store.Collect(rows, err, func(r *sql.Rows) (hook, error) {
		var h hook
		var cals, types string
		if err := r.Scan(&h.id, &cals, &types, &h.privacy); err != nil {
			return h, err
		}
		_ = json.Unmarshal([]byte(cals), &h.calendars)
		_ = json.Unmarshal([]byte(types), &h.filters)
		return h, nil
	})
	if err != nil {
		return nil, err
	}
	var out []hookTarget
	for _, h := range list {
		if !MatchesType(h.filters, e.Name()) {
			continue
		}
		if e.Calendar != nil {
			if len(h.calendars) > 0 && !slices.Contains(h.calendars, e.Calendar.ID) {
				continue
			}
			// Without an explicit list, a webhook gets the events of
			// calendars that publish.
			if len(h.calendars) == 0 && e.Domain == DomainEvent && !e.Calendar.Publishing.Publishes(e.Action) {
				continue
			}
		}
		out = append(out, hookTarget{ID: h.id, Privacy: h.privacy})
	}
	return out, nil
}

// MatchesType reports whether a name such as event.created matches filters
// such as event.* (empty: everything but webhook.test).
func MatchesType(filters []string, name string) bool {
	if len(filters) == 0 {
		return name != "webhook.test"
	}
	for _, f := range filters {
		if ok, _ := path.Match(f, name); ok {
			return true
		}
	}
	return false
}

// CalendarRef is a calendar as events show it.
type CalendarRef struct {
	ID    string `json:"id"`
	Alias string `json:"alias"`
	Name  string `json:"name"`
}

func calRef(c *catalog.Calendar) *CalendarRef {
	if c == nil {
		return nil
	}
	return &CalendarRef{ID: c.ID, Alias: c.Alias, Name: c.Name}
}

// EventData is an event as published.
type EventData struct {
	ID           string               `json:"id"`
	UID          string               `json:"uid,omitempty"`
	RecurrenceID string               `json:"recurrence_id,omitempty"`
	Status       string               `json:"status"`
	Start        calendar.EventTime   `json:"start"`
	End          calendar.EventTime   `json:"end"`
	AllDay       bool                 `json:"all_day"`
	Recurring    bool                 `json:"recurring,omitempty"`
	Busy         bool                 `json:"busy"`
	Title        string               `json:"title,omitempty"`
	Location     string               `json:"location,omitempty"`
	Description  string               `json:"description,omitempty"`
	Organizer    *calendar.Person     `json:"organizer,omitempty"`
	Attendees    []calendar.Attendee  `json:"attendees,omitempty"`
	Conference   *calendar.Conference `json:"conference,omitempty"`
	Visibility   string               `json:"visibility,omitempty"`
}

// Shape returns what an event reveals at a privacy level. Events the
// provider marks private never show more than busy.
func Shape(id string, ev *calendar.Event, privacy string) *EventData {
	if ev == nil {
		return nil
	}
	d := &EventData{ID: id, Status: ev.Status, Start: ev.Start, End: ev.End, AllDay: ev.AllDay(), Recurring: ev.IsRecurring(), Busy: ev.Busy()}
	private := ev.Private()
	if privacy == catalog.PrivacyBusy || private {
		return d
	}
	d.UID, d.RecurrenceID, d.Title, d.Location = ev.UID, ev.RecurrenceID, ev.Title, ev.Location
	if privacy == catalog.PrivacyFull {
		d.Description, d.Organizer, d.Attendees, d.Conference, d.Visibility = ev.Description, ev.Organizer, ev.Attendees, ev.Conference, ev.Visibility
	}
	return d
}

// EventChangeData is the payload of event.created and the like.
type EventChangeData struct {
	Calendar *CalendarRef           `json:"calendar"`
	Event    *EventData             `json:"event"`
	Previous *EventData             `json:"previous,omitempty"`
	Changed  []string               `json:"changed,omitempty"`
	Origin   *eventstore.Origin     `json:"origin,omitempty"`
	Changes  []calendar.FieldChange `json:"changes,omitempty"`
}

// EventChanged publishes a change of an event (eventstore.Emitter).
func (p *Publisher) EventChanged(ctx context.Context, tx *sqlitedb.Tx, ch eventstore.Change) error {
	cal := ch.Calendar
	ev := ch.After
	if ev == nil {
		ev = ch.Before
	}
	summary := fmt.Sprintf("%s %s", ch.Kind, ev.Start.String())
	if cal.Publishing.Privacy != catalog.PrivacyBusy && !ev.Private() {
		summary = fmt.Sprintf("%s: %s (%s)", ch.Kind, ev.Title, ev.Start.String())
	}
	var origin *eventstore.Origin
	if ch.Origin != (eventstore.Origin{}) {
		o := ch.Origin
		origin = &o
	}
	return p.Emit(ctx, tx, Event{
		Domain: DomainEvent, Action: ch.Kind, Calendar: &cal, EventID: ch.EventID, Summary: summary, Privacy: cal.Publishing.Privacy,
		Data: func(level string) any {
			d := EventChangeData{Calendar: calRef(&cal), Event: Shape(ch.EventID, ev, level), Origin: origin}
			if ch.After != nil && ch.Before != nil {
				d.Changed = calendar.FieldNames(ch.Fields)
				if level == catalog.PrivacyFull && !ev.Private() && !ch.Before.Private() {
					d.Changes = ch.Fields
				} else {
					d.Previous = Shape(ch.EventID, ch.Before, catalog.PrivacyBusy)
				}
			}
			return d
		},
	})
}

// OccurrenceData is the payload of event.upcoming, started and ended.
type OccurrenceData struct {
	Calendar      *CalendarRef `json:"calendar"`
	Event         *EventData   `json:"event"`
	OffsetMinutes int          `json:"offset_minutes,omitempty"`
	StartsAt      time.Time    `json:"starts_at"`
	EndsAt        time.Time    `json:"ends_at"`
}

// Occurrence publishes an upcoming, started or ended occurrence.
func (p *Publisher) Occurrence(ctx context.Context, tx *sqlitedb.Tx, action string, cal catalog.Calendar, eventID string, ev *calendar.Event,
	start, end time.Time, offset int) error {
	summary := action + " " + start.UTC().Format(time.RFC3339)
	if cal.Publishing.Privacy != catalog.PrivacyBusy && !ev.Private() {
		summary = action + ": " + ev.Title
	}
	return p.Emit(ctx, tx, Event{
		Domain: DomainEvent, Action: action, Calendar: &cal, EventID: eventID, Summary: summary, Privacy: cal.Publishing.Privacy,
		Data: func(level string) any {
			return OccurrenceData{Calendar: calRef(&cal), Event: Shape(eventID, ev, level), OffsetMinutes: offset, StartsAt: start.UTC(), EndsAt: end.UTC()}
		},
	})
}

// ProposalData is the payload of proposal events.
type ProposalData struct {
	Calendar  *CalendarRef `json:"calendar"`
	Proposal  ProposalRef  `json:"proposal"`
	Proposed  *EventData   `json:"proposed,omitempty"`
	Original  *EventData   `json:"original,omitempty"`
	Reason    string       `json:"reason,omitempty"`
	Error     string       `json:"error,omitempty"`
	DecidedBy string       `json:"decided_by,omitempty"`
}

// ProposalRef identifies a proposal.
type ProposalRef struct {
	ID        string   `json:"id"`
	Number    int64    `json:"number"`
	Operation string   `json:"operation"`
	Scope     string   `json:"scope,omitempty"`
	Status    string   `json:"status"`
	ClientID  string   `json:"client_id,omitempty"`
	Client    string   `json:"client,omitempty"`
	Changed   []string `json:"changed,omitempty"`
	URL       string   `json:"url,omitempty"`
}

// Busy names what of a proposal is published as busy time although the event
// given is open, as what it shows is private.
type Busy struct{ Original, Proposed bool }

// Proposal publishes a proposal event.
func (p *Publisher) Proposal(ctx context.Context, tx *sqlitedb.Tx, action string, cal catalog.Calendar, ref ProposalRef,
	original, proposed *calendar.Event, busy Busy, reason, errMsg, decidedBy string) error {
	privacy := cal.Publishing.Privacy
	if !cal.Publishing.Enabled {
		privacy = catalog.PrivacyBusy
	}
	title, of, hidden := "", proposed, busy.Proposed
	if of == nil {
		of, hidden = original, busy.Original
	}
	if of != nil && !of.Private() && !hidden {
		title = of.Title
	}
	summary := fmt.Sprintf("#%d %s %s", ref.Number, ref.Operation, action)
	if privacy != catalog.PrivacyBusy && title != "" {
		summary += ": " + title
	}
	return p.Emit(ctx, tx, Event{
		Domain: DomainProposal, Action: action, Calendar: &cal, Summary: summary, Privacy: privacy,
		Data: func(level string) any {
			shape := func(ev *calendar.Event, busy bool) *EventData {
				if busy {
					return Shape("", ev, catalog.PrivacyBusy)
				}
				return Shape("", ev, level)
			}
			return ProposalData{Calendar: calRef(&cal), Proposal: ref, Proposed: shape(proposed, busy.Proposed), Original: shape(original, busy.Original),
				Reason: reason, Error: errMsg, DecidedBy: decidedBy}
		},
	})
}

// CalendarHealthData is the payload of calendar events.
type CalendarHealthData struct {
	Calendar *CalendarRef   `json:"calendar"`
	Account  string         `json:"account"`
	Details  map[string]any `json:"details,omitempty"`
}

// CalendarEvent publishes a calendar health or configuration event.
func (p *Publisher) CalendarEvent(ctx context.Context, tx *sqlitedb.Tx, action string, cal catalog.Calendar, summary string, details map[string]any) error {
	return p.Emit(ctx, tx, Event{
		Domain: DomainCalendar, Action: action, Calendar: &cal, Summary: summary, Privacy: catalog.PrivacyFull,
		Data: func(string) any {
			return CalendarHealthData{Calendar: calRef(&cal), Account: cal.AccountName, Details: details}
		},
	})
}
