package proposals

import (
	"cmp"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/aurimasniekis/go-x/apperr"
	"github.com/aurimasniekis/go-x/sqlitedb"
	"github.com/aurimasniekis/go-x/ulid"

	"github.com/aurimasniekis/go-chronicle/internal/agenda"
	"github.com/aurimasniekis/go-chronicle/internal/calendar"
	"github.com/aurimasniekis/go-chronicle/internal/catalog"
	"github.com/aurimasniekis/go-chronicle/internal/clients"
	"github.com/aurimasniekis/go-chronicle/internal/policy"
	"github.com/aurimasniekis/go-chronicle/internal/provider"
	"github.com/aurimasniekis/go-chronicle/internal/settings"
	"github.com/aurimasniekis/go-chronicle/internal/store"
)

// Patch changes some fields of an event; nil fields stay.
type Patch struct {
	Title        *string               `json:"title,omitempty"`
	Description  *string               `json:"description,omitempty"`
	Location     *string               `json:"location,omitempty"`
	Start        *calendar.EventTime   `json:"start,omitempty"`
	End          *calendar.EventTime   `json:"end,omitempty"`
	Attendees    *[]Guest              `json:"attendees,omitempty"`
	Visibility   *string               `json:"visibility,omitempty"`
	Transparency *string               `json:"transparency,omitempty"`
	Recurrence   *[]string             `json:"recurrence,omitempty"`
	Reminders    *calendar.Reminders   `json:"reminders,omitempty"`
	Conference   **calendar.Conference `json:"-"`
}

// Empty reports whether the patch changes nothing.
func (p *Patch) Empty() bool {
	return p == nil || p.Title == nil && p.Description == nil && p.Location == nil && p.Start == nil && p.End == nil && p.Attendees == nil &&
		p.Visibility == nil && p.Transparency == nil && p.Recurrence == nil && p.Reminders == nil && p.Conference == nil
}

// apply returns ev with the patch applied. A new start without a new end
// keeps the duration.
func (p *Patch) apply(ev *calendar.Event, loc *time.Location) (*calendar.Event, error) {
	out, unlisted, err := p.applyBesides(ev, loc)
	if err := cmp.Or(err, unlisted); err != nil {
		return nil, err
	}
	return out, nil
}

// applyBesides is apply, except that a guest list that cannot be applied does
// not keep the rest of the patch from being: unlisted is why it cannot, and out
// has the guests of ev then. What else is wrong is in err, whatever the list.
func (p *Patch) applyBesides(ev *calendar.Event, loc *time.Location) (out *calendar.Event, unlisted, err error) {
	out = ev.Clone()
	if p == nil {
		return out, nil, nil
	}
	set := func(dst *string, v *string) {
		if v != nil {
			*dst = *v
		}
	}
	set(&out.Title, p.Title)
	set(&out.Description, p.Description)
	set(&out.Location, p.Location)
	set(&out.Visibility, p.Visibility)
	set(&out.Transparency, p.Transparency)
	if p.Recurrence != nil {
		out.Recurrence = slices.Clone(*p.Recurrence)
	}
	if p.Reminders != nil {
		r := *p.Reminders
		out.Reminders = &r
	}
	if p.Conference != nil {
		out.Conference = *p.Conference
	}
	if p.Start != nil {
		if p.End == nil {
			end, err := keepDuration(ev, *p.Start, loc)
			if err != nil {
				return nil, nil, err
			}
			out.End = end
		}
		out.Start = *p.Start
	}
	if p.End != nil {
		out.End = *p.End
	}
	if p.Attendees != nil {
		list, err := guests(ev.Attendees, *p.Attendees)
		if err != nil {
			return out, err, nil
		}
		out.Attendees = list
	}
	return out, nil, nil
}

// Guest is a guest in the new guest list of an update.
type Guest struct {
	Email    string `json:"email"`
	Name     string `json:"name,omitempty"`
	Response string `json:"response,omitempty"`
	// Optional, when left out, stays as it is for a guest who is on the event.
	Optional  *bool `json:"optional,omitempty"`
	Organizer bool  `json:"organizer,omitempty"`
	Self      bool  `json:"self,omitempty"`
	Resource  bool  `json:"resource,omitempty"`
}

// onto is the guest with what a says about them.
func (a Guest) onto(kept calendar.Attendee) calendar.Attendee {
	kept.Name = cmp.Or(a.Name, kept.Name)
	kept.Response = cmp.Or(a.Response, kept.Response)
	if a.Optional != nil {
		kept.Optional = *a.Optional
	}
	return kept
}

func (a Guest) added() calendar.Attendee {
	return calendar.Attendee{Email: a.Email, Name: a.Name, Response: a.Response, Optional: a.Optional != nil && *a.Optional,
		Organizer: a.Organizer, Self: a.Self, Resource: a.Resource}
}

// guests returns list, the full new guest list, as it applies to the guests on
// the event: of one who stays, what the list leaves out stays. Guests who share
// an address cannot be changed one by one, so a list has to leave all of them as
// they are. A new e-mail address listed twice is added once.
func guests(now []calendar.Attendee, list []Guest) ([]calendar.Attendee, error) {
	on := map[string][]calendar.Attendee{}
	for _, n := range now {
		key := strings.ToLower(n.Email)
		on[key] = append(on[key], n)
	}
	listed := map[string][]Guest{}
	for _, a := range list {
		key := strings.ToLower(a.Email)
		listed[key] = append(listed[key], a)
	}
	for _, n := range now {
		key := strings.ToLower(n.Email)
		if len(on[key]) > 1 && !leaves(on[key], listed[key]) {
			return nil, sharedAddress(n.Email)
		}
	}
	out := make([]calendar.Attendee, 0, len(list))
	taken := map[string]int{}
	for _, a := range list {
		key := strings.ToLower(a.Email)
		switch there := on[key]; {
		case len(there) > 1:
			// In the order of the event, which is how they are compared.
			out = append(out, there[taken[key]])
			taken[key]++
		case len(there) == 1 && taken[key] == 0:
			out = append(out, a.onto(there[0]))
			taken[key]++
		default:
			same := func(n calendar.Attendee) bool { return strings.EqualFold(n.Email, a.Email) }
			if !strings.Contains(a.Email, "@") || !slices.ContainsFunc(out, same) {
				out = append(out, a.added())
			}
		}
	}
	return out, nil
}

