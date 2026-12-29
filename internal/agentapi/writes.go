package agentapi

import (
	"cmp"
	"context"
	"net/http"
	"strings"

	"github.com/danielgtaylor/huma/v2"

	"github.com/aurimasniekis/go-x/apperr"
	"github.com/aurimasniekis/go-x/audit"
	"github.com/aurimasniekis/go-x/mcpserver"

	"github.com/aurimasniekis/go-chronicle/internal/agenda"
	"github.com/aurimasniekis/go-chronicle/internal/calendar"
	"github.com/aurimasniekis/go-chronicle/internal/clients"
	"github.com/aurimasniekis/go-chronicle/internal/proposals"
)

// Common are the fields of every change.
type Common struct {
	SendUpdates    string `json:"send_updates,omitempty" enum:"none,all,external" doc:"Who the provider e-mails about the change; default none. No effect on a move: Chronicle asks for nobody to be notified, though a CalDAV server that sends messages itself may still do so"`
	Justification  string `json:"justification,omitempty" maxLength:"2000" doc:"Why: shown to the person who approves"`
	IdempotencyKey string `json:"idempotency_key,omitempty" maxLength:"200" doc:"Send the same key to retry safely: the first result is returned"`
	CorrelationID  string `json:"correlation_id,omitempty" maxLength:"200"`
}

// EventInput is a new event.
type EventInput struct {
	Title        string               `json:"title" minLength:"1" maxLength:"1024"`
	Description  string               `json:"description,omitempty" maxLength:"65536"`
	Location     string               `json:"location,omitempty" maxLength:"2048"`
	Start        calendar.EventTime   `json:"start" doc:"{\"date\":\"2026-03-12\"} for all-day, or {\"date_time\":\"2026-03-12T10:00:00+02:00\",\"time_zone\":\"Europe/Vilnius\"}"`
	End          calendar.EventTime   `json:"end" doc:"Exclusive; for all-day the day after the last day"`
	Attendees    []calendar.Attendee  `json:"attendees,omitempty"`
	Visibility   string               `json:"visibility,omitempty" enum:"default,public,private,confidential"`
	Transparency string               `json:"transparency,omitempty" enum:"opaque,transparent" doc:"transparent: does not block time"`
	Recurrence   []string             `json:"recurrence,omitempty" doc:"RRULE/RDATE/EXDATE lines, such as RRULE:FREQ=WEEKLY;BYDAY=MO"`
	Reminders    *calendar.Reminders  `json:"reminders,omitempty"`
	Conference   *calendar.Conference `json:"conference,omitempty"`
}

// ChangeResult is what became of a change.
type ChangeResult struct {
	Body struct {
		// Outcome says what happened.
		Outcome  string       `json:"outcome" enum:"applied,pending_approval,applying,stale,rejected,expired,withdrawn,failed" doc:"applying: the provider's answer was lost; check get_proposal later"`
		Message  string       `json:"message"`
		Proposal ProposalView `json:"proposal"`
		Event    *EventView   `json:"event,omitempty" doc:"The event as it is now, once applied"`
	}
}

