package apptest_test

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"regexp"
	"strings"
	"testing"

	gcfg "github.com/aurimasniekis/go-chronicle/internal/config"
)

// publishedSink is an agency whose first calendar publishes at a privacy
// setting to Pulse and to a webhook that takes all there is.
type publishedSink struct {
	*series
	t    *testing.T
	seen int
	// noEvents: the calendar does not publish its own events.
	noEvents bool
	// edits numbers the changes made in the calendar app.
	edits int
}

// publishingPrivate puts an invented private event, or a private series of four
// whose third occurrence is open and changed on its own, in the first calendar.
// Every text of what is private holds SECRET.
func publishingPrivate(t *testing.T, provider, setting string, recurring bool) (*publishedSink, string) {
	t.Helper()
	s := &series{agency: newAgency(t, provider, func(c *gcfg.Config) { c.Pulse.URL = "nats://127.0.0.1:1" }), provider: provider}
	k := seriesKinds[0]
	at := k.starts(t)
	const rule = "RRULE:FREQ=WEEKLY;COUNT=4"
	if provider == "Google" {
		g := s.google.events
		g.set(func() {
			master := g.calendars[firstGoogle]["meeting"]
			master["summary"], master["location"], master["visibility"] = "SECRET title", "SECRET place", "private"
			master["start"], master["end"], master["etag"] = k.google(at[0]), k.google(k.end(at[0])), "\"private\""
			if recurring {
				master["recurrence"] = []any{rule}
				o := maps.Clone(master)
				delete(o, "recurrence")
				o["id"], o["recurringEventId"] = "meeting_"+k.key(at[2]), "meeting"
				o["summary"], o["location"], o["visibility"] = "Open occurrence", "open place", "public"
				o["originalStartTime"] = k.google(at[2])
				o["start"], o["end"] = k.google(k.moved(at[2])), k.google(k.end(k.moved(at[2])))
				g.calendars[firstGoogle]["meeting_"+k.key(at[2])] = o
			}
		})
	} else {
		body := "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:-//test//EN\r\nBEGIN:VEVENT\r\nUID:meeting@test\r\nDTSTAMP:20260101T000000Z\r\n" +
			k.ics("DTSTART", at[0]) + "\r\n" + k.ics("DTEND", k.end(at[0])) + "\r\nSUMMARY:SECRET title\r\nLOCATION:SECRET place\r\nCLASS:PRIVATE\r\n"
		if recurring {
			body += rule + "\r\nEND:VEVENT\r\nBEGIN:VEVENT\r\nUID:meeting@test\r\nDTSTAMP:20260101T000000Z\r\n" + k.ics("RECURRENCE-ID", at[2]) + "\r\n" +
				k.ics("DTSTART", k.moved(at[2])) + "\r\n" + k.ics("DTEND", k.end(k.moved(at[2]))) + "\r\nSUMMARY:Open occurrence\r\nLOCATION:open place\r\nCLASS:PUBLIC\r\n"
		}
		if st, b := dav(t, "PUT", s.at("meeting"), body+"END:VEVENT\r\nEND:VCALENDAR\r\n", map[string]string{"Content-Type": "text/calendar"}); st/100 != 2 {
			t.Fatalf("PUT: %d %s", st, b)
		}
	}
	s.sync(0)
	if err := s.Store.Read().QueryRowContext(t.Context(), `SELECT id FROM calendar_events WHERE calendar_id = ? AND recurrence_id = ''`,
		s.calendars[0]).Scan(&s.event); err != nil {
		t.Fatal(err)
	}
	level := setting
	if setting == "not publishing" {
		level = "basic"
	}
	s.configure(s.calendars[0], map[string]any{"publishing": map[string]any{"enabled": setting != "not publishing", "privacy": level,
		"events": []string{}, "notifications": map[string]any{"offsets_minutes": []int{}, "at_start": false, "at_end": false}}})
	h := hook("all", true)
	h["privacy"] = "full"
	s.create("/api/v1/webhooks", h)
	s.policy(0, "approval_required")
	p := &publishedSink{series: s, t: t, noEvents: setting == "not publishing"}
	p.seen = s.count("published_events")
	return p, k.key(at[2])
}