// sharedIn is an address that several guests of ev share, else "".
func sharedIn(ev *calendar.Event) string {
	seen := map[string]bool{}
	for _, a := range ev.Attendees {
		key := strings.ToLower(a.Email)
		if seen[key] {
			return a.Email
		}
		seen[key] = true
	}
	return ""
}

// leaves tells whether entries list each of the guests once and say nothing that
// differs from what they are.
func leaves(there []calendar.Attendee, entries []Guest) bool {
	if len(there) != len(entries) {
		return false
	}
	// entry is the entry matched with each guest, plus one. An entry can fit
	// several guests, so an earlier match moves when that makes room.
	entry := make([]int, len(there))
	var match func(i int, seen []bool) bool
	match = func(i int, seen []bool) bool {
		for j, n := range there {
			if seen[j] || entries[i].onto(n) != n {
				continue
			}
			seen[j] = true
			if entry[j] == 0 || match(entry[j]-1, seen) {
				entry[j] = i + 1
				return true
			}
		}
		return false
	}
	for i := range entries {
		if !match(i, make([]bool, len(there))) {
			return false
		}
	}
	return true
}

// The text of sharedAddress, around the address.
const (
	sharedBefore = "attendees: several guests share the address "
	sharedAfter  = ", and they cannot be changed here: list each of them as they are, with their names, or change the guest list in the calendar app"
)

func sharedAddress(email string) error {
	return fmt.Errorf("%s%q%s", sharedBefore, email, sharedAfter)
}

func keepDuration(ev *calendar.Event, start calendar.EventTime, loc *time.Location) (calendar.EventTime, error) {
	if start.IsDate() {
		days := 1
		if ev.Start.IsDate() && ev.End.IsDate() {
			a, _ := time.Parse(calendar.DateLayout, ev.Start.Date)
			b, _ := time.Parse(calendar.DateLayout, ev.End.Date)
			days = max(1, int(b.Sub(a).Hours()/24))
		}
		d, err := calendar.AddDays(start.Date, days)
		return calendar.DateOf(d), err
	}
	at, err := start.Instant(loc)
	if err != nil {
		return calendar.EventTime{}, err
	}
	dur := ev.Duration(loc)
	if ev.AllDay() || dur <= 0 {
		dur = time.Hour
	}
	return calendar.At(at.Add(dur), start.TimeZone), nil
}

// Submission is a change asked for by a client or a person.
type Submission struct {
	Request   Request
	Requester Actor
	// ClientID and TokenID, the token of the request, are set for MCP clients.
	ClientID, TokenID string
	// Access is the requester's effective access to the calendar (and
	// TargetAccess to the destination of a move). People use the policy
	// they configured: auto-approve, unless the reviewer asks otherwise. A
	// client's access is read again when the proposal is stored.
	Access, TargetAccess policy.Access
	Justification        string
	CorrelationID        string
	IdempotencyKey       string
}

// plan is a change worked out against the stored state.
type plan struct {
	cal, target catalog.Calendar
	// rec is the stored event changed (a single event or a series master).
	rec *agenda.EventRecord
	// owner is the MCP client that created rec.
	owner string
	// object is the provider object of rec.
	object *provider.Object
	// before is the provider's Mutation.Before; shown is what the person
	// reviewing sees as the original (the occurrence for an occurrence).
	before, shown *calendar.Event
	after         *calendar.Event
	recurrenceID  string
	scope         string
	series        bool
	// occurrence: object is the occurrence changed, not its series.
	occurrence bool
	// private is set when the client sees something that the change is about
	// only as busy time.
	private bool
	// shared is an address that several of the guests a new list applies to
	// have, else "".
	shared string
	// split is set for a change of this and future occurrences, ended when its
	// old series has ended already.
	split      *split
	ended      *provider.Object
	start, end time.Time
}

// private reports whether an event that pl is about or writes is private: the
// event, its series, and for a change of a series each occurrence of it that was
// changed on its own.
func (s *Service) private(ctx context.Context, pl *plan) (bool, error) {
	switch {
	case pl.private || pl.before.Private() || pl.shown.Private() || pl.after.Private():
		return true, nil
	case pl.rec == nil:
		return false, nil
	case pl.rec.Event.Private():
		return true, nil
	case pl.rec.RecurrenceID != "":
		return s.agenda.SeriesPrivate(ctx, *pl.rec)
	case pl.series:
		return s.agenda.ChangedPrivate(ctx, *pl.rec)
	}
	return false, nil
}

// unveils reports whether the event after the change is open while what it is
// made from is private: the event changed or, for this and future occurrences,
// its series.
func (pl *plan) unveils() bool {
	return !pl.after.Private() && (pl.before.Private() || pl.shown.Private())
}

// loc is the zone of a calendar: its own, else Chronicle's.
func (s *Service) loc(cal catalog.Calendar) *time.Location {
	def := time.UTC
	if g, err := settings.Get[settings.General](context.Background(), s.st.Read()); err == nil {
		def = g.Zone()
	}
	return cal.Location(def)
}

