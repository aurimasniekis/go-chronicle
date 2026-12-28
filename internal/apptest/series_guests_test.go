package apptest_test

import (
	"cmp"
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-ical"
)

const (
	owner    = "me@example.com"
	ownerDAV = "other@example.com"
)

// guestSeries is a series of four with guests of whom Chronicle models only a
// part, its third occurrence moved and renamed.
func guestSeries(t *testing.T, provider string) *series {
	t.Helper()
	k := seriesKinds[0]
	s := invited(t, provider, k, thirdMoved)
	if provider == "Google" {
		g := s.google.events
		g.set(func() {
			for _, e := range g.calendars[firstGoogle] {
				e["attendees"] = []any{
					map[string]any{"email": owner, "self": true, "responseStatus": "needsAction", "comment": "maybe late", "additionalGuests": 2},
					map[string]any{"email": "boss@example.com", "organizer": true, "responseStatus": "accepted", "comment": "see you"},
					map[string]any{"email": "ann@example.com", "displayName": "Ann", "responseStatus": "tentative", "additionalGuests": 1},
					map[string]any{"email": "opt@example.com", "optional": true, "responseStatus": "declined", "comment": "away"},
					map[string]any{"email": "room@example.com", "resource": true, "responseStatus": "accepted"},
					map[string]any{"email": "guest@example.com", "optional": true, "comment": "late", "responseStatus": "needsAction"},
				}
			}
		})
	} else {
		const guests = "ATTENDEE;PARTSTAT=NEEDS-ACTION;X-NOTE=mine:mailto:" + ownerDAV + "\r\n" +
			"ATTENDEE;CN=Boss;PARTSTAT=ACCEPTED;ROLE=CHAIR:mailto:boss@example.com\r\n" +
			"ATTENDEE;CN=Dele;DELEGATED-TO=\"mailto:sub@example.com\";PARTSTAT=DELEGATED;ROLE=NON-PARTICIPANT:mailto:dele@example.com\r\n" +
			"ATTENDEE;DELEGATED-FROM=\"mailto:dele@example.com\";PARTSTAT=TENTATIVE:mailto:sub@example.com\r\n" +
			"ATTENDEE;PARTSTAT=DECLINED;ROLE=OPT-PARTICIPANT;X-NUM-GUESTS=2:mailto:opt@example.com\r\n" +
			// Guests without an address of their own.
			"ATTENDEE;CN=Ann;PARTSTAT=ACCEPTED;ROLE=CHAIR:mailto:nomail@invalid\r\n" +
			"ATTENDEE;CN=Bob;PARTSTAT=DECLINED:mailto:nomail@invalid\r\n"
		st, body := dav(t, "GET", s.at("meeting"), "", nil)
		if st != http.StatusOK {
			t.Fatalf("GET: %d %s", st, body)
		}
		body = strings.ReplaceAll(body, "\r\n ", "")
		var out strings.Builder
		for line := range strings.SplitSeq(body, "\r\n") {
			switch {
			case strings.HasPrefix(line, "ATTENDEE"):
				out.WriteString(guests)
			case line != "":
				out.WriteString(line + "\r\n")
			}
		}
		if st, b := dav(t, "PUT", s.at("meeting"), out.String(), map[string]string{"Content-Type": "text/calendar"}); st/100 != 2 {
			t.Fatalf("PUT: %d %s", st, b)
		}
	}
	s.sync(0)
	return s
}

