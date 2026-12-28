package proposals

// What a change is refused or warned about can name a part of the event, or say
// that it has one. A client that does not see that part, as the calendar hides
// the field or the event is private, is told only that the change cannot be made.
// Proposals keep the whole reason, which is what people read.

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"strings"

	"github.com/aurimasniekis/go-x/apperr"

	"github.com/aurimasniekis/go-chronicle/internal/agenda"
	"github.com/aurimasniekis/go-chronicle/internal/calendar"
	"github.com/aurimasniekis/go-chronicle/internal/provider"
)

// What a client is told in place of a reason or a warning it may not read.
const (
	cannotBeMade = "this change cannot be made through Chronicle; a person can make it in the calendar app"
	checkByHand  = "a person should check the event in the calendar app"
)

// detail is a message that says something about one field of an event.
type detail struct {
	field string
	text  *regexp.Regexp
	to    string
}

//nolint:gochecknoglobals // read-only table
var details = []detail{
	{calendar.FieldAttendees, regexp.MustCompile(regexp.QuoteMeta(sharedBefore) + `"(?:[^"\\]|\\.)*"` + regexp.QuoteMeta(sharedAfter)), cannotBeMade},
	// With what a provider's answer puts before it.
	{calendar.FieldAttendees, regexp.MustCompile(`(?:the event changed at the provider: )?(?:conflict: )?` + regexp.QuoteMeta(provider.NotInvited)), cannotBeMade},
	{calendar.FieldAttendees, regexp.MustCompile(regexp.QuoteMeta(guestsGone) + `[^;]*`), checkByHand},
	{calendar.FieldConference, regexp.MustCompile(regexp.QuoteMeta(linkStays)), cannotBeMade},
	// The rule of a series is read from the event.
	{calendar.FieldRecurrence, regexp.MustCompile(`(?:recurrence: |calendar: ).*`), cannotBeMade},
}

// unseen is what a client does not see of an event.
type unseen struct {
	private bool
	hidden  []string
}

func (u unseen) nothing() bool { return !u.private && len(u.hidden) == 0 }

func (u unseen) has(field string) bool {
	switch field {
	case calendar.FieldStart, calendar.FieldEnd, calendar.FieldStatus, calendar.FieldTransparency:
		// Also shown of a private event.
		return false
	}
	return u.private || slices.Contains(u.hidden, field)
}

// neutral is msg with what speaks of an unseen field replaced. asked are the
// fields the client gave itself.
func (u unseen) neutral(msg string, asked []string) string {
	for _, d := range details {
		// A rule that the client sent is its own.
		if u.has(d.field) && (d.field != calendar.FieldRecurrence || !slices.Contains(asked, d.field)) {
			msg = d.text.ReplaceAllLiteralString(msg, d.to)
		}
	}
	return msg
}

// unseenBy is what a client does not see of the event that events and the stored
// eventID and ref are about. What cannot be told counts as unseen.
func (s *Service) unseenBy(ctx context.Context, calendarID, eventID, ref string, events ...*calendar.Event) unseen {
	var u unseen
	if cal, err := s.cat.Calendar(ctx, calendarID); err != nil {
		u.private = true
	} else {
		u.hidden = cal.Restrictions.HiddenFields
	}
	u.private = u.private || slices.ContainsFunc(events, (*calendar.Event).Private)
	// The event may have become private since.
	if eventID != "" {
		rec, err := s.agenda.Event(ctx, eventID)
		u.private = u.private || err == nil && rec.Event.Private() || err != nil && apperr.CodeOf(err) != apperr.CodeNotFound
	}
	if _, rid := agenda.ParseRef(ref); rid != "" {
		o, err := s.agenda.Occurrence(ctx, ref)
		u.private = u.private || err == nil && o.Event.Private() || err != nil && apperr.CodeOf(err) != apperr.CodeNotFound
	}
	return u
}

// asked lists the fields that a request gives values for.
func asked(req Request) []string {
	switch {
	case req.Operation == OpRespond:
		return []string{calendar.FieldAttendees}
	case req.Event != nil:
		return calendar.FieldNames(calendar.Diff(nil, req.Event))
	case req.Patch == nil:
		return nil
	}
	p := req.Patch
	var out []string
	for field, given := range map[string]bool{
		calendar.FieldTitle: p.Title != nil, calendar.FieldDescription: p.Description != nil, calendar.FieldLocation: p.Location != nil,
		calendar.FieldStart: p.Start != nil, calendar.FieldEnd: p.End != nil, calendar.FieldAttendees: p.Attendees != nil,
		calendar.FieldVisibility: p.Visibility != nil, calendar.FieldTransparency: p.Transparency != nil,
		calendar.FieldRecurrence: p.Recurrence != nil, calendar.FieldReminders: p.Reminders != nil,
	} {
		if given {
			out = append(out, field)
		}
	}
	return out
}