// plan works out a request against what is stored now. Where the event keeps
// the change from being made, the plan may come with the error, holding the
// change as far as it can be made, for the policy to be asked about it.
func (s *Service) plan(ctx context.Context, req Request, proposed *calendar.Event) (*plan, error) {
	cal, err := s.cat.Calendar(ctx, req.Calendar)
	if err != nil {
		return nil, err
	}
	pl := &plan{cal: cal}
	if req.Operation == OpMove {
		if pl.target, err = s.cat.Calendar(ctx, req.Target); err != nil {
			return nil, err
		}
		if pl.target.ID == cal.ID {
			return nil, apperr.New(apperr.CodeInvalid, "the event is already in that calendar")
		}
	}
	loc := s.loc(cal)
	if req.Operation == OpCreate {
		if req.Event == nil {
			return nil, apperr.New(apperr.CodeInvalid, "the event to create is missing")
		}
		pl.after = req.Event.Clone()
		if proposed != nil {
			pl.after = proposed.Clone()
		}
		return pl, pl.times(loc)
	}
	eventID, rid := agenda.ParseRef(req.Ref)
	rec, err := s.agenda.Event(ctx, eventID)
	if err != nil {
		return nil, err
	}
	if rec.CalendarID != cal.ID {
		return nil, agenda.ErrNotFound
	}
	obj, err := s.events.Object(ctx, rec.ObjectID)
	if err != nil {
		return nil, err
	}
	pl.rec, pl.owner, pl.object = &rec, rec.Owner, obj
	pl.recurrenceID = rid
	// named is the occurrence a change of the entire series names.
	var named *calendar.Event
	// modified is set when the named occurrence was changed on its own.
	var modified bool
	recurring := rec.Event.IsRecurring() && rec.RecurrenceID == ""
	switch {
	case !recurring || rid == "" && req.Scope == "":
		// A single event, a series as a whole, or a lone override.
		pl.scope = ""
		if recurring {
			pl.scope = calendar.ScopeEntireSeries
			pl.series = true
		}
		if rec.RecurrenceID != "" {
			pl.recurrenceID = rec.RecurrenceID
			pl.scope = calendar.ScopeThisOccurrence
		}
		pl.before = rec.Event.Clone()
		pl.shown = pl.before
	default:
		pl.scope = req.Scope
		if pl.scope == "" {
			pl.scope = calendar.ScopeThisOccurrence
		}
		if rid == "" && pl.scope != calendar.ScopeEntireSeries {
			return nil, apperr.New(apperr.CodeInvalid, "name the occurrence (ref with a recurrence ID) to change %s", pl.scope)
		}
		if pl.scope == calendar.ScopeThisAndFuture {
			// From the first occurrence on is the entire series: there is
			// nothing before it to keep.
			first, ferr := calendar.RecurrenceKeyOf(rec.Event.Start, loc)
			if k, err := calendar.NormalizeRecurrenceKey(rid); ferr == nil && err == nil && k == first {
				pl.scope = calendar.ScopeEntireSeries
			}
		}
		var occ *agenda.Occurrence
		if rid != "" {
			o, err := s.agenda.Occurrence(ctx, req.Ref)
			if err != nil {
				return nil, err
			}
			occ = &o
			modified = o.Modified
		}
		occurrence := func() *calendar.Event {
			ev := occ.Event.Clone()
			if !occ.Modified {
				ev.Recurrence = nil
				ev.RecurrenceID = rid
				ev.Start, ev.End = occ.Start, occ.End
			}
			return ev
		}
		switch pl.scope {
		case calendar.ScopeThisOccurrence:
			pl.before = occurrence()
			pl.shown = pl.before
		case calendar.ScopeThisAndFuture:
			pl.series = true
			pl.before = rec.Event.Clone()
			shown := occurrence()
			shown.RecurrenceID = ""
			shown.Recurrence = slices.Clone(rec.Event.Recurrence)
			pl.shown = shown
		case calendar.ScopeEntireSeries:
			// The series is what changes: the named occurrence only says where
			// an update moves it from, and is what a delete shows.
			pl.series = true
			pl.before = rec.Event.Clone()
			pl.shown = pl.before
			if occ != nil {
				named = occurrence()
				named.Recurrence = slices.Clone(rec.Event.Recurrence)
				named.RecurrenceID = ""
				if req.Operation == OpDelete {
					pl.shown = named
				}
			}
		default:
			return nil, apperr.New(apperr.CodeInvalid, "scope must be this_occurrence, this_and_future or entire_series")
		}
	}
	pl.private = pl.before.Private() || pl.shown.Private() || named.Private()
	if !pl.private && pl.series && req.Patch != nil && req.Patch.Visibility != nil {
		if pl.private, err = s.agenda.ChangedPrivate(ctx, rec); err != nil {
			return nil, err
		}
	}
	// unmet is why the change cannot be made, returned with the plan.
	var unmet error
	switch req.Operation {
	case OpDelete:
		pl.after = nil
	case OpMove:
		pl.after = pl.before.Clone()
		if pl.scope != "" {
			return nil, apperr.New(apperr.CodeInvalid, "recurring events cannot be moved to another calendar")
		}
		if err := pl.movable(); err != nil {
			if terr := pl.times(loc); terr != nil {
				return nil, terr
			}
			return pl, err
		}
	case OpRespond:
		after := pl.shown.Clone()
		found := false
		for i := range after.Attendees {
			if after.Attendees[i].Self {
				after.Attendees[i].Response = req.Response
				found = true
			}
		}
		if !found {
			unmet = apperr.New(apperr.CodeConflict, "%s", provider.NotInvited)
		}
		pl.after = after
	case OpUpdate:
		if proposed != nil {
			pl.after = proposed.Clone()
			break
		}
		if req.Patch.Empty() {
			return nil, apperr.New(apperr.CodeInvalid, "the update changes nothing")
		}
		from := pl.shown
		cannot := func(err error) {
			unmet = cmp.Or(unmet, error(apperr.New(apperr.CodeInvalid, "%v", err)))
		}
		if pl.scope == calendar.ScopeThisAndFuture && modified {
			// The new part continues the series, not the changed occurrence.
			if part, err := seriesFrom(&rec.Event, pl.recurrenceID, loc); err != nil {
				cannot(err)
			} else {
				from = part
			}
		}
		pl.shared = sharedIn(from)
		if named != nil {
			pl.shared = cmp.Or(pl.shared, sharedIn(named))
		}
		after, unlisted, err := req.Patch.applyBesides(from, loc)
		if err != nil {
			cannot(err)
			after = from.Clone()
		}
		if named != nil {
			// The client edited one occurrence's times for the whole
			// series: the master moves by as much.
			edited, unnamed, err := req.Patch.applyBesides(named, loc)
			unlisted = cmp.Or(unlisted, unnamed)
			var moved *calendar.Event
			if err == nil {
				moved, err = shiftSeries(pl.before, named, edited, loc)
			}
			if err != nil {
				cannot(err)
			} else {
				after.Start, after.End = moved.Start, moved.End
			}
		}
		// Last, so that whatever else is wrong is answered the same whether
		// or not the list can be applied.
		if unlisted != nil {
			cannot(unlisted)
		}
		pl.after = after
	default:
		return nil, apperr.New(apperr.CodeInvalid, "unknown operation %q", req.Operation)
	}
	if err := pl.times(loc); err != nil {
		return nil, err
	}
	return pl, unmet
}