func (a *api) result(ctx context.Context, c clients.Client, p proposals.Proposal) *ChangeResult {
	p = a.Proposals.ForClient(ctx, p)
	out := &ChangeResult{}
	out.Body.Proposal = proposalView(p)
	switch p.Status {
	case proposals.Applied:
		out.Body.Outcome, out.Body.Message = "applied", "The change was applied."
		if p.LastError != "" {
			out.Body.Message = "The change was applied, but " + p.LastError + "."
		}
		if p.ResultEventID != "" && p.Operation != proposals.OpDelete {
			ref := p.ResultEventID
			if p.Scope == calendar.ScopeThisOccurrence && p.Request.Ref != "" {
				ref = p.Request.Ref
			}
			if o, acc, err := a.occurrence(ctx, c, ref); err == nil {
				v := eventView(o, acc, c.ID)
				out.Body.Event = &v
				out.Body.Proposal.EventRef = v.Ref
			}
		}
	case proposals.Pending:
		out.Body.Outcome = "pending_approval"
		out.Body.Message = "The change waits for a person's approval (" + p.DecisionReason + "). Nothing changed yet; follow it with get_proposal."
	case proposals.Approved:
		out.Body.Outcome = "applying"
		out.Body.Message = "The change is approved, but not sent yet: another change of the same event has to finish first. Do not ask again; check get_proposal shortly."
	case proposals.Applying:
		out.Body.Outcome, out.Body.Message = "applying", "The change was sent, but its outcome is not confirmed yet; check get_proposal shortly."
	case proposals.Stale:
		out.Body.Outcome, out.Body.Message = "stale", "The event changed meanwhile; read it again and make a new request. "+p.LastError
	case proposals.Rejected:
		out.Body.Outcome, out.Body.Message = "rejected", strings.TrimSpace("A person rejected the change; nothing changed. "+p.DecisionReason)
	case proposals.Expired:
		out.Body.Outcome, out.Body.Message = "expired", "Nobody decided in time, so the change expired; nothing changed."
	case proposals.Withdrawn:
		out.Body.Outcome, out.Body.Message = "withdrawn", "The proposal was withdrawn; nothing changed."
		if !p.DecidedAt.IsZero() {
			out.Body.Message = "The change was approved but not applied: " + p.LastError + "."
		}
	default:
		out.Body.Outcome, out.Body.Message = "failed", cmp.Or(p.LastError, "The change could not be applied; see get_proposal.")
	}
	return out
}

// submit runs a change for a client.
func (a *api) submit(ctx context.Context, c clients.Client, req proposals.Request, common Common) (*ChangeResult, error) {
	req.SendUpdates = common.SendUpdates
	sub := proposals.Submission{Request: req, Requester: proposals.Actor{Kind: "client", ID: c.ID, Name: c.Name}, ClientID: c.ID, TokenID: c.TokenID(),
		Justification: common.Justification, CorrelationID: common.CorrelationID, IdempotencyKey: strings.TrimSpace(common.IdempotencyKey)}
	acc, err := a.Clients.AccessTo(ctx, c, req.Calendar)
	if err != nil {
		return nil, err
	}
	if !acc.Effective.CanRead() {
		return nil, apperr.New(apperr.CodeNotFound, "calendar %q not found", req.Calendar)
	}
	sub.Access = acc.Effective
	req.Calendar = acc.Calendar.ID
	sub.Request.Calendar = acc.Calendar.ID
	if req.Operation == proposals.OpMove {
		t, err := a.Clients.AccessTo(ctx, c, req.Target)
		if err != nil {
			return nil, err
		}
		if !t.Effective.CanRead() {
			return nil, apperr.New(apperr.CodeNotFound, "calendar %q not found", req.Target)
		}
		sub.TargetAccess = t.Effective
		sub.Request.Target = t.Calendar.ID
	}
	m := audit.MetaFrom(ctx)
	m.Via = "mcp"
	ctx = audit.WithMeta(ctx, m)
	p, err := a.Proposals.Submit(ctx, sub)
	if err != nil {
		return nil, err
	}
	out := a.result(ctx, c, p)
	// A key sent again may answer with a move that an earlier version began
	// with what was asked; nothing is promised of that one.
	if req.Operation == proposals.OpMove && common.SendUpdates != "" && common.SendUpdates != "none" && p.SendUpdates == "none" {
		out.Body.Message = strings.TrimSuffix(out.Body.Message, ".") + ". " + moveNotifiesNobody
	}
	return out, nil
}

// moveNotifiesNobody tells a client that asked to notify guests of a move.
const moveNotifiesNobody = "send_updates has no effect on a move: Chronicle asks for nobody to be notified. " +
	"A CalDAV server that sends messages itself may still do so."

// target resolves the event a change names, which the client must be able
// to read.
func (a *api) target(ctx context.Context, c clients.Client, ref string) (string, error) {
	eventID, _ := agenda.ParseRef(ref)
	if _, _, err := a.occurrence(ctx, c, ref); err != nil {
		if _, _, err2 := a.occurrence(ctx, c, eventID); err2 != nil {
			return "", err
		}
	}
	rec, err := a.Agenda.Event(ctx, eventID)
	if err != nil {
		return "", apperr.New(apperr.CodeNotFound, "event %q not found", ref)
	}
	return rec.CalendarID, nil
}

