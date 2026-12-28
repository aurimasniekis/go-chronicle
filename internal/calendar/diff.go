package calendar

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
	"sort"
	"strings"
	"time"
)

// Fields that a change can touch, as named in diffs, events and the API.
const (
	FieldTitle        = "title"
	FieldDescription  = "description"
	FieldLocation     = "location"
	FieldStart        = "start"
	FieldEnd          = "end"
	FieldStatus       = "status"
	FieldAttendees    = "attendees"
	FieldOrganizer    = "organizer"
	FieldConference   = "conference"
	FieldRecurrence   = "recurrence"
	FieldReminders    = "reminders"
	FieldVisibility   = "visibility"
	FieldTransparency = "transparency"
)

// FieldChange is one changed field between two versions of an event.
type FieldChange struct {
	Field  string `json:"field"`
	Before any    `json:"before,omitempty"`
	After  any    `json:"after,omitempty"`
	// Added and Removed list attendee e-mail addresses for the attendees
	// field; Responses lists attendees whose response changed.
	Added     []string `json:"added,omitempty"`
	Removed   []string `json:"removed,omitempty"`
	Responses []string `json:"responses,omitempty"`
}

// Lines is s with every line ending written as LF. Providers differ in which
// they keep, and iCalendar text holds no CR, so it is how texts are compared and
// written to CalDAV.
func Lines(s string) string { return lineEndings.Replace(s) }

var lineEndings = strings.NewReplacer("\r\n", "\n", "\r", "\n") //nolint:gochecknoglobals // constant

// Diff returns the meaningful differences from a to b, in a fixed field
// order. A nil a means everything of b is new; a nil b that a is removed.
func Diff(a, b *Event) []FieldChange {
	if a == nil && b == nil {
		return nil
	}
	if a == nil {
		a = &Event{}
	}
	if b == nil {
		b = &Event{}
	}
	var out []FieldChange
	str := func(field, x, y string) {
		if Lines(x) != Lines(y) {
			out = append(out, FieldChange{Field: field, Before: x, After: y})
		}
	}
	str(FieldTitle, a.Title, b.Title)
	str(FieldDescription, a.Description, b.Description)
	str(FieldLocation, a.Location, b.Location)
	if !a.Start.Equal(b.Start) {
		out = append(out, FieldChange{Field: FieldStart, Before: timeOrNil(a.Start), After: timeOrNil(b.Start)})
	}
	if !a.End.Equal(b.End) {
		out = append(out, FieldChange{Field: FieldEnd, Before: timeOrNil(a.End), After: timeOrNil(b.End)})
	}
	str(FieldStatus, a.Status, b.Status)
	if c, ok := attendeeChange(a.Attendees, b.Attendees); ok {
		out = append(out, c)
	}
	if !sameJSON(a.Organizer, b.Organizer) {
		out = append(out, FieldChange{Field: FieldOrganizer, Before: a.Organizer, After: b.Organizer})
	}
	if !sameJSON(a.Conference, b.Conference) {
		out = append(out, FieldChange{Field: FieldConference, Before: a.Conference, After: b.Conference})
	}
	if !slices.Equal(a.Recurrence, b.Recurrence) {
		out = append(out, FieldChange{Field: FieldRecurrence, Before: a.Recurrence, After: b.Recurrence})
	}
	if !sameJSON(a.Reminders, b.Reminders) {
		out = append(out, FieldChange{Field: FieldReminders, Before: a.Reminders, After: b.Reminders})
	}
	str(FieldVisibility, norm(a.Visibility, VisibilityDefault), norm(b.Visibility, VisibilityDefault))
	str(FieldTransparency, norm(a.Transparency, Opaque), norm(b.Transparency, Opaque))
	return out
}

func timeOrNil(t EventTime) any {
	if t.IsZero() {
		return nil
	}
	return t
}

func norm(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

func attendeeChange(a, b []Attendee) (FieldChange, bool) {
	before := map[string]Attendee{}
	for _, x := range a {
		before[strings.ToLower(x.Email)] = x
	}
	after := map[string]Attendee{}
	for _, x := range b {
		after[strings.ToLower(x.Email)] = x
	}
	c := FieldChange{Field: FieldAttendees}
	for k, x := range after {
		if y, ok := before[k]; !ok {
			c.Added = append(c.Added, x.Email)
		} else if norm(x.Response, ResponseNeedsAction) != norm(y.Response, ResponseNeedsAction) || x.Optional != y.Optional {
			c.Responses = append(c.Responses, x.Email)
		}
	}
	for k, x := range before {
		if _, ok := after[k]; !ok {
			c.Removed = append(c.Removed, x.Email)
		}
	}
	sort.Strings(c.Added)
	sort.Strings(c.Removed)
	sort.Strings(c.Responses)
	if len(c.Added)+len(c.Removed)+len(c.Responses) == 0 {
		return c, false
	}
	c.Before, c.After = len(a), len(b)
	return c, true
}

func sameJSON(a, b any) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return string(x) == string(y)
}

// Lacks reports whether is has fewer guests at some address of was, which
// means that someone who was on the event is not listed any more.
func Lacks(was, is []Attendee) bool {
	n := map[string]int{}
	for _, a := range is {
		n[strings.ToLower(a.Email)]++
	}
	for _, a := range was {
		key := strings.ToLower(a.Email)
		if n[key] == 0 {
			return true
		}
		n[key]--
	}
	return false
}

// ContentHash fingerprints what people care about in an event: not the
// provider's bookkeeping (update time, sequence, ETag, links). Two versions
// with the same hash are the same for change detection, so a provider
// touching metadata does not produce an "updated" event.
func ContentHash(e *Event) string {
	if e == nil {
		return ""
	}
	c := e.Clone()
	c.Created, c.Updated, c.Sequence, c.URL, c.ProviderID = time.Time{}, time.Time{}, 0, "", ""
	c.Title, c.Description, c.Location = Lines(c.Title), Lines(c.Description), Lines(c.Location)
	sort.SliceStable(c.Attendees, func(i, j int) bool {
		return strings.ToLower(c.Attendees[i].Email) < strings.ToLower(c.Attendees[j].Email)
	})
	c.Visibility = norm(c.Visibility, VisibilityDefault)
	c.Transparency = norm(c.Transparency, Opaque)
	raw, _ := json.Marshal(c)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:16])
}

// ChangeKind classifies a change for published events: "created",
// "deleted", "cancelled", "rescheduled" or "updated".
func ChangeKind(before, after *Event, changes []FieldChange) string {
	switch {
	case before == nil:
		return "created"
	case after == nil:
		return "deleted"
	case after.Status == StatusCancelled && before.Status != StatusCancelled:
		return "cancelled"
	}
	for _, c := range changes {
		if c.Field == FieldStart || c.Field == FieldEnd {
			return "rescheduled"
		}
	}
	return "updated"
}

// FieldNames lists the fields of changes.
func FieldNames(changes []FieldChange) []string {
	out := make([]string, 0, len(changes))
	for _, c := range changes {
		out = append(out, c.Field)
	}
	return out
}
