package apptest_test

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/aurimasniekis/go-x/sqlitedb"
)

// secret is in text that the reader of a test does not see.
const secret = "zanzibar"

// restrictions sets the policy and the restrictions of a calendar.
func (a *agency) restrictions(calendar int, policy string, change map[string]any) {
	a.t.Helper()
	r := map[string]any{
		"allow_create": true, "allow_update": true, "allow_delete": true, "allow_attendee_changes": true, "allow_series_changes": true,
		"allow_invitations": true, "allow_responses": true, "allow_move_out": true, "own_events_only": false, "approve_destructive": false,
		"conflicts": "warn", "hidden_fields": []string{}}
	maps.Copy(r, change)
	a.configure(a.calendars[calendar], map[string]any{"policy": policy, "sync_enabled": true, "restrictions": r})
}

// add puts an event in a calendar of the Google provider, hours after now.
func (a *agency) add(calendar int, id string, hours int, fields map[string]any) {
	a.t.Helper()
	at := time.Now().Add(time.Duration(hours) * time.Hour).UTC().Truncate(time.Hour)
	g := a.google.events
	name := [2]string{firstGoogle, secondGoogle}[calendar]
	g.set(func() {
		a.callers++
		e := map[string]any{"id": id, "iCalUID": id + "@google.com", "etag": fmt.Sprintf("\"%d\"", a.callers), "status": "confirmed",
			"summary": id, "start": map[string]any{"dateTime": at.Format(time.RFC3339), "timeZone": "UTC"},
			"end": map[string]any{"dateTime": at.Add(time.Hour).Format(time.RFC3339), "timeZone": "UTC"}}
		maps.Copy(e, fields)
		g.calendars[name][id] = e
	})
	a.sync(calendar)
}

// What a search answers is the same whether or not text that the client does
// not see matches: what it gets, their order, and whether there are more.
func TestSearchCountsOnlyWhatTheClientSees(t *testing.T) {
	a := newAgency(t, "Google")
	a.restrictions(0, "read_only", map[string]any{"hidden_fields": []string{"description"}})
	a.restrictions(1, "read_only", map[string]any{"hidden_fields": []string{"location"}})

	// hidden puts word where the client does not see it, ahead of and between
	// the events that match in what it sees.
	hidden := func(word string) {
		a.add(0, "h-description", 10, map[string]any{"description": word})
		a.add(0, "h-private", 11, map[string]any{"summary": word, "description": word, "location": word, "visibility": "private"})
		a.add(1, "h-location", 12, map[string]any{"location": word})
		a.add(1, "h-confidential", 30, map[string]any{"summary": word, "visibility": "confidential"})
		a.add(0, "h-later", 80, map[string]any{"description": word})
	}
	hidden("nothing")
	a.add(0, "in-location", 20, map[string]any{"location": "Zanzibar hall"})
	a.add(1, "in-description", 40, map[string]any{"description": "about ZANZIBAR"})
	a.add(0, "zanzibar-title", 60, nil)
	a.add(1, "zanzibar-last", 90, nil)

	from := url.QueryEscape(time.Now().Add(15 * time.Hour).UTC().Format(time.RFC3339))
	to := url.QueryEscape(time.Now().Add(70 * time.Hour).UTC().Format(time.RFC3339))
	answers := func() map[string]string {
		by := a.agent()
		out := map[string]string{}
		for _, calendars := range []string{"", "&calendars=" + a.aliases[0], "&calendars=" + a.aliases[1],
			"&calendars=" + a.aliases[1] + "&calendars=" + a.aliases[0]} {
			for _, rest := range []string{"", "&limit=1", "&limit=2", "&limit=4", "&from=" + from, "&to=" + to,
				"&from=" + from + "&to=" + to + "&limit=1"} {
				q := "?q=" + secret + calendars + rest
				var v struct {
					Events []struct {
						Ref     string `json:"ref"`
						Content struct {
							Title string `json:"title"`
						} `json:"content"`
					} `json:"events"`
					Truncated bool `json:"truncated"`
				}
				a.WithToken(by.token).Want(http.StatusOK, "GET", "/agent/v1/events/search"+q, nil, &v)
				titles := []string{}
				for _, e := range v.Events {
					titles = append(titles, e.Content.Title)
				}
				out[q] = fmt.Sprintf("%v %v", titles, v.Truncated)
			}
		}
		return out
	}

	without := answers()
	hidden(secret)
	with := answers()
	for q, want := range without {
		if with[q] != want {
			t.Errorf("%s: %s with hidden matches, %s without", q, with[q], want)
		}
	}
	for q, want := range map[string]string{
		"?q=" + secret:              "[in-location in-description zanzibar-title zanzibar-last] false",
		"?q=" + secret + "&limit=1": "[in-location] true",
		"?q=" + secret + "&limit=4": "[in-location in-description zanzibar-title zanzibar-last] false",
	} {
		if with[q] != want {
			t.Errorf("%s: %s, want %s", q, with[q], want)
		}
	}
}

