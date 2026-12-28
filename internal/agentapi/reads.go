package agentapi

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/aurimasniekis/go-x/apperr"
	"github.com/aurimasniekis/go-x/mcpserver"

	"github.com/aurimasniekis/go-chronicle/internal/agenda"
	"github.com/aurimasniekis/go-chronicle/internal/calendar"
	"github.com/aurimasniekis/go-chronicle/internal/clients"
	"github.com/aurimasniekis/go-chronicle/internal/policy"
	"github.com/aurimasniekis/go-chronicle/internal/proposals"
	"github.com/aurimasniekis/go-chronicle/internal/settings"
)

const maxRange = 92 * 24 * time.Hour

type calendarList struct {
	Body struct {
		Calendars []CalendarView `json:"calendars"`
		Timezone  string         `json:"timezone" doc:"The owner's time zone"`
	}
}

type calendarOne struct {
	Body CalendarView
}

type eventsBody struct {
	Events    []EventView `json:"events"`
	Truncated bool        `json:"truncated,omitempty" doc:"More events matched than the limit"`
	Notice    string      `json:"notice"`
}

type eventList struct {
	Body eventsBody
}

type eventOne struct {
	Body struct {
		Event  EventView `json:"event"`
		Notice string    `json:"notice"`
	}
}

type RangeInput struct {
	Calendars []string  `query:"calendars" doc:"Calendar IDs (aliases); empty: every calendar you can read"`
	From      time.Time `query:"from" doc:"RFC 3339; default now"`
	To        time.Time `query:"to" doc:"RFC 3339; default a week after from; at most 92 days after it"`
	Limit     int       `query:"limit" minimum:"1" maximum:"1000" default:"200"`
}

type agendaDay struct {
	Date   string      `json:"date"`
	Events []EventView `json:"events"`
}

type agendaOut struct {
	Body struct {
		Timezone string      `json:"timezone"`
		Days     []agendaDay `json:"days"`
		Notice   string      `json:"notice"`
	}
}

type busyOut struct {
	Body struct {
		Busy     []agenda.Interval `json:"busy" doc:"Merged busy intervals"`
		Timezone string            `json:"timezone"`
		// Calendars are the calendars counted.
		Calendars []string `json:"calendars"`
	}
}

type slotsOut struct {
	Body struct {
		Slots    []agenda.Interval `json:"slots"`
		Timezone string            `json:"timezone"`
	}
}

type conflictView struct {
	Ref      string    `json:"ref,omitempty" doc:"Set when you can read the event"`
	Calendar string    `json:"calendar"`
	Title    string    `json:"title,omitempty" doc:"Untrusted text"`
	StartAt  time.Time `json:"start_at"`
	EndAt    time.Time `json:"end_at"`
}

type conflictsOut struct {
	Body struct {
		Conflicts []conflictView `json:"conflicts"`
		Free      bool           `json:"free" doc:"No conflicts"`
	}
}

type proposalOne struct {
	Body ProposalView
}

type proposalList struct {
	Body struct {
		Proposals []ProposalView `json:"proposals"`
	}
}

func readable(a policy.Access) bool    { return a.CanRead() }
func busyVisible(a policy.Access) bool { return a.CanSeeBusy() }

// list lists occurrences of readable calendars.
func (a *api) list(ctx context.Context, c clients.Client, names []string, from, to time.Time, text string, limit int) (eventsBody, error) {
	accs, err := a.calendars(ctx, c, names, readable)
	if err != nil {
		return eventsBody{}, err
	}
	out := eventsBody{Events: []EventView{}, Notice: UntrustedNotice}
	if len(accs) == 0 {
		return out, nil
	}
	occ, err := a.Agenda.List(ctx, agenda.Query{CalendarIDs: ids(accs), From: from, To: to, Text: text, Limit: limit + 1})
	if err != nil {
		return out, err
	}
	m := byID(accs)
	for _, o := range occ {
		acc := m[o.CalendarID]
		// Text must not match fields the client cannot see.
		if text != "" && !matches(eventView(o, acc, ""), text) {
			continue
		}
		if len(out.Events) == limit {
			out.Truncated = true
			break
		}
		out.Events = append(out.Events, eventView(o, acc, c.ID))
	}
	return out, nil
}

