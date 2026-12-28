package google

import (
	"cmp"
	"slices"
	"strings"
	"time"

	gcal "google.golang.org/api/calendar/v3"

	"github.com/aurimasniekis/go-chronicle/internal/calendar"
	"github.com/aurimasniekis/go-chronicle/internal/provider"
)

// normalize converts a Google event to the calendar model.
func normalize(ev *gcal.Event) (calendar.Event, error) {
	out := calendar.Event{
		UID:          ev.ICalUID,
		ProviderID:   ev.Id,
		Status:       ev.Status,
		Title:        ev.Summary,
		Description:  ev.Description,
		Location:     ev.Location,
		Visibility:   ev.Visibility,
		Transparency: ev.Transparency,
		Recurrence:   append([]string(nil), ev.Recurrence...),
		URL:          ev.HtmlLink,
		Sequence:     int(ev.Sequence),
	}
	if out.UID == "" {
		out.UID = ev.Id + "@google.com"
	}
	if out.Status == "" {
		out.Status = calendar.StatusConfirmed
	}
	var err error
	if out.Start, err = fromDateTime(ev.Start); err != nil && ev.Status != calendar.StatusCancelled {
		return out, err
	}
	if out.End, err = fromDateTime(ev.End); err != nil && ev.Status != calendar.StatusCancelled {
		return out, err
	}
	if ev.OriginalStartTime != nil {
		orig, err := fromDateTime(ev.OriginalStartTime)
		if err != nil {
			return out, err
		}
		if out.RecurrenceID, err = calendar.RecurrenceKeyOf(orig, time.UTC); err != nil {
			return out, err
		}
		// Google lists cancelled occurrences with only their original
		// start: give them that time so they can be matched.
		if out.Start.IsZero() {
			out.Start = orig
		}
	}
	if ev.Organizer != nil {
		out.Organizer = &calendar.Person{Email: ev.Organizer.Email, Name: ev.Organizer.DisplayName, Self: ev.Organizer.Self}
	}
	for _, a := range ev.Attendees {
		out.Attendees = append(out.Attendees, calendar.Attendee{
			Email: a.Email, Name: a.DisplayName, Response: responseFrom(a.ResponseStatus),
			Optional: a.Optional, Organizer: a.Organizer, Self: a.Self, Resource: a.Resource,
		})
	}
	if c := conferenceFrom(ev); c != nil {
		out.Conference = c
	}
	if ev.Reminders != nil {
		r := &calendar.Reminders{UseDefault: ev.Reminders.UseDefault}
		for _, o := range ev.Reminders.Overrides {
			r.Overrides = append(r.Overrides, calendar.Reminder{Method: o.Method, Minutes: int(o.Minutes)})
		}
		out.Reminders = r
	}
	out.Created, _ = time.Parse(time.RFC3339, ev.Created)
	out.Updated, _ = time.Parse(time.RFC3339, ev.Updated)
	return out, nil
}

func fromDateTime(d *gcal.EventDateTime) (calendar.EventTime, error) {
	if d == nil {
		return calendar.EventTime{}, calendar.ErrInvalidTime
	}
	if d.Date != "" {
		return calendar.DateOf(d.Date), nil
	}
	t, err := time.Parse(time.RFC3339, d.DateTime)
	if err != nil {
		return calendar.EventTime{}, calendar.ErrInvalidTime
	}
	tz := d.TimeZone
	if tz != "" {
		if loc, err := calendar.LoadLocation(tz); err == nil {
			t = t.In(loc)
		}
	}
	return calendar.EventTime{DateTime: t, TimeZone: tz}, nil
}

func toDateTime(t calendar.EventTime, def *time.Location) *gcal.EventDateTime {
	if t.IsDate() {
		return &gcal.EventDateTime{Date: t.Date, NullFields: []string{"DateTime"}}
	}
	i, _ := t.Instant(def)
	tz := t.TimeZone
	if tz == "" && t.Floating && def != nil {
		tz = def.String()
	}
	d := &gcal.EventDateTime{DateTime: i.Format(time.RFC3339), NullFields: []string{"Date"}}
	if tz != "" && tz != "UTC" {
		d.TimeZone = tz
	} else {
		d.TimeZone = "UTC"
	}
	return d
}

func responseFrom(s string) string {
	switch s {
	case "accepted":
		return calendar.ResponseAccepted
	case "declined":
		return calendar.ResponseDeclined
	case "tentative":
		return calendar.ResponseTentative
	}
	return calendar.ResponseNeedsAction
}

