package proposals

import (
	"errors"
	"testing"

	"github.com/aurimasniekis/go-chronicle/internal/calendar"
	"github.com/aurimasniekis/go-chronicle/internal/provider"
)

func TestNeutral(t *testing.T) {
	guests := unseen{hidden: []string{calendar.FieldAttendees}}
	private := unseen{private: true}
	refusal := provider.Errorf(provider.KindConflict, "%s", provider.NotInvited).Error()
	split := "calendar: a series with more than one RRULE cannot be split"
	for name, c := range map[string]struct {
		u     unseen
		asked []string
		msg   string
		want  string
	}{
		"a provider's refusal":      {u: guests, msg: "the event changed at the provider: " + refusal, want: cannotBeMade},
		"an address with quotes":    {u: guests, msg: sharedAddress(`a"; b@example.com`).Error(), want: cannotBeMade},
		"what else a reason says":   {u: guests, msg: sharedAddress("a@example.com").Error() + "; the event is still in work", want: cannotBeMade + "; the event is still in work"},
		"a warning of an earlier":   {u: guests, msg: "an earlier attempt: " + guestsGone + ": check the guest list of event evt_1 in work; the event may be in work", want: "an earlier attempt: " + checkByHand + "; the event may be in work"},
		"a rule of a private event": {u: private, msg: split, want: cannotBeMade},
		"a rule the client sees":    {u: guests, msg: split, want: split},
		"a rule the client gave":    {u: private, asked: []string{calendar.FieldRecurrence}, msg: "recurrence: unknown", want: "recurrence: unknown"},
		"nothing about a field":     {u: private, msg: errors.New("the event changed after the proposal was made").Error(), want: "the event changed after the proposal was made"},
	} {
		if got := c.u.neutral(c.msg, c.asked); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}