func matches(v EventView, text string) bool {
	if v.Content == nil {
		return false
	}
	t := strings.ToLower(text)
	return strings.Contains(strings.ToLower(v.Content.Title), t) || strings.Contains(strings.ToLower(v.Content.Description), t) ||
		strings.Contains(strings.ToLower(v.Content.Location), t)
}

func (a *api) reads() {
	tags := []string{"Calendars"}
	add(a, huma.Operation{OperationID: "list_calendars", Method: http.MethodGet, Path: "/calendars", Summary: "List the calendars you can use",
		Description: "With what you may do on each: read events, see only busy time, or propose changes.", Tags: tags}, mcpserver.ClassRead,
		func(ctx context.Context, c clients.Client, _ *struct{}) (*calendarList, error) {
			accs, err := a.calendars(ctx, c, nil, busyVisible)
			if err != nil {
				return nil, err
			}
			_, tz := a.zone(ctx)
			out := &calendarList{}
			out.Body.Timezone = tz
			out.Body.Calendars = []CalendarView{}
			for _, acc := range accs {
				out.Body.Calendars = append(out.Body.Calendars, calendarView(acc, tz))
			}
			return out, nil
		})
	add(a, huma.Operation{OperationID: "get_calendar", Method: http.MethodGet, Path: "/calendars/{calendar}", Summary: "Get one calendar", Tags: tags},
		mcpserver.ClassRead,
		func(ctx context.Context, c clients.Client, in *struct {
			Calendar string `path:"calendar" doc:"Calendar ID (alias)"`
		}) (*calendarOne, error) {
			accs, err := a.calendars(ctx, c, []string{in.Calendar}, busyVisible)
			if err != nil {
				return nil, err
			}
			_, tz := a.zone(ctx)
			return &calendarOne{Body: calendarView(accs[0], tz)}, nil
		})

	tags = []string{"Events"}
	add(a, huma.Operation{OperationID: "list_events", Method: http.MethodGet, Path: "/events", Summary: "List events in a time range",
		Description: "Occurrences of events (recurring events expanded), ordered by start. " + UntrustedNotice, Tags: tags}, mcpserver.ClassRead,
		func(ctx context.Context, c clients.Client, in *RangeInput) (*eventList, error) {
			now := time.Now()
			from, to, err := span(in.From, in.To, now, now.Add(7*24*time.Hour), maxRange)
			if err != nil {
				return nil, err
			}
			body, err := a.list(ctx, c, in.Calendars, from, to, "", in.Limit)
			return &eventList{Body: body}, err
		})
	add(a, huma.Operation{OperationID: "search_events", Method: http.MethodGet, Path: "/events/search", Summary: "Search events by text",
		Description: "Matches title, description and location. The default range is 30 days back to 180 days ahead.", Tags: tags}, mcpserver.ClassRead,
		func(ctx context.Context, c clients.Client, in *struct {
			Q string `query:"q" required:"true" minLength:"2" maxLength:"200"`
			RangeInput
		}) (*eventList, error) {
			now := time.Now()
			from, to, err := span(in.From, in.To, now.AddDate(0, 0, -30), now.AddDate(0, 0, 180), agenda.MaxRange)
			if err != nil {
				return nil, err
			}
			body, err := a.list(ctx, c, in.Calendars, from, to, in.Q, in.Limit)
			return &eventList{Body: body}, err
		})
	add(a, huma.Operation{OperationID: "get_event", Method: http.MethodGet, Path: "/events/{ref}", Summary: "Get an event",
		Description: "By the ref of an occurrence, or the event ID of a whole series. " + UntrustedNotice, Tags: tags}, mcpserver.ClassRead,
		func(ctx context.Context, c clients.Client, in *struct {
			Ref string `path:"ref"`
		}) (*eventOne, error) {
			o, acc, err := a.occurrence(ctx, c, in.Ref)
			if err != nil {
				return nil, err
			}
			out := &eventOne{}
			out.Body.Event, out.Body.Notice = eventView(o, acc, c.ID), UntrustedNotice
			return out, nil
		})
	add(a, huma.Operation{OperationID: "list_occurrences", Method: http.MethodGet, Path: "/events/{ref}/occurrences", Summary: "List the occurrences of a recurring event",
		Tags: tags}, mcpserver.ClassRead,
		func(ctx context.Context, c clients.Client, in *struct {
			Ref   string    `path:"ref" doc:"Event ID or the ref of one of its occurrences"`
			From  time.Time `query:"from"`
			To    time.Time `query:"to"`
			Limit int       `query:"limit" minimum:"1" maximum:"1000" default:"100"`
		}) (*eventList, error) {
			eventID, _ := agenda.ParseRef(in.Ref)
			o, acc, err := a.occurrence(ctx, c, eventID)
			if err != nil {
				return nil, err
			}
			now := time.Now()
			from, to, err := span(in.From, in.To, now, now.AddDate(0, 3, 0), agenda.MaxRange)
			if err != nil {
				return nil, err
			}
			occ, err := a.Agenda.List(ctx, agenda.Query{CalendarIDs: []string{acc.Calendar.ID}, From: from, To: to, IncludeCancelled: true})
			if err != nil {
				return nil, err
			}
			out := &eventList{Body: eventsBody{Events: []EventView{}, Notice: UntrustedNotice}}
			for _, x := range occ {
				if x.EventID != o.EventID {
					continue
				}
				if len(out.Body.Events) == in.Limit {
					out.Body.Truncated = true
					break
				}
				out.Body.Events = append(out.Body.Events, eventView(x, acc, c.ID))
			}
			return out, nil
		})
	add(a, huma.Operation{OperationID: "get_agenda", Method: http.MethodGet, Path: "/agenda", Summary: "Agenda of one or more days",
		Description: "Events grouped by day in the owner's time zone. " + UntrustedNotice, Tags: tags}, mcpserver.ClassRead,
		func(ctx context.Context, c clients.Client, in *struct {
			Date      string   `query:"date" pattern:"^\\d{4}-\\d{2}-\\d{2}$" doc:"YYYY-MM-DD; default today"`
			Days      int      `query:"days" minimum:"1" maximum:"31" default:"1"`
			Calendars []string `query:"calendars"`
		}) (*agendaOut, error) {
			loc, tz := a.zone(ctx)
			day := time.Now().In(loc)
			if in.Date != "" {
				d, err := time.ParseInLocation(calendar.DateLayout, in.Date, loc)
				if err != nil {
					return nil, apperr.New(apperr.CodeInvalid, "date must be YYYY-MM-DD")
				}
				day = d
			}
			start := time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, loc)
			end := start.AddDate(0, 0, in.Days)
			body, err := a.list(ctx, c, in.Calendars, start, end, "", 1000)
			if err != nil {
				return nil, err
			}
			out := &agendaOut{}
			out.Body.Timezone, out.Body.Notice = tz, UntrustedNotice
			for d := start; d.Before(end); d = d.AddDate(0, 0, 1) {
				next := d.AddDate(0, 0, 1)
				ad := agendaDay{Date: d.Format(calendar.DateLayout), Events: []EventView{}}
				for _, e := range body.Events {
					if e.StartAt.Before(next) && (e.EndAt.After(d) || e.EndAt.Equal(e.StartAt) && !e.StartAt.Before(d)) {
						ad.Events = append(ad.Events, e)
					}
				}
				out.Body.Days = append(out.Body.Days, ad)
			}
			return out, nil
		})

	tags = []string{"Availability"}
	add(a, huma.Operation{OperationID: "get_availability", Method: http.MethodGet, Path: "/availability", Summary: "Busy time in a range",
		Description: "Merged busy intervals over the calendars, including availability-only calendars. Never says what the time is used for.",
		Tags:        tags}, mcpserver.ClassRead,
		func(ctx context.Context, c clients.Client, in *RangeInput) (*busyOut, error) {
			now := time.Now()
			from, to, err := span(in.From, in.To, now, now.Add(7*24*time.Hour), maxRange)
			if err != nil {
				return nil, err
			}
			accs, err := a.calendars(ctx, c, in.Calendars, busyVisible)
			if err != nil {
				return nil, err
			}
			extra, err := a.pending(ctx, accs, from, to)
			if err != nil {
				return nil, err
			}
			busy := []agenda.Interval{}
			if len(accs) > 0 {
				if busy, err = a.Agenda.Busy(ctx, ids(accs), from, to, extra); err != nil {
					return nil, err
				}
			}
			_, tz := a.zone(ctx)
			out := &busyOut{}
			out.Body.Busy, out.Body.Timezone = busy, tz
			for _, acc := range accs {
				out.Body.Calendars = append(out.Body.Calendars, acc.Calendar.Alias)
			}
			return out, nil
		})
	add(a, huma.Operation{OperationID: "find_free_slots", Method: http.MethodGet, Path: "/availability/free-slots", Summary: "Find free time for a meeting",
		Description: "Free slots of the given length across the calendars, within working hours unless told otherwise, keeping the configured buffer.",
		Tags:        tags}, mcpserver.ClassRead,
		func(ctx context.Context, c clients.Client, in *struct {
			RangeInput
			DurationMinutes int  `query:"duration_minutes" minimum:"5" maximum:"1440" doc:"Default: the configured meeting length"`
			AnyTime         bool `query:"any_time" doc:"Also outside working hours and days"`
			BufferMinutes   int  `query:"buffer_minutes" minimum:"-1" maximum:"240" default:"-1" doc:"-1: the configured buffer"`
		}) (*slotsOut, error) {
			now := time.Now()
			from, to, err := span(in.From, in.To, now, now.Add(7*24*time.Hour), 31*24*time.Hour)
			if err != nil {
				return nil, err
			}
			g, err := settings.Get[settings.General](ctx, a.Store.Read())
			if err != nil {
				return nil, err
			}
			accs, err := a.calendars(ctx, c, in.Calendars, busyVisible)
			if err != nil {
				return nil, err
			}
			extra, err := a.pending(ctx, accs, from, to)
			if err != nil {
				return nil, err
			}
			dur := in.DurationMinutes
			if dur == 0 {
				dur = g.MeetingMinutes
			}
			buf := in.BufferMinutes
			if buf < 0 {
				buf = g.BufferMinutes
			}
			q := agenda.SlotQuery{CalendarIDs: ids(accs), From: from, To: to, Duration: time.Duration(dur) * time.Minute, Zone: g.Zone(),
				Buffer: time.Duration(buf) * time.Minute, Limit: min(in.Limit, 50), Extra: extra}
			if !in.AnyTime {
				q.WorkStart, q.WorkEnd = g.WorkdayStart, g.WorkdayEnd
				for _, d := range g.WorkingDays {
					if wd, ok := weekdays[d]; ok {
						q.WorkDays = append(q.WorkDays, wd)
					}
				}
			}
			slots, err := a.Agenda.FreeSlots(ctx, q)
			if err != nil {
				return nil, err
			}
			out := &slotsOut{}
			out.Body.Slots, out.Body.Timezone = slots, g.Timezone
			if out.Body.Slots == nil {
				out.Body.Slots = []agenda.Interval{}
			}
			return out, nil
		})
	add(a, huma.Operation{OperationID: "check_conflicts", Method: http.MethodGet, Path: "/availability/conflicts", Summary: "Check a time for conflicts",
		Description: "Busy events overlapping [start, end). Events of calendars you can only see busy time of are listed without details.",
		Tags:        tags}, mcpserver.ClassRead,
		func(ctx context.Context, c clients.Client, in *struct {
			Start     time.Time `query:"start" required:"true"`
			End       time.Time `query:"end" required:"true"`
			Calendars []string  `query:"calendars"`
			Ignore    string    `query:"ignore" doc:"Ref of an event to leave out (the one being moved)"`
		}) (*conflictsOut, error) {
			if !in.End.After(in.Start) || in.End.Sub(in.Start) > 31*24*time.Hour {
				return nil, apperr.New(apperr.CodeInvalid, "end must be after start, within 31 days")
			}
			accs, err := a.calendars(ctx, c, in.Calendars, busyVisible)
			if err != nil {
				return nil, err
			}
			skip := map[string]bool{}
			if in.Ignore != "" {
				id, _ := agenda.ParseRef(in.Ignore)
				skip[in.Ignore], skip[id] = true, true
			}
			occ, err := a.Agenda.Conflicts(ctx, ids(accs), in.Start, in.End, skip)
			if err != nil {
				return nil, err
			}
			m := byID(accs)
			out := &conflictsOut{}
			out.Body.Conflicts = []conflictView{}
			for _, o := range occ {
				acc := m[o.CalendarID]
				v := conflictView{Calendar: acc.Calendar.Alias, StartAt: o.StartAt, EndAt: o.EndAt}
				if acc.Effective.CanRead() {
					ev := eventView(o, acc, c.ID)
					v.Ref, v.Title = ev.Ref, ev.Content.Title
				}
				out.Body.Conflicts = append(out.Body.Conflicts, v)
			}
			out.Body.Free = len(out.Body.Conflicts) == 0
			return out, nil
		})

	tags = []string{"Proposals"}
	add(a, huma.Operation{OperationID: "list_proposals", Method: http.MethodGet, Path: "/proposals", Summary: "List your proposals",
		Description: "Changes you asked for, newest first, with their state: pending ones wait for a person.", Tags: tags}, mcpserver.ClassRead,
		func(ctx context.Context, c clients.Client, in *struct {
			Status []string `query:"status" doc:"pending, applied, rejected, ...; empty: all"`
			Limit  int      `query:"limit" minimum:"1" maximum:"200" default:"50"`
		}) (*proposalList, error) {
			f := proposals.Filter{ClientID: c.ID, Limit: in.Limit}
			for _, s := range in.Status {
				f.Statuses = append(f.Statuses, proposals.Status(s))
			}
			list, err := a.Proposals.List(ctx, f)
			if err != nil {
				return nil, err
			}
			out := &proposalList{}
			out.Body.Proposals = []ProposalView{}
			for _, p := range list {
				out.Body.Proposals = append(out.Body.Proposals, proposalView(a.Proposals.ForClient(ctx, p)))
			}
			return out, nil
		})
	add(a, huma.Operation{OperationID: "get_proposal", Method: http.MethodGet, Path: "/proposals/{id}", Summary: "Get one of your proposals", Tags: tags},
		mcpserver.ClassRead,
		func(ctx context.Context, c clients.Client, in *struct {
			ID string `path:"id" doc:"Proposal ID or number"`
		}) (*proposalOne, error) {
			p, err := a.Proposals.Get(ctx, in.ID)
			if err != nil || p.ClientID != c.ID {
				return nil, proposals.ErrNotFound
			}
			return &proposalOne{Body: proposalView(a.Proposals.ForClient(ctx, p))}, nil
		})
}