// targetOrRepeated is target for a change after which the event may be gone,
// as a move or a delete leaves it. For an event that is not found it answers
// with the calendar of the request that the client made with the key, if that
// named the same event and the client may still read every calendar of it.
// Submit then returns what that request made, or refuses another request.
func (a *api) targetOrRepeated(ctx context.Context, c clients.Client, ref, key string) (string, error) {
	cal, notFound := a.target(ctx, c, ref)
	key = strings.TrimSpace(key)
	if key == "" || apperr.CodeOf(notFound) != apperr.CodeNotFound {
		return cal, notFound
	}
	first, used, err := a.Proposals.Repeated(ctx, c.ID, key)
	if err != nil {
		return "", err
	}
	if !used || first.Ref != ref {
		return "", notFound
	}
	calendars := []string{first.Calendar}
	if first.Operation == proposals.OpMove {
		calendars = append(calendars, first.Target)
	}
	for _, id := range calendars {
		acc, err := a.Clients.AccessTo(ctx, c, id)
		if err != nil {
			return "", err
		}
		if !acc.Effective.CanRead() {
			return "", notFound
		}
	}
	return first.Calendar, nil
}

// PatchInput changes fields of an event; leave out what stays.
type PatchInput struct {
	Title        *string             `json:"title,omitempty" maxLength:"1024"`
	Description  *string             `json:"description,omitempty" maxLength:"65536"`
	Location     *string             `json:"location,omitempty" maxLength:"2048"`
	Start        *calendar.EventTime `json:"start,omitempty" doc:"A new start without an end keeps the duration"`
	End          *calendar.EventTime `json:"end,omitempty"`
	Attendees    *[]proposals.Guest  `json:"attendees,omitempty" doc:"The full new guest list. Of a guest who is on the event, what is left out stays"`
	Visibility   *string             `json:"visibility,omitempty" enum:"default,public,private,confidential"`
	Transparency *string             `json:"transparency,omitempty" enum:"opaque,transparent"`
	Recurrence   *[]string           `json:"recurrence,omitempty" doc:"Only with scope entire_series"`
	Reminders    *calendar.Reminders `json:"reminders,omitempty"`
}

func (p PatchInput) patch() *proposals.Patch {
	return &proposals.Patch{Title: p.Title, Description: p.Description, Location: p.Location, Start: p.Start, End: p.End, Attendees: p.Attendees,
		Visibility: p.Visibility, Transparency: p.Transparency, Recurrence: p.Recurrence, Reminders: p.Reminders}
}

const scopeDoc = "For an occurrence of a recurring event: this_occurrence (default), this_and_future or entire_series."

const responseScopeDoc = "For an occurrence of a recurring event: this_occurrence (default) or entire_series. " +
	"A response cannot be given for this and future occurrences."

