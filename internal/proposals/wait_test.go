package proposals

import (
	"errors"
	"testing"

	"github.com/aurimasniekis/go-chronicle/internal/calendar"
	"github.com/aurimasniekis/go-chronicle/internal/provider"
)

func TestSameEvent(t *testing.T) {
	change := func(id, cal, target, event, uid string) Proposal {
		p := Proposal{ID: id, CalendarID: cal, TargetID: target, EventID: event}
		if uid != "" {
			p.Original = &calendar.Event{UID: uid}
		}
		return p
	}
	move := change("p1", "a", "b", "e1", "x@test")
	for name, tc := range map[string]struct {
		p, q Proposal
		want bool
	}{
		"the same event":                    {change("p2", "a", "", "e1", "x@test"), move, true},
		"an occurrence stored on its own":   {change("p2", "a", "", "e2", "x@test"), move, true},
		"another event":                     {change("p2", "a", "", "e3", "y@test"), move, false},
		"the copy with its UID":             {change("p2", "b", "", "e4", "x@test"), move, true},
		"the copy with a UID of its own":    {change("p2", "b", "", "e4", NewID("p1")+"@example.com"), move, true},
		"the event in a calendar elsewhere": {change("p2", "c", "", "e5", "x@test"), move, false},
		"a create":                          {change("p2", "a", "", "", ""), move, false},
		"two creates":                       {change("p2", "a", "", "", ""), change("p3", "a", "", "", ""), false},
		"a move to that calendar":           {change("p2", "c", "a", "e5", "x@test"), move, true},
	} {
		if sameEvent(tc.p, tc.q) != tc.want || sameEvent(tc.q, tc.p) != tc.want {
			t.Errorf("%s: want %t", name, tc.want)
		}
	}
}

func TestUnsent(t *testing.T) {
	for name, tc := range map[string]struct {
		err  error
		want bool
	}{
		"no connection to the account":  {notSent(errors.New("no such account")), true},
		"the request cannot be made":    {provider.Errorf(provider.KindInvalid, "no such occurrence"), true},
		"the answer was lost":           {&provider.Error{Kind: provider.KindTransient, Uncertain: true}, false},
		"the provider answered":         {provider.FromStatus(502, "", nil), false},
		"another error after the start": {errors.New("closed"), false},
	} {
		if unsent(tc.err) != tc.want {
			t.Errorf("%s: want %t", name, tc.want)
		}
	}
}