var weekdays = map[string]time.Weekday{"sunday": time.Sunday, "monday": time.Monday, "tuesday": time.Tuesday, "wednesday": time.Wednesday,
	"thursday": time.Thursday, "friday": time.Friday, "saturday": time.Saturday}

// pending returns the spans of pending proposals on the calendars, when the
// settings count them as busy.
func (a *api) pending(ctx context.Context, accs []clients.Access, from, to time.Time) ([]agenda.Interval, error) {
	cfg, err := settings.Get[settings.Approvals](ctx, a.Store.Read())
	if err != nil || !cfg.IncludePendingInAvailability || len(accs) == 0 {
		return nil, err
	}
	list, err := a.Proposals.List(ctx, proposals.Filter{Statuses: []proposals.Status{proposals.Pending}, From: from, To: to, Limit: 500})
	if err != nil {
		return nil, err
	}
	cals := ids(accs)
	var out []agenda.Interval
	for _, p := range list {
		cal := p.CalendarID
		if p.Operation == proposals.OpMove {
			cal = p.TargetID
		}
		if p.Operation == proposals.OpDelete || p.Proposed == nil || !p.Proposed.Busy() || p.AllDay || !slices.Contains(cals, cal) {
			continue
		}
		out = append(out, agenda.Interval{Start: p.StartAt, End: p.EndAt})
	}
	return out, nil
}