func responseTo(s string) string {
	switch s {
	case calendar.ResponseAccepted:
		return "accepted"
	case calendar.ResponseDeclined:
		return "declined"
	case calendar.ResponseTentative:
		return "tentative"
	}
	return "needsAction"
}

func conferenceFrom(ev *gcal.Event) *calendar.Conference {
	c := &calendar.Conference{}
	if ev.ConferenceData != nil {
		if ev.ConferenceData.ConferenceSolution != nil {
			c.Provider = ev.ConferenceData.ConferenceSolution.Name
		}
		c.ID = ev.ConferenceData.ConferenceId
		for _, ep := range ev.ConferenceData.EntryPoints {
			switch ep.EntryPointType {
			case "video":
				if c.URL == "" {
					c.URL = ep.Uri
				}
			case "phone":
				if c.Phone == "" {
					c.Phone = strings.TrimPrefix(ep.Uri, "tel:")
				}
			}
		}
	}
	if c.URL == "" && ev.HangoutLink != "" {
		c.URL = ev.HangoutLink
		if c.Provider == "" {
			c.Provider = "Google Meet"
		}
	}
	if *c == (calendar.Conference{}) {
		return nil
	}
	return c
}

// fullEvent is the Google form of a whole event, for inserts.
func fullEvent(e *calendar.Event, def *time.Location) *gcal.Event {
	g := &gcal.Event{
		Summary: e.Title, Description: e.Description, Location: e.Location,
		Start: toDateTime(e.Start, def), End: toDateTime(e.End, def),
		Visibility: e.Visibility, Transparency: e.Transparency,
		Recurrence: e.Recurrence, Status: e.Status,
	}
	if g.Visibility == calendar.VisibilityDefault {
		g.Visibility = ""
	}
	if g.Transparency == calendar.Opaque {
		g.Transparency = ""
	}
	g.Attendees = attendeesTo(e.Attendees)
	if e.Reminders != nil {
		g.Reminders = remindersTo(e.Reminders)
	}
	return g
}

func attendeesTo(in []calendar.Attendee) []*gcal.EventAttendee {
	out := make([]*gcal.EventAttendee, 0, len(in))
	for _, a := range in {
		out = append(out, &gcal.EventAttendee{
			Email: a.Email, DisplayName: a.Name, Optional: a.Optional, ResponseStatus: responseTo(a.Response),
		})
	}
	return out
}

// keepGuests is list, the new guest list, with the entry Google has now for
// each guest who was on the event before. Only what the change from before to
// after says about such a guest is written to it. Guests who share an address
// keep their entries as they are, each told by its name.
func keepGuests(now, list []*gcal.EventAttendee, before, after []calendar.Attendee) []*gcal.EventAttendee {
	find := func(in []calendar.Attendee, email string) (calendar.Attendee, bool) {
		i := slices.IndexFunc(in, func(a calendar.Attendee) bool { return strings.EqualFold(a.Email, email) })
		if i < 0 {
			return calendar.Attendee{}, false
		}
		return in[i], true
	}
	out := slices.Clone(list)
	taken := make([]bool, len(now))
	for i, g := range list {
		if shared(before, g.Email) {
			// A list leaves them as they are.
			is := func(named bool) int {
				for j, n := range now {
					if !taken[j] && strings.EqualFold(n.Email, g.Email) && (!named || n.DisplayName == g.DisplayName && n.Optional == g.Optional) {
						return j
					}
				}
				return -1
			}
			j := is(true)
			if j < 0 {
				j = is(false)
			}
			if j >= 0 {
				out[i], taken[j] = now[j], true
			}
			continue
		}
		j := slices.IndexFunc(now, func(n *gcal.EventAttendee) bool { return strings.EqualFold(n.Email, g.Email) })
		if j < 0 {
			continue
		}
		kept := *now[j]
		was, _ := find(before, g.Email)
		is, _ := find(after, g.Email)
		if is.Name != was.Name {
			kept.DisplayName = is.Name
		}
		if is.Response != was.Response {
			kept.ResponseStatus = responseTo(is.Response)
		}
		kept.Optional = is.Optional
		out[i] = &kept
	}
	return out
}

// shared tells whether more than one of the guests has the address.
func shared(in []calendar.Attendee, email string) bool {
	n := 0
	for _, a := range in {
		if strings.EqualFold(a.Email, email) {
			n++
		}
	}
	return n > 1
}