// linkStays refuses a move that would lose a video-call link.
const linkStays = "an event with a video-call link cannot be moved to a Google calendar: Chronicle cannot hand the link over to Google. Move it in the calendar app instead"

// movable refuses to move an event that does not repeat when the move would lose
// or double something: the copy is made of the event alone, and the original is
// deleted with all that its object holds. Google takes no video-call link from
// outside, so a copy there would be without it.
func (pl *plan) movable() error {
	switch {
	case pl.recurrenceID != "":
		return apperr.New(apperr.CodeInvalid, "the event does not repeat: to move it, name it without an occurrence")
	case len(pl.object.Events) > 1:
		return apperr.New(apperr.CodeInvalid, "an event with changed occurrences cannot be moved to another calendar: they would be lost")
	case pl.after.Status == calendar.StatusCancelled && pl.target.Provider == provider.Google:
		return apperr.New(apperr.CodeInvalid, "a cancelled event cannot be moved to a Google calendar: Google treats cancelled events as deleted")
	case pl.after.Conference != nil && pl.after.Conference.URL != "" && pl.target.Provider == provider.Google:
		return apperr.New(apperr.CodeInvalid, "%s", linkStays)
	}
	return nil
}

// keepsOccurrences refuses an update of an entire series that moves or removes
// the original start of a changed or cancelled occurrence, as stored now. The
// changed one would show beside the series, and the cancelled one come back.
func (s *Service) keepsOccurrences(ctx context.Context, op string, pl *plan) error {
	if op != OpUpdate || pl.scope != calendar.ScopeEntireSeries {
		return nil
	}
	changed, err := s.agenda.Changed(ctx, *pl.rec)
	if err != nil {
		return err
	}
	// The zone that the stored occurrences are worked out in.
	loc := pl.cal.Location(time.UTC)
	key, err := calendar.MovedException(pl.before, pl.after, changed, loc)
	if err != nil {
		return apperr.New(apperr.CodeInvalid, "recurrence: %v", err)
	}
	if key == "" {
		return nil
	}
	at, err := calendar.ParseRecurrenceKey(key)
	if err != nil {
		return err
	}
	date := at.Instant(loc).In(loc).Format("2006-01-02 15:04 MST")
	if at.IsDate() {
		date = at.Instant(loc).Format(calendar.DateLayout)
	}
	return apperr.New(apperr.CodeInvalid, "the occurrence of %s was changed or cancelled on its own, and this update of the series would move or remove its original date: "+
		"it could show twice or come back. Make the change in the calendar app, or use this_and_future from an occurrence after every changed or cancelled one", date)
}

// seriesFrom is the series as it continues from the occurrence with the
// recurrence key: its own fields, at the time that occurrence has in it.
func seriesFrom(series *calendar.Event, key string, loc *time.Location) (*calendar.Event, error) {
	rid, err := calendar.ParseRecurrenceKey(key)
	if err != nil {
		return nil, err
	}
	var start calendar.EventTime
	if rid.IsDate() {
		start = calendar.FromICal(rid, "")
	} else {
		at := rid.Instant(loc)
		start = series.Start
		start.DateTime = at.In(series.Start.DateTime.Location())
		if series.Start.Floating {
			w := at.In(loc)
			start.DateTime = time.Date(w.Year(), w.Month(), w.Day(), w.Hour(), w.Minute(), w.Second(), 0, time.UTC)
		}
	}
	end, err := keepDuration(series, start, loc)
	if err != nil {
		return nil, err
	}
	out := series.Clone()
	out.Start, out.End = start, end
	return out, nil
}

// outdated tells why a waiting update of a series must be proposed again, as
// what it would write may not be what was asked for; else "".
func (s *Service) outdated(ctx context.Context, p Proposal, pl *plan) string {
	if p.Operation != OpUpdate {
		return ""
	}
	switch {
	case pl.scope == calendar.ScopeEntireSeries:
		// Planned from something else than the series, it may hold the named
		// occurrence's fields. Planning again cannot tell, as the stored event
		// is what is written.
		if p.Original != nil && calendar.ContentHash(p.Original) != p.baseHash {
			return reasonUnproven
		}
	case pl.scope == calendar.ScopeThisAndFuture && pl.split == nil:
		// The request is planned again and compared with what the client
		// proposed. A split with its first step made is finished.
		asked := cmp.Or(p.ClientProposed, p.Proposed)
		if again, err := s.plan(ctx, p.Request, nil); err == nil && asked != nil &&
			calendar.ContentHash(again.after) != calendar.ContentHash(asked) {
			return reasonReplanned
		}
	}
	return ""
}

const (
	reasonUnproven  = "this update of the entire series was planned from one occurrence of it, and may carry that occurrence's own values: propose it again"
	reasonReplanned = "this update of this and future occurrences would now be planned differently from what was proposed: propose it again"
)