// guests is every guest entry the provider holds, by component ("series" or
// the key of an occurrence) and address, and the sequence of each component.
// Entries that share an address are one per line.
func (s *series) guests() (guests map[string]map[string]string, sequence map[string]string) {
	s.t.Helper()
	guests, sequence = map[string]map[string]string{}, map[string]string{}
	if s.provider == "Google" {
		g := s.google.events
		g.set(func() {
			for id, e := range g.calendars[firstGoogle] {
				_, key, ok := strings.Cut(id, "_")
				if !ok {
					key = "series"
				}
				guests[key] = map[string]string{}
				list, _ := e["attendees"].([]any)
				for _, a := range list {
					v := maps.Clone(a.(map[string]any))
					email := v["email"].(string)
					b, _ := json.Marshal(v)
					guests[key][email] = string(b)
				}
			}
		})
		return guests, sequence
	}
	st, body := dav(s.t, "GET", s.at("meeting"), "", nil)
	if st != http.StatusOK {
		s.t.Fatalf("GET: %d %s", st, body)
	}
	cal, err := ical.NewDecoder(strings.NewReader(body)).Decode()
	if err != nil {
		s.t.Fatal(err)
	}
	for _, c := range cal.Children {
		if c.Name != ical.CompEvent {
			continue
		}
		key := "series"
		if r := c.Props.Get(ical.PropRecurrenceID); r != nil {
			key = r.Value
		}
		if p := c.Props.Get(ical.PropSequence); p != nil {
			sequence[key] = p.Value
		}
		guests[key] = map[string]string{}
		for _, a := range c.Props.Values(ical.PropAttendee) {
			var parts []string
			for _, name := range slices.Sorted(maps.Keys(a.Params)) {
				parts = append(parts, name+"="+strings.Join(a.Params[name], ","))
			}
			email := strings.TrimPrefix(a.Value, "mailto:")
			if guests[key][email] != "" {
				guests[key][email] += "\n"
			}
			guests[key][email] += strings.Join(parts, ";")
		}
	}
	return guests, sequence
}

func wantGuests(t *testing.T, got, want map[string]map[string]string) {
	t.Helper()
	g, _ := json.MarshalIndent(got, "", "  ")
	w, _ := json.MarshalIndent(want, "", "  ")
	if string(g) != string(w) {
		t.Errorf("the guests are\n%s\nwant\n%s", g, w)
	}
}

// accept is what a response of the owner changes in their entry.
func accept(provider, entry string) string {
	if provider == "Google" {
		return strings.Replace(entry, `"responseStatus":"needsAction"`, `"responseStatus":"accepted"`, 1)
	}
	return strings.Replace(entry, "PARTSTAT=NEEDS-ACTION", "PARTSTAT=ACCEPTED", 1)
}

// A response leaves every guest's entry as it is but for the owner's answer.
func TestResponseLeavesTheGuests(t *testing.T) {
	for provider := range providers {
		for _, tc := range []struct {
			name, scope string
			n           int
			// component changed: "" is the series.
			occurrence bool
		}{
			{"entire series", "entire_series", 1, false},
			{"an occurrence", "this_occurrence", 1, true},
			{"a changed occurrence", "this_occurrence", 2, true},
		} {
			t.Run(provider+"/"+tc.name, func(t *testing.T) {
				s := guestSeries(t, provider)
				k := seriesKinds[0]
				key := k.key(k.starts(t)[tc.n])
				want, sequence := s.guests()
				component := "series"
				if tc.occurrence {
					component = key
				}
				if want[component] == nil {
					want[component] = maps.Clone(want["series"])
				}
				me := owner
				if provider == "CalDAV" {
					me = ownerDAV
				}
				changed := accept(provider, want[component][me])
				if changed == want[component][me] {
					t.Fatalf("set up %v", want)
				}
				want[component][me] = changed
				s.apply(s.on("respond", key, tc.scope, nil))
				got, after := s.guests()
				wantGuests(t, got, want)
				if provider == "Google" {
					// The whole list goes back.
					g := s.google.events
					g.set(func() {
						last := g.patched[len(g.patched)-1]
						if strings.Contains(last, "attendeesOmitted") || !strings.Contains(last, "room@example.com") {
							t.Errorf("sent %s", last)
						}
					})
				}
				// Only the organizer raises the sequence.
				if provider == "CalDAV" && after[component] != cmp.Or(sequence[component], sequence["series"], "0") {
					t.Errorf("sequence %v, was %v", after, sequence)
				}
			})
		}
	}
}

