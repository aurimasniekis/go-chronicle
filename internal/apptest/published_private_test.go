package apptest_test

import (
	"encoding/json"
	"maps"
	"net/http"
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

// published holds what went out since the last look against what may not: held
// while the change is not applied, and never once it is. It returns the titles
// that the webhook was told a proposal proposes, by type.
func (p *publishedSink) published(held, never []string) map[string]string {
	p.t.Helper()
	r, err := p.Store.Read().QueryContext(p.t.Context(), `SELECT e.type, e.summary, COALESCE(CAST(o.payload AS TEXT), ''), COALESCE(CAST(d.payload AS TEXT), '')
		FROM published_events e LEFT JOIN event_outbox o ON o.id = e.id LEFT JOIN webhook_deliveries d ON d.event_id = e.id
		ORDER BY e.rowid LIMIT -1 OFFSET ?`, p.seen)
	if err != nil {
		p.t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	proposed := map[string]string{}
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
		var e struct {
			Data struct{ Proposed struct{ Title string } }
		}
		_ = json.Unmarshal([]byte(delivery), &e)
		proposed[kind] = e.Data.Proposed.Title
	}
	if err := r.Err(); err != nil {
		p.t.Fatal(err)
	}
	if len(proposed) == 0 {
		p.t.Error("nothing was published")
	}
	return proposed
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
					// A proposal made by an earlier version holds no note.
					p.sql(`UPDATE proposals SET proposed = json_remove(proposed, '$.private', '$.unveils')`)
					p.decide(path, "approve", map[string]any{}, "applied")
					// The event is open now, its earlier title stays private.
					if got := p.published([]string{"SECRET", "Now open"}, []string{"SECRET title"}); titled && got["proposal.applied"] != "Now open" {
						t.Errorf("the applied change shows %q", got["proposal.applied"])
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
					if got := p.published([]string{"SECRET"}, nil); titled && got["proposal.applied"] != "SECRET title" {
						t.Errorf("the applied change shows %q", got["proposal.applied"])
					}
				})
			})
		}
	}
}