// changed is the fields a client is told that a change touches: of an unseen
// field only that the client gave it, as whether it differs says what was there.
func (u unseen) changed(changes []calendar.FieldChange, asked []string) []calendar.FieldChange {
	out := []calendar.FieldChange{}
	for _, field := range []string{calendar.FieldTitle, calendar.FieldDescription, calendar.FieldLocation, calendar.FieldStart, calendar.FieldEnd,
		calendar.FieldStatus, calendar.FieldAttendees, calendar.FieldOrganizer, calendar.FieldConference, calendar.FieldRecurrence,
		calendar.FieldReminders, calendar.FieldVisibility, calendar.FieldTransparency} {
		told := slices.ContainsFunc(changes, func(c calendar.FieldChange) bool { return c.Field == field })
		if u.has(field) {
			told = slices.Contains(asked, field)
		}
		if told {
			out = append(out, calendar.FieldChange{Field: field})
		}
	}
	return out
}

// ForClient is p as the client that made it may read it: the title, the fields
// touched, and the error or warning, without what the client does not see of the
// event. Only the names of the changed fields are kept then.
func (s *Service) ForClient(ctx context.Context, p Proposal) Proposal {
	u := s.unseenBy(ctx, p.CalendarID, p.EventID, p.Request.Ref, p.Original, p.Proposed)
	if u.nothing() {
		return p
	}
	given := asked(p.Request)
	p.LastError = u.neutral(p.LastError, given)
	p.Changes = u.changed(p.Changes, given)
	if u.private {
		p.Title = "Busy"
		switch {
		case p.Request.Event != nil:
			p.Title = p.Request.Event.Title
		case p.Request.Patch != nil && p.Request.Patch.Title != nil:
			p.Title = strings.Clone(*p.Request.Patch.Title)
		}
	}
	return p
}

// refusedTo is err, the refusal of a client's request, as the client may read it.
func (s *Service) refusedTo(ctx context.Context, req Request, err error) error {
	var e *apperr.Error
	if !errors.As(err, &e) {
		return err
	}
	eventID, _ := agenda.ParseRef(req.Ref)
	u := s.unseenBy(ctx, req.Calendar, eventID, req.Ref, req.Event)
	if msg := u.neutral(e.Message, asked(req)); msg != e.Message {
		return apperr.New(apperr.CodeInvalid, "%s", msg)
	}
	return err
}

// toldNeutrally reports whether the client of req is told err, the refusal of
// its request, in neutral words.
func (s *Service) toldNeutrally(ctx context.Context, req Request, err error) bool {
	var e, told *apperr.Error
	// invalidTo has put its error in neutral words already.
	return errors.As(err, &e) && errors.As(s.refusedTo(ctx, req, err), &told) && (told != e || e.Message == cannotBeMade)
}

// guestsUnseen reports whether the client of req does not see the guests of the
// event it changes.
func (s *Service) guestsUnseen(ctx context.Context, req Request, pl *plan) bool {
	eventID, _ := agenda.ParseRef(req.Ref)
	return s.unseenBy(ctx, pl.cal.ID, eventID, req.Ref, pl.shown).has(calendar.FieldAttendees)
}

// invalidTo is err, what validateEvent found in the event a client's change
// would make, without what is wrong only in fields that the client neither sees
// nor gave.
func (s *Service) invalidTo(ctx context.Context, req Request, pl *plan, err error) error {
	eventID, _ := agenda.ParseRef(req.Ref)
	u := s.unseenBy(ctx, pl.cal.ID, eventID, req.Ref, pl.shown, pl.after)
	given := asked(req)
	kept := func(field string) bool { return !u.has(field) || slices.Contains(given, field) }
	seen := pl.after.Clone()
	if !kept(calendar.FieldTitle) {
		seen.Title = "Busy"
	}
	if !kept(calendar.FieldDescription) {
		seen.Description = ""
	}
	if !kept(calendar.FieldAttendees) {
		seen.Attendees = nil
	}
	if visible := validateEvent(seen, pl.shown, pl.before); visible != nil {
		return visible
	}
	return apperr.New(apperr.CodeInvalid, "%s", cannotBeMade)
}