// An update that does not name the guests neither changes nor sends them.
func TestUpdateLeavesTheGuests(t *testing.T) {
	for provider := range providers {
		for _, scope := range []string{"entire_series", "this_occurrence"} {
			t.Run(provider+"/"+scope, func(t *testing.T) {
				s := guestSeries(t, provider)
				k := seriesKinds[0]
				key := k.key(k.starts(t)[1])
				want, _ := s.guests()
				if scope == "this_occurrence" {
					want[key] = maps.Clone(want["series"])
				}
				s.apply(s.on("update", key, scope, map[string]any{"title": "Renamed"}))
				got, _ := s.guests()
				// The fake Google makes an occurrence a copy of its series.
				wantGuests(t, got, want)
				if provider == "Google" {
					g := s.google.events
					g.set(func() {
						for _, body := range g.patched {
							if strings.Contains(body, "attendees") {
								t.Errorf("sent %s", body)
							}
						}
					})
				}
			})
		}
	}
}

// An update that adds and removes a guest keeps the others' entries, also when
// the new list names them by address only.
func TestUpdateOfTheGuestListKeepsTheOthers(t *testing.T) {
	for provider := range providers {
		t.Run(provider, func(t *testing.T) {
			s := guestSeries(t, provider)
			k := seriesKinds[0]
			want, _ := s.guests()
			removed, me := "ann@example.com", owner
			if provider == "CalDAV" {
				removed, me = "sub@example.com", ownerDAV
			}
			var list []any
			for email := range want["series"] {
				if email != removed {
					list = append(list, map[string]any{"email": email, "optional": email == "opt@example.com" || email == "guest@example.com"})
				}
			}
			if provider == "CalDAV" {
				list = append(list, map[string]any{"email": "nomail@invalid"})
			}
			list = append(list, map[string]any{"email": "new@example.com"}, map[string]any{"email": "New@Example.com"})
			s.apply(s.on("update", k.key(k.starts(t)[1]), "entire_series", map[string]any{"attendees": list}))
			got, _ := s.guests()
			added := got["series"]["new@example.com"]
			if added == "" || got["series"][me] == "" {
				t.Fatalf("the guests are %v", got["series"])
			}
			delete(want["series"], removed)
			want["series"]["new@example.com"] = added
			wantGuests(t, got, want)
		})
	}
}

// A response after which a guest is missing is applied with a message that
// names the event, also when the answer of the write was lost. Guests Google
// leaves out of what it shows are not sent back as the whole list.
func TestResponseThatLosesGuests(t *testing.T) {
	s := guestSeries(t, "Google")
	k := seriesKinds[0]
	g := s.google.events
	all, _ := s.guests()
	for _, tc := range []struct {
		name, scope string
		n           int
		// lost: the write is made and its answer lost. omitted: Google says
		// that it left guests out, so the owner's entry goes alone.
		lost, omitted bool
	}{
		{"an occurrence", "this_occurrence", 1, false, false},
		{"a changed occurrence, answer lost", "this_occurrence", 2, true, false},
		{"an occurrence never changed, answer lost", "this_occurrence", 3, true, false},
		{"the entire series, answer lost", "entire_series", 0, true, false},
		{"guests omitted", "this_occurrence", 1, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// The guests are back.
			g.set(func() {
				for id, e := range g.calendars[firstGoogle] {
					_, key, ok := strings.Cut(id, "_")
					if !ok {
						key = "series"
					}
					if all[key] == nil {
						key = "series"
					}
					var list []any
					for _, v := range all[key] {
						var a map[string]any
						_ = json.Unmarshal([]byte(v), &a)
						list = append(list, a)
					}
					e["attendees"], e["etag"] = list, "\"restored "+tc.name+"\""
					delete(e, "attendeesOmitted")
					if tc.omitted {
						e["attendeesOmitted"] = true
					}
				}
				g.drops = !tc.omitted
				g.made = true
				if tc.lost {
					g.lose = http.MethodPatch
				}
			})
			s.sync(0)
			got := s.http(s.agent(), s.on("respond", k.key(k.starts(t)[tc.n]), tc.scope, nil)).change(t)
			g.set(func() { g.lose = "" })
			if tc.lost {
				if got.Outcome != "applying" {
					t.Fatalf("%+v", got)
				}
				s.settle(got.Proposal.ID)
			}
			p := s.stored(got.Proposal.ID)
			if p.Status != "applied" {
				t.Fatalf("%+v", p)
			}
			warned := strings.Contains(p.LastError, "check the guest list of event "+s.event)
			if warned == tc.omitted || strings.Contains(p.LastError, "@") {
				t.Errorf("the message is %q", p.LastError)
			}
			if !tc.lost && !tc.omitted && !strings.Contains(got.Message, p.LastError) {
				t.Errorf("answered %+v", got)
			}
			if tc.omitted {
				g.set(func() {
					last := g.patched[len(g.patched)-1]
					if !strings.Contains(last, "attendeesOmitted") || strings.Contains(last, "room@example.com") {
						t.Errorf("sent %s", last)
					}
				})
			}
		})
	}
}