// asked is what a change of the agency's event is answered with.
func (a *agency) asked(by agent, c agentCall) change {
	a.t.Helper()
	got := a.http(by, c)
	if got.status != http.StatusOK {
		a.t.Fatalf("%s: %d %s", c.tool, got.status, got.body)
	}
	return got.change(a.t)
}

func (a *agency) visibility(value string) agentCall {
	c := a.call("update")
	c.args["changes"] = map[string]any{"visibility": value}
	return c
}

func (a *agency) atGoogle(calendar, id, field string) (v any) {
	g := a.google.events
	g.set(func() { v = g.calendars[calendar][id][field] })
	return v
}

const (
	showsPrivate = "more of what it sees only as busy time"
	showsTarget  = "destination calendar"
)

func (a *agency) waits(got change, says string) {
	a.t.Helper()
	if got.Outcome != "pending_approval" || !strings.Contains(got.Message, says) {
		a.t.Fatalf("%s %q, want to wait: %q", got.Outcome, got.Message, says)
	}
	var p struct {
		Reason string `json:"decision_reason"`
	}
	a.admin.Want(http.StatusOK, "GET", "/api/v1/proposals/"+got.Proposal.ID, nil, &p)
	if !strings.Contains(p.Reason, says) {
		a.t.Fatalf("the preview says %q", p.Reason)
	}
}

// A change of the visibility of an event that the client sees only as busy
// time waits for a person, also where the calendar applies changes at once.
func TestShowingAPrivateEventNeedsApproval(t *testing.T) {
	for _, shown := range []string{"default", "public"} {
		t.Run(shown, func(t *testing.T) {
			a := newAgency(t, "Google")
			a.makePrivate("Google")
			got := a.asked(a.agent(), a.visibility(shown))
			a.waits(got, showsPrivate)
			if v := a.atGoogle(firstGoogle, "meeting", "visibility"); v != "private" {
				t.Fatalf("visibility %v before approval", v)
			}
			p := "/api/v1/proposals/" + got.Proposal.ID
			a.admin.Want(http.StatusOK, "POST", p+"/approve", map[string]any{}, nil, a.etag(p))
			if v := a.atGoogle(firstGoogle, "meeting", "visibility"); v == "private" {
				t.Fatal("not written after approval")
			}
		})
	}
	t.Run("what shows nothing", func(t *testing.T) {
		a := newAgency(t, "Google")
		// Seen in full.
		if got := a.asked(a.agent(), a.visibility("public")); got.Outcome != "applied" {
			t.Fatalf("seen in full: %s %q", got.Outcome, got.Message)
		}
		a.makePrivate("Google")
		for _, c := range []agentCall{a.call("update"), a.visibility("confidential")} {
			if got := a.asked(a.agent(), c); got.Outcome != "applied" {
				t.Fatalf("%v: %s %q", c.args["changes"], got.Outcome, got.Message)
			}
		}
	})
	t.Run("where the policy says otherwise", func(t *testing.T) {
		a := newAgency(t, "Google")
		a.makePrivate("Google")
		a.restrictions(0, "approval_required", nil)
		a.waits(a.asked(a.agent(), a.visibility("default")), showsPrivate)
		a.restrictions(0, "auto_approve", map[string]any{"allow_update": false})
		if got := a.http(a.agent(), a.visibility("default")); got.status != http.StatusForbidden {
			t.Fatalf("%d %s", got.status, got.body)
		}
	})
	t.Run("an occurrence of a private series", func(t *testing.T) {
		a := newAgency(t, "Google")
		a.repeat()
		a.makePrivate("Google")
		var list struct {
			Events []struct {
				Ref string `json:"ref"`
			} `json:"events"`
		}
		by := a.agent()
		a.WithToken(by.token).Want(http.StatusOK, "GET", "/agent/v1/events?limit=1", nil, &list)
		c := a.visibility("default")
		c.path = "/agent/v1/events/" + url.PathEscape(list.Events[0].Ref)
		a.waits(a.asked(by, c), showsPrivate)
	})
	t.Run("a series with a private occurrence", func(t *testing.T) {
		a := newAgency(t, "Google")
		a.repeat()
		g := a.google.events
		g.set(func() {
			master := g.calendars[firstGoogle]["meeting"]
			start, _ := time.Parse(time.RFC3339, master["start"].(map[string]any)["dateTime"].(string))
			at := start.AddDate(0, 0, 7)
			id := "meeting_" + at.Format("20060102T150405Z")
			e := maps.Clone(master)
			delete(e, "recurrence")
			e["id"], e["recurringEventId"], e["visibility"], e["etag"] = id, "meeting", "private", "\"override\""
			e["start"] = map[string]any{"dateTime": at.Format(time.RFC3339), "timeZone": "UTC"}
			e["end"] = map[string]any{"dateTime": at.Add(time.Hour).Format(time.RFC3339), "timeZone": "UTC"}
			e["originalStartTime"] = e["start"]
			g.calendars[firstGoogle][id] = e
		})
		a.sync(0)
		a.waits(a.asked(a.agent(), a.visibility("default")), showsPrivate)
	})
}

