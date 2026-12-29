package apptest_test

import (
	"net/http"
	"net/url"
	"slices"
	"testing"
	"time"
)

// check_conflicts leaves out only the event that ignore names: a value that
// names no event leaves out nothing, and a changed occurrence is left out by
// its own event ID.
func TestCheckConflictsIgnore(t *testing.T) {
	k := seriesKinds[0]
	for _, provider := range []string{"Google", "CalDAV"} {
		t.Run(provider, func(t *testing.T) {
			s := invited(t, provider, k, true)
			var override string
			if err := s.Store.Read().QueryRowContext(t.Context(), `SELECT id FROM calendar_events WHERE calendar_id = ? AND recurrence_id != ''`,
				s.calendars[0]).Scan(&override); err != nil {
				t.Fatal(err)
			}
			at := k.starts(t)
			moved := k.moved(at[2])
			starts := func(ignore string) []time.Time {
				t.Helper()
				q := url.Values{
					"start":  {at[0].Add(-time.Hour).UTC().Format(time.RFC3339)},
					"end":    {at[3].Add(7 * 24 * time.Hour).UTC().Format(time.RFC3339)},
					"ignore": {ignore},
				}
				var out struct {
					Conflicts []struct {
						StartAt time.Time `json:"start_at"`
					} `json:"conflicts"`
				}
				s.WithToken(s.agent().token).Want(http.StatusOK, "GET", "/agent/v1/availability/conflicts?"+q.Encode(), nil, &out)
				got := []time.Time{}
				for _, c := range out.Conflicts {
					got = append(got, c.StartAt)
				}
				return got
			}
			has := func(got []time.Time, want time.Time) bool { return slices.ContainsFunc(got, want.Equal) }

			if got := starts(":x"); !has(got, at[0]) || !has(got, at[1]) || !has(got, at[3]) || !has(got, moved) {
				t.Errorf("ignore \":x\" leaves out the busy events: got %v, want %v, %v, %v and %v", got, at[0], at[1], moved, at[3])
			}
			got := starts(override)
			if has(got, moved) {
				t.Errorf("the changed occurrence is listed as a conflict with itself: %v", got)
			}
			if !has(got, at[0]) || !has(got, at[1]) || !has(got, at[3]) {
				t.Errorf("ignore of the changed occurrence's event ID leaves out the others: got %v", got)
			}
		})
	}
}