// lookAtWaiting runs the background work until it has ended the waiting change.
func (s *series) lookAtWaiting(id string) {
	s.t.Helper()
	ctx, cancel := context.WithCancel(s.t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = s.Proposals.Run(ctx)
	}()
	defer func() {
		cancel()
		<-done
	}()
	for range 500 {
		if s.stored(id).Status != "pending" {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// master is the stored start of the series and its title.
func (s *series) master() (start time.Time, title string) {
	s.t.Helper()
	s.sync(0)
	var data string
	if err := s.Store.Read().QueryRowContext(s.t.Context(), `SELECT data FROM calendar_events WHERE id = ?`, s.event).Scan(&data); err != nil {
		s.t.Fatal(err)
	}
	var ev struct {
		Title string
		Start struct {
			Date     string
			DateTime time.Time `json:"date_time"`
		}
	}
	if err := json.Unmarshal([]byte(data), &ev); err != nil {
		s.t.Fatal(err)
	}
	if ev.Start.Date != "" {
		at, err := time.Parse(time.DateOnly, ev.Start.Date)
		if err != nil {
			s.t.Fatal(err)
		}
		return at, ev.Title
	}
	return ev.Start.DateTime, ev.Title
}

// A new time of a changed occurrence, or of one after the change to summer
// time, moves the series by as much.
func TestEntireSeriesMovedByAnOccurrence(t *testing.T) {
	for provider := range providers {
		for _, p := range []pick{changedOne.of(zoned), changedOne.of(allDay), {zoned, "after summer time", 3}} {
			t.Run(provider+"/"+p.String(), func(t *testing.T) {
				k, occ := p.k, p
				s := invited(t, provider, k, thirdMoved)
				at := k.starts(t)[occ.n]
				from := at
				if occ.n == 2 {
					from = k.moved(at)
				}
				later, step := from.Add(time.Hour), func(v time.Time) time.Time { return v.Add(time.Hour) }
				start := map[string]any{"date_time": later.Format(time.RFC3339), "time_zone": k.zone}
				if k.allDay {
					later, step = from.AddDate(0, 0, 1), func(v time.Time) time.Time { return v.AddDate(0, 0, 1) }
					start = map[string]any{"date": later.Format(time.DateOnly)}
				}
				s.apply(s.on("update", k.key(at), "entire_series", map[string]any{"start": start}))
				got, title := s.master()
				if want := step(k.starts(t)[0]); !got.Equal(want) || title != "Meeting" {
					t.Errorf("the series starts %s as %q, want %s", got, title, want)
				}
			})
		}
	}
}

// From a changed occurrence on, the new part of the series has the series'
// title and time, and what the update asks for.
func TestUpdateFromAChangedOccurrenceOn(t *testing.T) {
	for provider := range providers {
		for _, k := range []kindOfSeries{zoned, allDay} {
			t.Run(provider+"/"+k.name, func(t *testing.T) {
				s := invited(t, provider, k, thirdMoved)
				want := s.occurrences()
				original := k.starts(t)[2]
				for i := 2; i < 4; i++ {
					at := k.starts(t)[i]
					want[i] = shown{Start: at.UTC().Format(time.RFC3339), End: k.end(at).UTC().Format(time.RFC3339),
						Title: "Meeting", Description: "Notes", Response: want[0].Response}
				}
				s.policy(0, "approval_required")
				propose := func() string {
					return s.http(s.agent(), s.on("update", k.key(original), "this_and_future", map[string]any{"description": "Notes"})).change(t).Proposal.ID
				}
				// One that waits as Chronicle stored it when it planned such an
				// update from the changed occurrence is not written, whether
				// it is found while it waits or when it is approved.
				old, writes := propose(), s.writes()
				s.plannedFromTheOccurrence(old)
				if k.allDay {
					s.lookAtWaiting(old)
				} else {
					path := "/api/v1/proposals/" + old
					s.admin.Want(http.StatusOK, "POST", path+"/approve", map[string]any{}, nil, s.etag(path))
				}
				if got := s.stored(old); got.Status != "stale" || !strings.Contains(got.LastError, "propose it again") || s.writes() != writes {
					t.Errorf("the old one: %+v", got)
				}
				// A new one is applied, also edited, after a restart and a
				// sync that changed nothing.
				id := propose()
				s.Restart()
				s.sync(0)
				var p struct {
					Proposed struct {
						Title string
						Start struct {
							Date     string
							DateTime time.Time `json:"date_time"`
						}
					}
				}
				path := "/api/v1/proposals/" + id
				s.admin.Want(http.StatusOK, "GET", path, nil, &p)
				previewed := p.Proposed.Start.DateTime
				if k.allDay {
					previewed, _ = time.Parse(time.DateOnly, p.Proposed.Start.Date)
				}
				if p.Proposed.Title != "Meeting" || !previewed.Equal(original) {
					t.Errorf("the preview is %+v", p.Proposed)
				}
				if k.allDay {
					edit := map[string]any{"patch": map[string]any{"location": "Room"}}
					s.admin.Want(http.StatusOK, "POST", path+"/edit-approve", edit, nil, s.etag(path))
				} else {
					s.admin.Want(http.StatusOK, "POST", path+"/approve", map[string]any{}, nil, s.etag(path))
				}
				if got := s.stored(id); got.Status != "applied" {
					t.Fatalf("%+v", got)
				}
				got := s.occurrences()
				if provider == "Google" {
					// The fake keeps the changed occurrence of the ended series.
					old := k.moved(original).UTC().Format(time.RFC3339)
					got = slices.DeleteFunc(got, func(o shown) bool { return o.Start == old && o.Title == "Changed" })
				}
				wantOccurrences(t, got, want)
			})
		}
	}
}

// plannedFromTheOccurrence makes a stored update what Chronicle stored when it
// planned such an update from the named occurrence: its original and proposed
// event have that occurrence's title.
func (s *series) plannedFromTheOccurrence(id string) {
	s.t.Helper()
	s.sqlDo(`UPDATE proposals SET original = json_set(original, '$.title', 'Changed'),
		proposed = json_set(proposed, '$.event.title', 'Changed') WHERE id = ?`, id)
}

// Such an update that still waits is not written; one planned from the series
// is, also after a restart.
func TestStoredUpdateOfTheSeriesFromAnOccurrence(t *testing.T) {
	for provider := range providers {
		for _, old := range []bool{true, false} {
			name := map[bool]string{true: "from the occurrence", false: "from the series"}[old]
			t.Run(provider+"/"+name, func(t *testing.T) {
				k := seriesKinds[1]
				s := invited(t, provider, k, thirdMoved)
				want, writes := s.occurrences(), s.writes()
				s.policy(0, "approval_required")
				id := s.http(s.agent(), s.on("update", k.key(k.starts(t)[2]), "entire_series", map[string]any{"description": "Notes"})).change(t).Proposal.ID
				if old {
					s.plannedFromTheOccurrence(id)
				}
				s.Restart()
				p := "/api/v1/proposals/" + id
				s.admin.Want(http.StatusOK, "POST", p+"/approve", map[string]any{}, nil, s.etag(p))
				got := s.stored(id)
				if old {
					if got.Status != "stale" || !strings.Contains(got.LastError, "propose it again") || s.writes() != writes {
						t.Errorf("%+v", got)
					}
				} else {
					if got.Status != "applied" {
						t.Errorf("%+v", got)
					}
					for i := range want {
						if i != 2 {
							want[i].Description = "Notes"
						}
					}
				}
				wantOccurrences(t, s.occurrences(), want)
			})
		}
	}
}