// shiftSeries returns edited, a changed occurrence, with the times of the
// series master moved by as much as those of the occurrence.
func shiftSeries(master, occ, edited *calendar.Event, loc *time.Location) (*calendar.Event, error) {
	out := edited.Clone()
	out.RecurrenceID = ""
	out.Start, out.End = master.Start, master.End
	if edited.Start.Equal(occ.Start) && edited.End.Equal(occ.End) {
		return out, nil
	}
	if edited.Start.IsDate() != occ.Start.IsDate() {
		return nil, errors.New("a series cannot change between all-day and timed")
	}
	shift := func(m, o, e calendar.EventTime) (calendar.EventTime, error) {
		if m.IsDate() {
			a, _ := time.Parse(calendar.DateLayout, o.Date)
			b, _ := time.Parse(calendar.DateLayout, e.Date)
			d, err := calendar.AddDays(m.Date, int(b.Sub(a).Hours()/24))
			return calendar.DateOf(d), err
		}
		oi, err := o.Instant(loc)
		if err != nil {
			return m, err
		}
		ei, err := e.Instant(loc)
		if err != nil {
			return m, err
		}
		mi, err := m.Instant(loc)
		if err != nil {
			return m, err
		}
		// Shift the wall clock so the series keeps its local time across
		// daylight saving changes.
		tz := e.TimeZone
		if tz == "" {
			tz = m.TimeZone
		}
		z := m.Location(loc)
		ol, el := oi.In(z), ei.In(z)
		ml := mi.In(z)
		wall := time.Date(ml.Year(), ml.Month(), ml.Day(), ml.Hour(), ml.Minute(), ml.Second(), 0, z).
			AddDate(0, 0, dayDiff(ol, el)).Add(clockDiff(ol, el))
		return calendar.At(wall, tz), nil
	}
	var err error
	if out.Start, err = shift(master.Start, occ.Start, edited.Start); err != nil {
		return nil, err
	}
	out.End, err = shift(master.End, occ.End, edited.End)
	return out, err
}

func dayDiff(a, b time.Time) int {
	da := time.Date(a.Year(), a.Month(), a.Day(), 0, 0, 0, 0, time.UTC)
	db := time.Date(b.Year(), b.Month(), b.Day(), 0, 0, 0, 0, time.UTC)
	return int(db.Sub(da).Hours() / 24)
}

func clockDiff(a, b time.Time) time.Duration {
	ca := time.Duration(a.Hour())*time.Hour + time.Duration(a.Minute())*time.Minute + time.Duration(a.Second())*time.Second
	cb := time.Duration(b.Hour())*time.Hour + time.Duration(b.Minute())*time.Minute + time.Duration(b.Second())*time.Second
	return cb - ca
}

// times sets the span shown in the queue and used for conflicts.
func (pl *plan) times(loc *time.Location) error {
	ev := pl.after
	if ev == nil {
		ev = pl.shown
	}
	start, err := ev.Start.Instant(loc)
	if err != nil {
		return apperr.New(apperr.CodeInvalid, "start: %v", err)
	}
	end, err := ev.End.Instant(loc)
	if err != nil {
		return apperr.New(apperr.CodeInvalid, "end: %v", err)
	}
	if end.Before(start) {
		return apperr.New(apperr.CodeInvalid, "the event ends before it starts")
	}
	if ev.End.IsZero() {
		end = start
	}
	pl.start, pl.end = start, end
	return nil
}

// maxGuests is the most guests an event may be given.
const maxGuests = 200

// validateEvent checks the wanted event of a create or update. on is what the
// event has: an address of a guest who is there is not checked again.
func validateEvent(ev *calendar.Event, on ...*calendar.Event) error {
	if ev == nil {
		return nil
	}
	var v apperr.Validation
	v.Check(strings.TrimSpace(ev.Title) != "", "title", "must not be empty")
	v.Check(len(ev.Title) <= 1024, "title", "is too long")
	v.Check(len(ev.Description) <= 64<<10, "description", "is too long")
	v.Check(!ev.Start.IsZero(), "start", "is required")
	v.Check(!ev.End.IsZero(), "end", "is required")
	v.Check(ev.Start.IsDate() == ev.End.IsDate(), "end", "must be a date when start is a date, and a time when start is a time")
	for _, tz := range []string{ev.Start.TimeZone, ev.End.TimeZone} {
		if tz != "" {
			_, err := calendar.LoadLocation(tz)
			v.Check(err == nil, "time_zone", "unknown time zone %q", tz)
		}
	}
	there := func(email string) bool {
		return slices.ContainsFunc(on, func(e *calendar.Event) bool {
			return e != nil && slices.ContainsFunc(e.Attendees, func(a calendar.Attendee) bool { return strings.EqualFold(a.Email, email) })
		})
	}
	for _, a := range ev.Attendees {
		checkAddress(&v, a.Email, there(a.Email))
	}
	v.Check(len(ev.Attendees) <= maxGuests, "attendees", "too many attendees")
	return v.Err()
}

func checkAddress(v *apperr.Validation, email string, there bool) {
	v.Check(strings.Contains(email, "@") || there, "attendees", "%q is not an e-mail address", email)
}

// validateAddresses checks a guest list by itself: its length and every
// address, also of guests who are on the event.
func validateAddresses(list []Guest) error {
	var v apperr.Validation
	for _, a := range list {
		checkAddress(&v, a.Email, false)
	}
	v.Check(len(list) <= maxGuests, "attendees", "too many attendees")
	return v.Err()
}