func (a *api) writes() {
	tags := []string{"Changes"}
	desc := func(s string) string {
		return s + " Depending on the calendar's policy the change applies at once or waits for a person's approval: the outcome says which. " +
			"Use an idempotency_key to retry safely."
	}
	add(a, huma.Operation{OperationID: "create_event", Method: http.MethodPost, Path: "/events", Summary: "Create an event",
		Description: desc("Creates an event in a calendar you may change."), Tags: tags}, mcpserver.ClassWrite,
		func(ctx context.Context, c clients.Client, in *struct {
			Body struct {
				Calendar string     `json:"calendar" doc:"Calendar ID (alias)"`
				Event    EventInput `json:"event"`
				Common
			}
		}) (*ChangeResult, error) {
			e := in.Body.Event
			ev := &calendar.Event{Title: e.Title, Description: e.Description, Location: e.Location, Start: e.Start, End: e.End, Attendees: e.Attendees,
				Visibility: e.Visibility, Transparency: e.Transparency, Recurrence: e.Recurrence, Reminders: e.Reminders, Conference: e.Conference,
				Status: calendar.StatusConfirmed}
			return a.submit(ctx, c, proposals.Request{Operation: proposals.OpCreate, Calendar: in.Body.Calendar, Event: ev}, in.Body.Common)
		})
	add(a, huma.Operation{OperationID: "update_event", Method: http.MethodPatch, Path: "/events/{ref}", Summary: "Change an event",
		Description: desc("Changes the given fields of an event. " + scopeDoc), Tags: tags}, mcpserver.ClassWrite,
		func(ctx context.Context, c clients.Client, in *struct {
			Ref  string `path:"ref"`
			Body struct {
				Changes PatchInput `json:"changes"`
				Scope   string     `json:"scope,omitempty" enum:"this_occurrence,this_and_future,entire_series"`
				Common
			}
		}) (*ChangeResult, error) {
			cal, err := a.target(ctx, c, in.Ref)
			if err != nil {
				return nil, err
			}
			return a.submit(ctx, c, proposals.Request{Operation: proposals.OpUpdate, Calendar: cal, Ref: in.Ref, Scope: in.Body.Scope,
				Patch: in.Body.Changes.patch()}, in.Body.Common)
		})
	add(a, huma.Operation{OperationID: "delete_event", Method: http.MethodPost, Path: "/events/{ref}/delete", Summary: "Delete an event",
		Description: desc("Deletes an event or occurrences of it. " + scopeDoc), Tags: tags}, mcpserver.ClassDestructive,
		func(ctx context.Context, c clients.Client, in *struct {
			Ref  string `path:"ref"`
			Body struct {
				Scope string `json:"scope,omitempty" enum:"this_occurrence,this_and_future,entire_series"`
				Common
			}
		}) (*ChangeResult, error) {
			cal, err := a.targetOrRepeated(ctx, c, in.Ref, in.Body.IdempotencyKey)
			if err != nil {
				return nil, err
			}
			return a.submit(ctx, c, proposals.Request{Operation: proposals.OpDelete, Calendar: cal, Ref: in.Ref, Scope: in.Body.Scope}, in.Body.Common)
		})
	add(a, huma.Operation{OperationID: "move_event", Method: http.MethodPost, Path: "/events/{ref}/move", Summary: "Move an event to another calendar",
		Description: desc("Moves a single (not recurring) event to another calendar. To change its time, use update_event. " +
			"Chronicle asks for nobody to be notified of a move, so send_updates has no effect on it; " +
			"a CalDAV server that sends messages itself may still do so."), Tags: tags},
		mcpserver.ClassWrite,
		func(ctx context.Context, c clients.Client, in *struct {
			Ref  string `path:"ref"`
			Body struct {
				Calendar string `json:"calendar" doc:"Destination calendar ID (alias)"`
				Common
			}
		}) (*ChangeResult, error) {
			cal, err := a.targetOrRepeated(ctx, c, in.Ref, in.Body.IdempotencyKey)
			if err != nil {
				return nil, err
			}
			return a.submit(ctx, c, proposals.Request{Operation: proposals.OpMove, Calendar: cal, Target: in.Body.Calendar, Ref: in.Ref}, in.Body.Common)
		})
	add(a, huma.Operation{OperationID: "respond_to_event", Method: http.MethodPost, Path: "/events/{ref}/respond", Summary: "Answer an invitation",
		Description: desc("Accepts, declines or tentatively accepts an event the calendar's owner is invited to. " + responseScopeDoc), Tags: tags},
		mcpserver.ClassWrite,
		func(ctx context.Context, c clients.Client, in *struct {
			Ref  string `path:"ref"`
			Body struct {
				Response string `json:"response" enum:"accepted,declined,tentative"`
				// The schema keeps this_and_future, which is refused with an
				// explanation.
				Scope string `json:"scope,omitempty" enum:"this_occurrence,this_and_future,entire_series" doc:"this_occurrence or entire_series"`
				Common
			}
		}) (*ChangeResult, error) {
			cal, err := a.target(ctx, c, in.Ref)
			if err != nil {
				return nil, err
			}
			return a.submit(ctx, c, proposals.Request{Operation: proposals.OpRespond, Calendar: cal, Ref: in.Ref, Scope: in.Body.Scope,
				Response: in.Body.Response}, in.Body.Common)
		})
	add(a, huma.Operation{OperationID: "withdraw_proposal", Method: http.MethodPost, Path: "/proposals/{id}/withdraw", Summary: "Withdraw a pending proposal",
		Tags: []string{"Proposals"}}, mcpserver.ClassWrite,
		func(ctx context.Context, c clients.Client, in *struct {
			ID string `path:"id"`
		}) (*proposalOne, error) {
			p, err := a.Proposals.Withdraw(ctx, in.ID, c.ID)
			if err != nil {
				return nil, err
			}
			return &proposalOne{Body: proposalView(a.Proposals.ForClient(ctx, p))}, nil
		})
}