// A move to a calendar that hides less than the event's waits for a person,
// whatever the event holds.
func TestMoveThatShowsMoreNeedsApproval(t *testing.T) {
	for _, c := range []struct {
		name          string
		from, to      []string
		private, wait bool
	}{
		{name: "hides less", from: []string{"description"}, wait: true},
		{name: "hides another field", from: []string{"location"}, to: []string{"conference"}, wait: true},
		{name: "hides the same", from: []string{"description"}, to: []string{"description"}},
		{name: "hides more", to: []string{"description"}},
		{name: "seen in full"},
		{name: "private stays private", from: []string{"description"}, private: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			a := newAgency(t, "Google")
			a.restrictions(0, "auto_approve", map[string]any{"hidden_fields": append([]string{}, c.from...)})
			a.restrictions(1, "auto_approve", map[string]any{"hidden_fields": append([]string{}, c.to...)})
			if c.private {
				a.makePrivate("Google")
			}
			got := a.asked(a.agent(), a.call("move"))
			if c.wait {
				a.waits(got, showsTarget)
				if a.events() != [2]int{1, 0} {
					t.Fatalf("events %v before approval", a.events())
				}
				p := "/api/v1/proposals/" + got.Proposal.ID
				a.admin.Want(http.StatusOK, "POST", p+"/approve", map[string]any{}, nil, a.etag(p))
			} else if got.Outcome != "applied" {
				t.Fatalf("%s %q", got.Outcome, got.Message)
			}
			if a.events() != [2]int{0, 1} {
				t.Fatalf("events %v", a.events())
			}
		})
	}
}

// What the policy alone approved is looked at again right before the write.
func TestMoveThatShowsMoreByThenIsNotWritten(t *testing.T) {
	a := newAgency(t, "Google")
	by := a.agent()
	got := a.beforeWrite(startsWriting, func() response { return a.http(by, a.call("move")) }, func(tx *sqlitedb.Tx) error {
		_, err := tx.ExecContext(t.Context(), `UPDATE calendars SET restrictions = json_set(restrictions, '$.hidden_fields', json('["description"]'))
			WHERE id = ?`, a.calendars[0])
		return err
	})
	if got.status != http.StatusOK || got.change(t).Proposal.Status != "withdrawn" || a.events() != [2]int{1, 0} {
		t.Fatalf("%d %s, events %v", got.status, got.body, a.events())
	}
}