// conflicts lists busy events the change overlaps, on every active
// calendar: double booking is about the person, not one calendar.
func (s *Service) conflicts(ctx context.Context, pl *plan) ([]Conflict, error) {
	if pl.after == nil || !pl.after.Busy() || pl.after.AllDay() || pl.after.Status == calendar.StatusCancelled {
		return []Conflict{}, nil
	}
	cals, err := s.cat.Calendars(ctx, catalog.CalendarFilter{})
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, c := range cals {
		if c.Active() {
			ids = append(ids, c.ID)
		}
	}
	skip := map[string]bool{}
	if pl.rec != nil {
		skip[pl.rec.ID] = true
	}
	occ, err := s.agenda.Conflicts(ctx, ids, pl.start, pl.end, skip)
	if err != nil {
		return nil, err
	}
	out := make([]Conflict, 0, len(occ))
	for _, o := range occ {
		private := o.Event.Private()
		out = append(out, Conflict{Ref: o.Ref, CalendarID: o.CalendarID, Title: o.Event.Title, Private: private, StartAt: o.StartAt, EndAt: o.EndAt})
	}
	return out, nil
}

func changeOf(req Request, pl *plan, clientID string, conflicts bool) policy.Change {
	ch := policy.Change{Op: policy.Operation(req.Operation), Series: pl.series && pl.scope != calendar.ScopeThisOccurrence,
		// A move stored by an earlier version may still ask to notify.
		NotifyAttendees: req.Operation != OpMove && req.SendUpdates != "" && req.SendUpdates != "none", Conflicts: conflicts}
	if clientID != "" && pl.owner == clientID {
		ch.ByOwner = true
	}
	if req.Operation == OpUpdate || req.Operation == OpCreate {
		var before *calendar.Event
		if pl.shown != nil {
			before = pl.shown
		}
		for _, c := range calendar.Diff(before, pl.after) {
			if c.Field == calendar.FieldAttendees && (len(c.Added) > 0 || len(c.Removed) > 0) {
				ch.AttendeesChanged = true
			}
		}
		if req.Operation == OpCreate && len(pl.after.Attendees) > 0 {
			ch.AttendeesChanged = true
		}
		// Whether a guest list changes the guests says who they are, so for a
		// client that does not see them every list is a change of them.
		if clientID != "" && req.Patch != nil && req.Patch.Attendees != nil &&
			(pl.cal.Restrictions.Hides(calendar.FieldAttendees) || pl.shown.Private()) {
			ch.AttendeesChanged = true
		}
	}
	if clientID != "" {
		ch.Reveals = reveals(req, pl)
	}
	return ch
}

// reveals is how the change would let a client see more of the event than it
// does. It depends on what the client knows and on the calendars' settings, not
// on what is hidden, so that the outcome tells nothing of that.
func reveals(req Request, pl *plan) policy.Reveal {
	switch {
	case req.Operation == OpUpdate && req.Patch != nil && req.Patch.Visibility != nil && !pl.after.Private() &&
		(pl.private || pl.shown.Private()):
		return policy.RevealPrivate
	case req.Operation == OpMove && !pl.before.Private():
		for _, field := range policy.HideableFields {
			if pl.cal.Restrictions.Hides(field) && !pl.target.Restrictions.Hides(field) {
				return policy.RevealTarget
			}
		}
	}
	return ""
}

// errRespondFuture refuses a response to this and future occurrences. It would
// divide the series and make the one who answers the organizer of a new one.
var errRespondFuture = apperr.New(apperr.CodeInvalid,
	"a response cannot be given for this and future occurrences: use this_occurrence for single dates, or entire_series")

// dividesByResponse reports whether writing pl would divide a series to answer
// an invitation. The second step of a response that already ended the old series
// has its split, and is finished.
func dividesByResponse(op string, pl *plan) bool {
	return op == OpRespond && pl.scope == calendar.ScopeThisAndFuture && pl.split == nil
}

// decide asks the policy about a change, with the requester's access to the
// calendars of pl (target: of a move).
func decide(req Request, pl *plan, clientID string, conflicts bool, access, target policy.Access) policy.Decision {
	ch := changeOf(req, pl, clientID, conflicts)
	if req.Operation != OpMove {
		return policy.Decide(access, pl.cal.Restrictions, ch)
	}
	out, in := ch, ch
	out.Op, in.Op = policy.OpMoveOut, policy.OpMoveIn
	return policy.Combine(policy.Decide(access, pl.cal.Restrictions, out), policy.Decide(target, pl.target.Restrictions, in))
}

// decideTx is decide for an MCP client, with its access, the calendars and the
// event's owner as stored in tx. It returns the access to the calendar changed too.
func (s *Service) decideTx(ctx context.Context, tx *sqlitedb.Tx, req Request, pl *plan, clientID string, conflicts bool) (policy.Decision, policy.Access, error) {
	from, err := s.clients.AccessTx(ctx, tx, clientID, pl.cal.ID)
	if err != nil {
		return policy.Decision{}, "", err
	}
	stored := *pl
	stored.cal = from.Calendar
	if pl.rec != nil {
		if stored.owner, err = s.events.Owner(ctx, tx, pl.rec.ID); err != nil {
			return policy.Decision{}, "", err
		}
	}
	var to clients.Access
	if req.Operation == OpMove {
		if to, err = s.clients.AccessTx(ctx, tx, clientID, pl.target.ID); err != nil {
			return policy.Decision{}, "", err
		}
		stored.target = to.Calendar
	}
	return decide(req, &stored, clientID, conflicts, from.Effective, to.Effective), from.Effective, nil
}

// refusal is the answer to a change the policy refuses, else nil.
func refusal(d policy.Decision) *apperr.Error {
	switch {
	case d.NotFound:
		return apperr.New(apperr.CodeNotFound, "calendar not found")
	case d.Outcome == policy.Refused:
		return apperr.New(apperr.CodeForbidden, "%s", d.Reason)
	}
	return nil
}