// ask makes a change that waits for approval and returns its path.
func (p *publishedSink) ask(c agentCall) string {
	p.t.Helper()
	got := p.http(p.agent(), c)
	var asked change
	if err := json.Unmarshal([]byte(got.body), &asked); err != nil || asked.Proposal.Status != "pending" {
		p.t.Fatalf("%d %s", got.status, got.body)
	}
	return "/api/v1/proposals/" + asked.Proposal.ID
}

func (p *publishedSink) decide(path, action string, body map[string]any, status string) {
	p.t.Helper()
	p.admin.Want(http.StatusOK, "POST", path+"/"+action, body, nil, p.etag(path))
	if got := p.stored(strings.TrimPrefix(path, "/api/v1/proposals/")); got.Status != status {
		p.t.Fatalf("%s: %s %s", action, got.Status, got.LastError)
	}
}

// inApp is a change in the calendar app: the visibility of the event and of
// its occurrence changed on its own, where it has one, and the event's title
// ("": as it is).
func (p *publishedSink) inApp(event, occurrence, title string) {
	p.t.Helper()
	if p.provider == "Google" {
		g := p.google.events
		g.set(func() {
			p.edits++
			for id, o := range g.calendars[firstGoogle] {
				visibility := event
				if o["recurringEventId"] == "meeting" {
					visibility = occurrence
				} else if id != "meeting" {
					continue
				} else if title != "" {
					o["summary"] = title
				}
				o["visibility"], o["etag"] = visibility, fmt.Sprintf("\"app-%d\"", p.edits)
			}
		})
	} else {
		st, body := dav(p.t, "GET", p.at("meeting"), "", nil)
		if st/100 != 2 {
			p.t.Fatalf("GET: %d %s", st, body)
		}
		parts := strings.Split(body, "BEGIN:VEVENT")
		for i := 1; i < len(parts); i++ {
			visibility := event
			if strings.Contains(parts[i], "RECURRENCE-ID") {
				visibility = occurrence
			} else if title != "" {
				parts[i] = regexp.MustCompile(`SUMMARY:[^\r\n]*`).ReplaceAllString(parts[i], "SUMMARY:"+title)
			}
			parts[i] = regexp.MustCompile(`CLASS:[A-Z]+`).ReplaceAllString(parts[i], "CLASS:"+strings.ToUpper(visibility))
		}
		if st, b := dav(p.t, "PUT", p.at("meeting"), strings.Join(parts, "BEGIN:VEVENT"), map[string]string{"Content-Type": "text/calendar"}); st/100 != 2 {
			p.t.Fatalf("PUT: %d %s", st, b)
		}
	}
	p.sync(0)
	p.seen = p.count("published_events")
}

// titles are those a webhook was told of a proposal.
type titles struct{ Original, Proposed struct{ Title string } }