func remindersTo(r *calendar.Reminders) *gcal.EventReminders {
	g := &gcal.EventReminders{UseDefault: r.UseDefault, ForceSendFields: []string{"UseDefault"}}
	for _, o := range r.Overrides {
		g.Overrides = append(g.Overrides, &gcal.EventReminder{Method: o.Method, Minutes: int64(o.Minutes), ForceSendFields: []string{"Minutes"}})
	}
	if len(g.Overrides) == 0 {
		g.NullFields = append(g.NullFields, "Overrides")
	}
	return g
}

// errCancelled refuses to write an event as cancelled, which would delete it.
func errCancelled() error {
	return provider.Errorf(provider.KindUnsupported, "Google treats cancelled events as deleted, so an event cannot be written as cancelled")
}

// patchOf returns the partial event that turns before into after: only
// changed fields are sent, so what Chronicle does not model (attachments,
// extended properties, guest permissions) stays as it is. A change Google
// cannot take through a patch is refused rather than dropped. requestID names
// a Meet conference to create.
func patchOf(before, after *calendar.Event, def *time.Location, requestID string) (*gcal.Event, error) {
	p := &gcal.Event{}
	for _, c := range calendar.Diff(before, after) {
		switch c.Field {
		case calendar.FieldOrganizer:
			return nil, provider.Errorf(provider.KindUnsupported, "Google changes an event's organizer only by moving the event to another calendar")
		case calendar.FieldConference:
			switch {
			case after.Conference == nil || *after.Conference == (calendar.Conference{}):
				p.NullFields = append(p.NullFields, "ConferenceData")
			case after.Conference.URL == "" && strings.Contains(strings.ToLower(after.Conference.Provider), "meet"):
				p.ConferenceData = &gcal.ConferenceData{CreateRequest: &gcal.CreateConferenceRequest{
					RequestId: requestID, ConferenceSolutionKey: &gcal.ConferenceSolutionKey{Type: "hangoutsMeet"},
				}}
			default:
				return nil, provider.Errorf(provider.KindUnsupported, "on Google a conference can only be removed or a new Google Meet added; put other meeting links in the location or description")
			}
		case calendar.FieldTitle:
			p.Summary = after.Title
			p.ForceSendFields = append(p.ForceSendFields, "Summary")
		case calendar.FieldDescription:
			p.Description = after.Description
			p.ForceSendFields = append(p.ForceSendFields, "Description")
		case calendar.FieldLocation:
			p.Location = after.Location
			p.ForceSendFields = append(p.ForceSendFields, "Location")
		case calendar.FieldStart, calendar.FieldEnd:
			p.Start, p.End = toDateTime(after.Start, def), toDateTime(after.End, def)
		case calendar.FieldStatus:
			if after.Status == calendar.StatusCancelled {
				return nil, errCancelled()
			}
			p.Status = after.Status
		case calendar.FieldAttendees:
			p.Attendees = attendeesTo(after.Attendees)
			if len(p.Attendees) == 0 {
				p.NullFields = append(p.NullFields, "Attendees")
			}
		case calendar.FieldRecurrence:
			p.Recurrence = after.Recurrence
			if len(p.Recurrence) == 0 {
				p.NullFields = append(p.NullFields, "Recurrence")
			}
		case calendar.FieldReminders:
			if after.Reminders == nil {
				p.Reminders = &gcal.EventReminders{UseDefault: true}
			} else {
				p.Reminders = remindersTo(after.Reminders)
			}
		case calendar.FieldVisibility:
			// An empty value means the calendar's default, which Google names.
			p.Visibility = cmp.Or(after.Visibility, "default")
		case calendar.FieldTransparency:
			p.Transparency = after.Transparency
			if p.Transparency == "" {
				p.Transparency = calendar.Opaque
			}
		}
	}
	return p, nil
}

// instanceID is the ID Google gives the occurrence of series id starting at
// the recurrence key.
func instanceID(seriesID, recurrenceID string) string {
	return seriesID + "_" + recurrenceID
}

// validID reports whether id may be used as a client-chosen Google event ID:
// base32hex characters (a-v, 0-9), 5 to 1024 of them.
func validID(id string) bool {
	if len(id) < 5 || len(id) > 1024 {
		return false
	}
	for _, r := range id {
		if !base32hexRune(r) {
			return false
		}
	}
	return true
}

// base32hexRune reports whether r is a lowercase base32hex digit, the
// alphabet of Google event IDs.
func base32hexRune(r rune) bool { return r >= 'a' && r <= 'v' || r >= '0' && r <= '9' }