// requestHash identifies a request for idempotency.
func requestHash(sub Submission) string {
	b, _ := json.Marshal(struct {
		R Request
		J string
	}{sub.Request, sub.Justification})
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// NewID is the provider ID a proposal's create uses: base32hex (Google)
// and stable, so a retried create finds what an earlier attempt made.
func NewID(proposalID string) string {
	sum := sha256.Sum256([]byte("chronicle:" + proposalID))
	return "chr" + hex.EncodeToString(sum[:16])
}

// Submit records a change and, when the policy allows, applies it at once.
// It returns the proposal in its final state for applied changes, pending
// for changes that wait for a person. A client's refusal names nothing that the
// client does not see of the event.
func (s *Service) Submit(ctx context.Context, sub Submission) (Proposal, error) {
	p, err := s.submit(ctx, sub)
	if err != nil && sub.ClientID != "" {
		err = s.refusedTo(ctx, sub.Request, err)
	}
	return p, err
}

func (s *Service) submit(ctx context.Context, sub Submission) (Proposal, error) {
	req := sub.Request
	if req.SendUpdates == "" {
		req.SendUpdates = "none"
	}
	if !slices.Contains([]string{"none", "all", "external"}, req.SendUpdates) {
		return Proposal{}, apperr.New(apperr.CodeInvalid, "send_updates must be none, all or external")
	}
	if req.Operation == OpRespond && !slices.Contains([]string{calendar.ResponseAccepted, calendar.ResponseDeclined, calendar.ResponseTentative}, req.Response) {
		return Proposal{}, apperr.New(apperr.CodeInvalid, "response must be accepted, declined or tentative")
	}
	sub.Request = req
	hash := requestHash(sub)
	if sub.IdempotencyKey != "" && sub.ClientID != "" {
		if p, ok, err := s.replay(ctx, sub.ClientID, sub.IdempotencyKey, hash); err != nil || ok {
			return p, err
		}
	}
	// Nobody is notified of a move, whatever is asked for. It is noted after
	// the request is hashed, so that a key sent again still matches.
	if req.Operation == OpMove {
		req.SendUpdates, sub.Request.SendUpdates = "none", "none"
	}
	// unmet is a refusal that the client is told in neutral words. The policy is
	// asked first, so that its answer does not depend on what the event holds.
	var unmet error
	hold := func(err error) error {
		if sub.ClientID == "" || !s.toldNeutrally(ctx, req, err) {
			return err
		}
		unmet = cmp.Or(unmet, err)
		return nil
	}
	pl, err := s.plan(ctx, req, nil)
	if err != nil {
		if pl == nil {
			return Proposal{}, err
		}
		if err := hold(err); err != nil {
			return Proposal{}, err
		}
	}
	if sub.ClientID != "" && req.Operation == OpUpdate && req.Patch.Attendees != nil && s.guestsUnseen(ctx, req, pl) {
		// Whether a list leaves shared guests as they are, or names a guest
		// who is there, would tell who the guests are.
		if err := validateAddresses(*req.Patch.Attendees); err != nil {
			return Proposal{}, err
		}
		if pl.shared != "" {
			unmet = cmp.Or(unmet, error(apperr.New(apperr.CodeInvalid, "%v", sharedAddress(pl.shared))))
			// The change is refused: what the other checks and the policy
			// say does not depend on which guests it would have.
			pl.after.Attendees = nil
		}
	}
	if dividesByResponse(req.Operation, pl) {
		return Proposal{}, errRespondFuture
	}
	if req.Operation == OpCreate || req.Operation == OpUpdate {
		if err := validateEvent(pl.after, pl.shown, pl.before); err != nil {
			if sub.ClientID != "" {
				err = s.invalidTo(ctx, req, pl, err)
			}
			if err := hold(err); err != nil {
				return Proposal{}, err
			}
		}
	}
	if err := s.keepsOccurrences(ctx, req.Operation, pl); err != nil {
		if err := hold(err); err != nil {
			return Proposal{}, err
		}
	}
	conflicts, err := s.conflicts(ctx, pl)
	if err != nil {
		return Proposal{}, err
	}
	d := decide(req, pl, sub.ClientID, len(conflicts) > 0, sub.Access, sub.TargetAccess)
	if no := refusal(d); no != nil {
		return Proposal{}, no
	}
	if unmet != nil {
		return Proposal{}, unmet
	}
	cfg, err := settings.Get[settings.Approvals](ctx, s.st.Read())
	if err != nil {
		return Proposal{}, err
	}
	id, err := ulid.NewPrefixed("prp")
	if err != nil {
		return Proposal{}, err
	}
	baseHash, baseETag := "", ""
	if pl.before != nil {
		baseHash = calendar.ContentHash(pl.before)
		baseETag = pl.object.ETag
	}
	var eventID any
	if pl.rec != nil {
		eventID = pl.rec.ID
	}
	var targetID any
	if req.Operation == OpMove {
		targetID = pl.target.ID
	}
	changes := calendar.Diff(pl.shown, pl.after)
	title := ""
	if pl.after != nil {
		title = pl.after.Title
	} else if pl.shown != nil {
		title = pl.shown.Title
	}
	private, err := s.private(ctx, pl)
	if err != nil {
		return Proposal{}, err
	}
	asked, _ := json.Marshal(requester{sub.Requester, sub.TokenID})
	reqJSON, _ := json.Marshal(req)
	changesJSON, _ := json.Marshal(changes)
	conflictsJSON, _ := json.Marshal(conflicts)
	proposed, _ := json.Marshal(stored{Event: pl.after, Private: private, Unveils: pl.unveils()})
	var original any
	if pl.shown != nil {
		b, _ := json.Marshal(pl.shown)
		original = string(b)
	}
	var clientID any
	if sub.ClientID != "" {
		clientID = sub.ClientID
	}
	status := Pending
	err = s.st.Tx(ctx, "proposal.create", func(tx *sqlitedb.Tx) error {
		if sub.ClientID != "" {
			if used, err := keyUsed(ctx, tx, sub); err != nil || used {
				return cmp.Or(err, errReplay)
			}
			var err error
			if d, sub.Access, err = s.decideTx(ctx, tx, req, pl, sub.ClientID, len(conflicts) > 0); err != nil {
				return err
			}
			if no := refusal(d); no != nil {
				return &store.Refused{Reason: "calendar_access", Answer: no}
			}
		}
		decidedBy, reason, expires := "", d.Reason, int64(0)
		switch {
		case d.Outcome == policy.Apply:
			status, decidedBy, reason = Approved, policyApproval, "the calendar applies this client's changes without approval"
			if sub.Requester.Kind == "user" {
				decidedBy, reason = "user:"+sub.Requester.Name, "made by a person"
			}
		case cfg.ExpireHours > 0:
			expires = s.Now().Add(time.Duration(cfg.ExpireHours) * time.Hour).UnixMilli()
		}
		var number int64
		if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(number), 0) + 1 FROM proposals`).Scan(&number); err != nil {
			return err
		}
		decidedAt := int64(0)
		if status == Approved {
			decidedAt = tx.NowMillis()
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO proposals (id, number, operation, calendar_id, target_calendar_id, event_id, recurrence_id, scope,
			client_id, requester, status, title, start_at, end_at, original, proposed, request, changes, conflicts, base_etag, base_hash,
			effective_access, send_updates, justification, correlation_id, idempotency_key, decided_by, decided_at, decision_reason, expires_at,
			created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			id, number, req.Operation, pl.cal.ID, targetID, eventID, pl.recurrenceID, pl.scope, clientID, string(asked), string(status), title,
			pl.start.UnixMilli(), pl.end.UnixMilli(), original, string(proposed), string(reqJSON), string(changesJSON), string(conflictsJSON), baseETag,
			baseHash, string(sub.Access), req.SendUpdates, sub.Justification, sub.CorrelationID, sub.IdempotencyKey, decidedBy, decidedAt, reason,
			expires, tx.NowMillis(), tx.NowMillis())
		if err != nil {
			return err
		}
		if sub.IdempotencyKey != "" && sub.ClientID != "" {
			resp, _ := json.Marshal(map[string]string{"proposal_id": id})
			if _, err := tx.ExecContext(ctx, `INSERT INTO idempotency_records (client_id, key, request_hash, response, created_at) VALUES (?, ?, ?, ?, ?)`,
				sub.ClientID, sub.IdempotencyKey, hash, string(resp), tx.NowMillis()); err != nil {
				return err
			}
		}
		details := map[string]any{"operation": req.Operation, "calendar": pl.cal.Alias, "fields": calendar.FieldNames(changes), "conflicts": len(conflicts)}
		if err := s.history(ctx, tx, id, "created", sub.Requester, details); err != nil {
			return err
		}
		if status == Approved {
			if err := s.history(ctx, tx, id, "approved", Actor{Kind: "policy", Name: decidedBy}, map[string]any{"reason": reason}); err != nil {
				return err
			}
		}
		if err := s.st.Record(ctx, tx, store.Change{Kind: "proposal", Action: "create", ID: id, Name: title, Version: 1,
			Details: map[string]any{"number": number, "operation": req.Operation, "calendar": pl.cal.Alias, "status": status}}); err != nil {
			return err
		}
		p, err := s.get(ctx, tx, id)
		if err != nil {
			return err
		}
		if status == Pending {
			return s.emit(ctx, tx, p, "created", Pending, d.Reason, "", "")
		}
		return s.emit(ctx, tx, p, "approved", Approved, reason, "", decidedBy)
	})
	if errors.Is(err, errReplay) {
		p, _, err := s.replay(ctx, sub.ClientID, sub.IdempotencyKey, hash)
		return p, err
	}
	if err != nil {
		return Proposal{}, err
	}
	if status == Approved {
		return s.Execute(ctx, id)
	}
	return s.Get(ctx, id)
}

var errReplay = errors.New("replayed")

// keyUsed reports whether the client made a proposal with the idempotency key.
func keyUsed(ctx context.Context, tx *sqlitedb.Tx, sub Submission) (used bool, err error) {
	if sub.IdempotencyKey == "" {
		return false, nil
	}
	err = tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM idempotency_records WHERE client_id = ? AND key = ?)`, sub.ClientID, sub.IdempotencyKey).Scan(&used)
	return used, err
}

// Repeated is the request that the client made with the idempotency key, and
// false for a key it has not used or whose proposal no longer exists.
func (s *Service) Repeated(ctx context.Context, clientID, key string) (Request, bool, error) {
	var resp string
	err := s.st.Read().QueryRowContext(ctx, `SELECT response FROM idempotency_records WHERE client_id = ? AND key = ?`, clientID, key).Scan(&resp)
	if errors.Is(err, sql.ErrNoRows) {
		return Request{}, false, nil
	}
	if err != nil {
		return Request{}, false, err
	}
	var r struct {
		ProposalID string `json:"proposal_id"`
	}
	_ = json.Unmarshal([]byte(resp), &r)
	p, err := s.Get(ctx, r.ProposalID)
	if errors.Is(err, ErrNotFound) {
		return Request{}, false, nil
	}
	return p.Request, err == nil, err
}

// replay returns the proposal an earlier request with the same idempotency
// key made.
func (s *Service) replay(ctx context.Context, clientID, key, hash string) (Proposal, bool, error) {
	var stored, resp string
	err := s.st.Read().QueryRowContext(ctx, `SELECT request_hash, response FROM idempotency_records WHERE client_id = ? AND key = ?`, clientID, key).
		Scan(&stored, &resp)
	if errors.Is(err, sql.ErrNoRows) {
		return Proposal{}, false, nil
	}
	if err != nil {
		return Proposal{}, false, err
	}
	if stored != hash {
		return Proposal{}, false, apperr.New(apperr.CodeConflict, "the idempotency key was used for a different request")
	}
	var r struct {
		ProposalID string `json:"proposal_id"`
	}
	_ = json.Unmarshal([]byte(resp), &r)
	p, err := s.Get(ctx, r.ProposalID)
	return p, err == nil, err
}