// published holds what went out since the last look against what may not: held
// while the change is not applied, and never once it is. It returns the titles
// that the webhook was told of proposals, by type.
func (p *publishedSink) published(held, never []string) map[string]titles {
	p.t.Helper()
	r, err := p.Store.Read().QueryContext(p.t.Context(), `SELECT e.type, e.summary, COALESCE(CAST(o.payload AS TEXT), ''), COALESCE(CAST(d.payload AS TEXT), '')
		FROM published_events e LEFT JOIN event_outbox o ON o.id = e.id LEFT JOIN webhook_deliveries d ON d.event_id = e.id
		ORDER BY e.rowid LIMIT -1 OFFSET ?`, p.seen)
	if err != nil {
		p.t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	told := map[string]titles{}
	for r.Next() {
		var kind, summary, pulse, delivery string
		if err := r.Scan(&kind, &summary, &pulse, &delivery); err != nil {
			p.t.Fatal(err)
		}
		p.seen++
		kind = strings.TrimSuffix(strings.TrimPrefix(kind, "chronicle."), ".v1")
		not := held
		if kind == "proposal.applied" || strings.HasPrefix(kind, "event.") {
			not = never
		}
		for sink, body := range map[string]string{"publishing screen": summary, "Pulse": pulse, "webhook": delivery} {
			// Only its own events are not sent, and they are still on the screen.
			unsent := p.noEvents && strings.HasPrefix(kind, "event.") && sink != "publishing screen"
			if body == "" && !unsent {
				p.t.Errorf("%s: nothing for %s", kind, sink)
			}
			for _, text := range not {
				if strings.Contains(body, text) {
					p.t.Errorf("%s: %s got %q: %s", kind, sink, text, body)
				}
			}
		}
		var e struct{ Data titles }
		_ = json.Unmarshal([]byte(delivery), &e)
		told[kind] = e.Data
	}
	if err := r.Err(); err != nil {
		p.t.Fatal(err)
	}
	if len(told) == 0 {
		p.t.Error("nothing was published")
	}
	return told
}

// Pulse and webhooks never show a private event beyond busy time, at any
// privacy setting of its calendar, and nor do the summaries of what was
// published.
func TestPublishedPrivateEvents(t *testing.T) {
	for _, provider := range []string{"Google", "CalDAV"} {
		for _, setting := range []string{"not publishing", "busy", "basic", "full"} {
			t.Run(provider+"/"+setting, func(t *testing.T) {
				titled := setting == "basic" || setting == "full"
				t.Run("a private event", func(t *testing.T) {
					p, _ := publishingPrivate(t, provider, setting, false)
					p.decide(p.ask(p.agency.call("delete")), "reject", map[string]any{}, "rejected")
					p.published([]string{"SECRET"}, nil)

					c := p.agency.call("update")
					c.args["changes"] = map[string]any{"visibility": "default", "title": "Now open"}
					path := p.ask(c)
					p.published([]string{"SECRET", "Now open"}, nil)
					// Also without the note of what the change opens.
					p.sql(`UPDATE proposals SET proposed = json_remove(proposed, '$.private', '$.unveils')`)
					p.decide(path, "approve", map[string]any{}, "applied")
					// The event is open now, its earlier title stays private.
					if got := p.published([]string{"SECRET", "Now open"}, []string{"SECRET title"}); titled && got["proposal.applied"].Proposed.Title != "Now open" {
						t.Errorf("the applied change shows %+v", got["proposal.applied"])
					}
				})
				t.Run("a private series from an open occurrence", func(t *testing.T) {
					p, key := publishingPrivate(t, provider, setting, true)
					// A reviewer opens what the change makes of the series.
					path := p.ask(p.on("update", key, "this_and_future", map[string]any{"title": "Renamed"}))
					p.wire.set(func() { p.wire.refuse = true })
					p.decide(path, "edit-approve", map[string]any{"patch": map[string]any{"visibility": "default"}}, "failed")
					p.wire.set(func() { p.wire.refuse = false })
					p.published([]string{"SECRET"}, []string{"SECRET"})

					path = p.ask(p.on("update", key, "this_and_future", map[string]any{"visibility": "default"}))
					p.published([]string{"SECRET"}, nil)
					p.decide(path, "approve", map[string]any{}, "applied")
					if got := p.published([]string{"SECRET"}, nil); titled && (got["proposal.applied"].Proposed.Title != "SECRET title" || got["proposal.applied"].Original.Title != "Open occurrence") {
						t.Errorf("the applied change shows %+v", got["proposal.applied"])
					}
				})
				t.Run("an event made private", func(t *testing.T) {
					p, _ := publishingPrivate(t, provider, setting, false)
					p.inApp("public", "", "")
					c := p.agency.call("update")
					c.args["changes"] = map[string]any{"visibility": "private"}
					p.decide(p.ask(c), "approve", map[string]any{}, "applied")
					p.published(nil, []string{"SECRET"})

					// In the calendar app, while changes wait.
					p.inApp("public", "", "")
					by := p.agent()
					var ids []string
					for range 4 {
						var asked change
						got := p.http(by, p.agency.call("update"))
						if err := json.Unmarshal([]byte(got.body), &asked); err != nil || asked.Proposal.Status != "pending" {
							t.Fatalf("%d %s", got.status, got.body)
						}
						ids = append(ids, asked.Proposal.ID)
					}
					p.published(nil, nil)
					p.inApp("private", "", "")
					p.decide("/api/v1/proposals/"+ids[0], "reject", map[string]any{}, "rejected")
					if got := p.http(by, agentCall{"withdraw_proposal", "POST", "/agent/v1/proposals/" + ids[1] + "/withdraw", nil}); got.status != http.StatusOK {
						t.Fatalf("withdraw: %d %s", got.status, got.body)
					}
					p.sql(`UPDATE proposals SET expires_at = 1 WHERE id = ?`, ids[2])
					p.lookAtWaiting(ids[3])
					got := p.published([]string{"SECRET", "Renamed"}, nil)
					for _, kind := range []string{"proposal.rejected", "proposal.withdrawn", "proposal.expired", "proposal.stale"} {
						if _, ok := got[kind]; !ok {
							t.Errorf("no %s", kind)
						}
					}
				})
				t.Run("a series made private", func(t *testing.T) {
					p, key := publishingPrivate(t, provider, setting, true)
					p.inApp("public", "public", "")
					k := seriesKinds[0]
					one := p.ask(p.on("update", k.key(k.starts(t)[1]), "this_occurrence", map[string]any{"title": "Renamed"}))
					all := p.ask(p.on("delete", key, "entire_series", nil))
					p.inApp("private", "public", "")
					p.decide(one, "reject", map[string]any{}, "rejected")
					p.published([]string{"SECRET", "Renamed"}, nil)
					// The open occurrence that names the series keeps its own text.
					p.decide(all, "reject", map[string]any{}, "rejected")
					if got := p.published([]string{"SECRET"}, nil); titled && got["proposal.rejected"].Original.Title != "Open occurrence" {
						t.Errorf("the rejected delete shows %+v", got["proposal.rejected"])
					}
					// Of this and future occurrences, the original is not what was changed.
					p.decide(p.ask(p.on("update", key, "this_and_future", map[string]any{"title": "Renamed"})), "approve", map[string]any{}, "applied")
					if got := p.published([]string{"SECRET"}, []string{"SECRET"}); titled && got["proposal.applied"].Original.Title != "Open occurrence" {
						t.Errorf("the applied change shows %+v", got["proposal.applied"])
					}
				})
				t.Run("an open series from a private occurrence", func(t *testing.T) {
					p, key := publishingPrivate(t, provider, setting, true)
					p.inApp("public", "private", "")
					p.ask(p.on("update", key, "this_and_future", map[string]any{"title": "Renamed"}))
					if got := p.published([]string{"Open occurrence", "open place"}, nil); titled && got["proposal.created"].Proposed.Title != "Renamed" {
						t.Errorf("the new part of the open series shows %+v", got["proposal.created"])
					}
				})
				t.Run("an edit after the event was opened", func(t *testing.T) {
					p, _ := publishingPrivate(t, provider, setting, false)
					c := p.agency.call("update")
					c.args["changes"] = map[string]any{"visibility": "default"}
					path := p.ask(c)
					p.inApp("public", "", "Neutral")
					p.decide(path, "edit-approve", map[string]any{"patch": map[string]any{"description": "edited"}}, "stale")
					p.published([]string{"SECRET"}, nil)
				})
				t.Run("asked to be private", func(t *testing.T) {
					p, _ := publishingPrivate(t, provider, setting, false)
					p.inApp("public", "", "")
					c := p.agency.call("update")
					c.args["changes"] = map[string]any{"visibility": "private", "title": "Renamed"}
					path := p.ask(c)
					p.wire.set(func() { p.wire.refuse = true })
					p.decide(path, "edit-approve", map[string]any{"patch": map[string]any{"visibility": "default"}}, "failed")
					p.published([]string{"Renamed"}, nil)
				})
				t.Run("stored event data that cannot be read", func(t *testing.T) {
					p, _ := publishingPrivate(t, provider, setting, false)
					p.inApp("public", "", "")
					first, second := p.ask(p.agency.call("update")), p.ask(p.agency.call("update"))
					p.published(nil, nil)
					p.sql(`UPDATE calendar_events SET data = '[]'`)
					p.decide(first, "reject", map[string]any{}, "rejected")
					id := strings.TrimPrefix(second, "/api/v1/proposals/")
					p.sql(`UPDATE proposals SET expires_at = 1 WHERE id = ?`, id)
					p.lookAtWaiting(id)
					got := p.published([]string{"SECRET", "Renamed"}, nil)
					for _, kind := range []string{"proposal.rejected", "proposal.expired"} {
						// Busy time has no title.
						if told, ok := got[kind]; !ok || told != (titles{}) {
							t.Errorf("%s shows %+v", kind, told)
						}
					}
				})
			})
		}
	}
}