// The admin API answers a decision, the history and a search as it answers a
// read: without events:private, a private event is busy time.
func TestAdminAnswersAboutPrivateEvents(t *testing.T) {
	a := newAgency(t, "Google")
	a.restrictions(0, "approval_required", nil)
	a.onGoogle(func(e map[string]any) {
		e["visibility"], e["summary"], e["description"] = "private", secret+" title", secret+" text"
	})
	var issued struct {
		Token string `json:"token"`
	}
	a.admin.Want(http.StatusCreated, "POST", "/api/v1/auth/tokens", map[string]any{"name": "narrow", "permissions": []map[string]string{
		{"object": "proposals", "action": "read"}, {"object": "proposals", "action": "review"}, {"object": "calendars", "action": "read"}}}, &issued)
	narrow := a.WithToken(issued.Token)
	clean := func(what string, got response) {
		t.Helper()
		if got.status != http.StatusOK || strings.Contains(got.body, secret) {
			t.Errorf("%s: %d %s", what, got.status, got.body)
		}
	}
	propose := func() string {
		c := a.call("update")
		c.args["changes"] = map[string]any{"location": "elsewhere"}
		return "/api/v1/proposals/" + a.asked(a.agent(), c).Proposal.ID
	}
	decide := func(what, p, action string, body any) {
		t.Helper()
		etag := http.Header{"If-Match": {narrow.Want(http.StatusOK, "GET", p, nil, nil).Get("ETag")}}
		clean(what, send(t.Context(), narrow, request{"POST", p + "/" + action, body, etag}))
	}
	set := func(p, status string) {
		t.Helper()
		id := p[strings.LastIndex(p, "/")+1:]
		err := a.Store.DB.Tx(t.Context(), "test.set", func(tx *sqlitedb.Tx) error {
			if _, err := tx.ExecContext(t.Context(), `UPDATE proposals SET status = ?, last_error = ?, version = version + 1 WHERE id = ?`,
				status, "waits until "+secret, id); err != nil {
				return err
			}
			_, err := tx.ExecContext(t.Context(), `INSERT INTO proposal_history (proposal_id, at, action, actor, details) VALUES (?, 1, 'uncertain', '{}', ?)`,
				id, `{"error":"`+secret+`"}`)
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	read := func(what, path string) {
		t.Helper()
		clean(what, send(t.Context(), narrow, request{"GET", path, nil, nil}))
	}

	p := propose()
	read("get", p)
	read("list", "/api/v1/proposals")
	approve := func(what, p, action string, body any) {
		t.Helper()
		got := a.decideAs(narrow, p, action, body)
		if got.status != http.StatusForbidden || strings.Contains(got.body, secret) {
			t.Errorf("%s: %d %s", what, got.status, got.body)
		}
		if got := a.decideAs(a.admin, p, action, body); got.status != http.StatusOK || !strings.Contains(got.body, secret) {
			t.Errorf("%s by the administrator: %d %s", what, got.status, got.body)
		}
		read(what+": applied", p)
		read(what+": history", p+"/history")
	}
	approve("approve", p, "approve", map[string]any{})
	decide("reject", propose(), "reject", map[string]any{})
	approve("edit and approve", propose(), "edit-approve", map[string]any{"patch": map[string]any{"location": "there"}})

	p = propose()
	set(p, "approved")
	read("waiting", p)
	read("history", p+"/history")
	decide("withdraw", p, "withdraw", nil)
	p = propose()
	set(p, "failed")
	if got := send(t.Context(), narrow, request{"POST", p + "/retry", nil, nil}); got.status != http.StatusForbidden || strings.Contains(got.body, secret) {
		t.Errorf("retry: %d %s", got.status, got.body)
	}
	a.admin.Want(http.StatusOK, "POST", p+"/retry", nil, nil)
	read("history after retry", p+"/history")

	var found struct{ Items []json.RawMessage }
	narrow.Want(http.StatusOK, "GET", "/api/v1/proposals?q="+secret, nil, &found)
	if len(found.Items) != 0 {
		t.Errorf("a search found %d proposals", len(found.Items))
	}
	span := "from=" + url.QueryEscape(time.Now().UTC().Format(time.RFC3339)) + "&to=" + url.QueryEscape(time.Now().Add(96*time.Hour).UTC().Format(time.RFC3339))
	narrow.Want(http.StatusOK, "GET", "/api/v1/occurrences?"+span+"&q="+secret, nil, &found)
	if len(found.Items) != 0 {
		t.Errorf("a search found %d events", len(found.Items))
	}
	// Who may see private events reads all of it.
	a.admin.Want(http.StatusOK, "GET", "/api/v1/occurrences?"+span+"&q="+secret, nil, &found)
	if len(found.Items) != 1 {
		t.Errorf("the administrator found %d events", len(found.Items))
	}
	if got := send(t.Context(), a.admin, request{"GET", p + "/history", nil, nil}); !strings.Contains(got.body, secret) {
		t.Errorf("the administrator reads %s", got.body)
	}
}
