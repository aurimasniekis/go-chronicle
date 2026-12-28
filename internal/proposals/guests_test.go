package proposals

import (
	"slices"
	"testing"

	"github.com/aurimasniekis/go-chronicle/internal/calendar"
)

func TestGuests(t *testing.T) {
	yes, no := true, false
	ann := calendar.Attendee{Email: "room@example.com", Name: "Ann", Response: calendar.ResponseAccepted}
	bob := calendar.Attendee{Email: "room@example.com", Name: "Bob", Optional: true}
	eve := calendar.Attendee{Email: "eve@example.com", Name: "Eve", Optional: true}
	optional := func(a calendar.Attendee, v bool) calendar.Attendee { a.Optional = v; return a }
	shared, address := []calendar.Attendee{ann, bob}, Guest{Email: "room@example.com"}
	for name, tc := range map[string]struct {
		now  []calendar.Attendee
		list []Guest
		want []calendar.Attendee // nil: refused
	}{
		"by address only":         {[]calendar.Attendee{eve}, []Guest{{Email: "Eve@example.com"}}, []calendar.Attendee{eve}},
		"made required":           {[]calendar.Attendee{eve}, []Guest{{Email: eve.Email, Optional: &no}}, []calendar.Attendee{optional(eve, false)}},
		"shared, as they are":     {shared, []Guest{{Email: ann.Email, Name: "Ann"}, {Email: bob.Email, Name: "Bob"}}, shared},
		"shared, reordered":       {shared, []Guest{{Email: bob.Email, Name: "Bob", Optional: &yes}, {Email: ann.Email, Name: "Ann"}}, shared},
		"shared, both unnamed":    {shared, []Guest{address, address}, shared},
		"shared, told by role":    {shared, []Guest{address, {Email: ann.Email, Optional: &yes}}, shared},
		"shared, another changes": {[]calendar.Attendee{ann, bob, eve}, []Guest{address, address}, shared},
		"shared, one removed":     {shared, []Guest{{Email: bob.Email, Name: "Bob"}}, nil},
		"shared, one unnamed":     {shared, []Guest{address}, nil},
		"shared, all removed":     {shared, []Guest{}, nil},
		"shared, one added":       {shared, []Guest{address, address, address}, nil},
		"shared, made optional":   {shared, []Guest{{Email: ann.Email, Name: "Ann", Optional: &yes}, {Email: bob.Email, Name: "Bob"}}, nil},
		"shared, one twice":       {shared, []Guest{{Email: ann.Email, Name: "Ann"}, {Email: ann.Email, Name: "Ann"}}, nil},
		"shared, other name":      {shared, []Guest{{Email: ann.Email, Name: "Cid"}, address}, nil},
		"one name, two roles":     {[]calendar.Attendee{ann, optional(ann, true)}, []Guest{{Email: ann.Email, Name: "Ann"}}, nil},
		"a new one twice":         {nil, []Guest{{Email: "new@example.com", Optional: &yes}, {Email: "New@example.com"}}, []calendar.Attendee{{Email: "new@example.com", Optional: true}}},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := guests(tc.now, tc.list)
			if (err != nil) != (tc.want == nil) || err == nil && !slices.Equal(got, tc.want) {
				t.Errorf("got %+v, %v; want %+v", got, err, tc.want)
			}
		})
	}
}

func TestValidateGuestAddresses(t *testing.T) {
	at := calendar.EventTime{Date: "2026-03-12"}
	event := func(emails ...string) *calendar.Event {
		ev := &calendar.Event{Title: "Planning", Start: at, End: at}
		for _, e := range emails {
			ev.Attendees = append(ev.Attendees, calendar.Attendee{Email: e})
		}
		return ev
	}
	on := event("invalid:nomail", "eve@example.com")
	if err := validateEvent(event("Invalid:nomail", "new@example.com"), nil, on); err != nil {
		t.Errorf("with a guest who is there: %v", err)
	}
	if err := validateEvent(event("invalid:other"), on); err == nil {
		t.Error("a new guest without an address was accepted")
	}
	if err := validateEvent(event("invalid:nomail")); err == nil {
		t.Error("a create with a guest without an address was accepted")
	}
}
