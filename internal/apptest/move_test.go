package apptest_test

import (
	"cmp"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"
)

// between is an agency whose first calendar, with the event, is at one provider
// and whose second is at the other.
func between(t *testing.T, from, to string) *agency {
	t.Helper()
	if from == to {
		return newAgency(t, from)
	}
	caldavURL(t)
	a := &agency{desk: newDesk(t)}
	source := providers[from](a)
	state := a.state
	target := providers[to](a)
	other := a.state
	a.state = func() string { return state() + other() }
	a.open([2]string{source[0], target[1]})
	return a
}

// directions runs a test for a move between any two providers.
func directions(t *testing.T, do func(t *testing.T, from, to string)) {
	for from := range providers {
		for to := range providers {
			t.Run(from+" to "+to, func(t *testing.T) { do(t, from, to) })
		}
	}
}

// inICal is the event at the CalDAV server with more lines, followed by more
// components.
func inICal(at time.Time, more, components string) string {
	b := strings.Replace(ics("meeting@test", "Meeting", at), "END:VEVENT", more+"END:VEVENT", 1)
	return strings.Replace(b, "END:VCALENDAR", components+"END:VCALENDAR", 1)
}

// changedAt is the component of a changed occurrence.
func changedAt(at time.Time, more string) string {
	const form = "20060102T150405Z"
	return fmt.Sprintf("BEGIN:VEVENT\r\nUID:meeting@test\r\nDTSTAMP:20260101T000000Z\r\nRECURRENCE-ID:%s\r\nDTSTART:%s\r\nDTEND:%s\r\nSUMMARY:Changed\r\n%sEND:VEVENT\r\n",
		at.Format(form), at.Add(2*time.Hour).Format(form), at.Add(3*time.Hour).Format(form), more)
}

// put replaces the event at the CalDAV server and reads it.
func (a *agency) put(body string) {
	a.t.Helper()
	u := caldavURL(a.t) + "/" + davUser + "/" + a.names[0] + "/meeting.ics"
	if st, b := dav(a.t, "PUT", u, body, map[string]string{"Content-Type": "text/calendar"}); st/100 != 2 {
		a.t.Fatalf("PUT: %d %s", st, b)
	}
	a.find()
}

// find reads the first calendar and its event.
func (a *agency) find() {
	a.t.Helper()
	a.sync(0)
	if err := a.Store.Read().QueryRowContext(a.t.Context(), `SELECT id FROM calendar_events WHERE calendar_id = ? AND recurrence_id = ''`,
		a.calendars[0]).Scan(&a.event); err != nil {
		a.t.Fatal(err)
	}
}

// refused asks for a change that must be refused, with nothing written.
func (a *agency) refused(c agentCall, says string) {
	a.t.Helper()
	a.answered(c, http.StatusUnprocessableEntity, says)
}

// answered asks for a change that ends with the status and writes nothing.
func (a *agency) answered(c agentCall, status int, says string) {
	a.t.Helper()
	before := a.state()
	if r := a.http(a.agent(), c); r.status != status || !strings.Contains(r.body, says) {
		a.t.Errorf("%d %s, want %q", r.status, r.body, says)
	}
	if after := a.state(); after != before {
		a.t.Errorf("the providers hold\n%s\nbefore\n%s", after, before)
	}
}

// moveOf is the move of the event or, with a key, of one occurrence.
func (a *agency) moveOf(key string) agentCall {
	c := a.call("move")
	if key != "" {
		c.path = strings.Replace(c.path, a.event, a.event+":"+key, 1)
	}
	return c
}

func soon() time.Time { return time.Now().Add(48 * time.Hour).UTC().Truncate(time.Hour) }

const eventsWouldBeLost = "an event with changed occurrences cannot be moved to another calendar: they would be lost"

// A series is not moved to another calendar, whichever occurrence is named and
// whether one is changed or cancelled: no date is lost or shown twice.
func TestSeriesIsNotMoved(t *testing.T) {
	directions(t, func(t *testing.T, from, to string) {
		a := between(t, from, to)
		at := soon()
		second := at.AddDate(0, 0, 7)
		key := second.Format("20060102T150405Z")
		for _, status := range []string{"confirmed", "cancelled"} {
			if from == "Google" {
				g := a.google.events
				g.set(func() {
					master := g.calendars[firstGoogle]["meeting"]
					master["recurrence"], master["etag"] = []any{"RRULE:FREQ=WEEKLY;COUNT=3"}, "\"series "+status+"\""
					o := instance(maps.Clone(master), "meeting_"+key, key)
					o["summary"], o["status"], o["etag"] = "Changed", status, "\"changed "+status+"\""
					g.calendars[firstGoogle]["meeting_"+key] = o
				})
				a.find()
			} else {
				a.put(inICal(at, "RRULE:FREQ=WEEKLY;COUNT=3\r\n", changedAt(second, "STATUS:"+strings.ToUpper(status)+"\r\n")))
			}
			for _, k := range []string{"", at.Format("20060102T150405Z"), key} {
				if k == key && status == "cancelled" {
					a.answered(a.moveOf(k), http.StatusNotFound, "event not found")
					continue
				}
				a.refused(a.moveOf(k), "recurring events cannot be moved to another calendar")
			}
		}
	})
}

// quietMove is what a move asks of each provider: the create of the copy, then
// the delete of the original.
var quietMove = map[string][]string{
	"Google": {"POST sendUpdates=none", "DELETE sendUpdates=none"},
	"CalDAV": {"PUT", "DELETE Schedule-Reply=F"},
}

const notifiesNobody = "send_updates has no effect on a move: Chronicle asks for nobody to be notified. " +
	"A CalDAV server that sends messages itself may still do so."

// wrote checks what was asked of the provider since its first n changes.
func (a *agency) wrote(n int, want []string) {
	a.t.Helper()
	var got []string
	a.wire.set(func() { got = slices.Clone(a.wire.sent[n:]) })
	if !slices.Equal(got, want) {
		a.t.Errorf("sent %q, want %q", got, want)
	}
}

func (a *agency) writesSoFar() (n int) {
	a.wire.set(func() { n = len(a.wire.sent) })
	return n
}

// Nobody is notified of a move, whatever send_updates says, and a calendar that
// does not allow invitations takes it.
func TestMoveNotifiesNobody(t *testing.T) {
	for provider, want := range quietMove {
		for _, send := range []string{"", "none", "all", "external"} {
			t.Run(provider+" "+cmp.Or(send, "unset"), func(t *testing.T) {
				a := newAgency(t, provider)
				for _, id := range a.calendars {
					a.configure(id, map[string]any{"policy": "auto_approve", "sync_enabled": true, "restrictions": map[string]any{
						"allow_create": true, "allow_update": true, "allow_delete": true, "allow_attendee_changes": true,
						"allow_series_changes": true, "allow_invitations": false, "allow_responses": true, "allow_move_out": true,
						"own_events_only": false, "approve_destructive": false, "conflicts": "warn", "hidden_fields": []string{}}})
				}
				move := a.moveOf("")
				if send != "" {
					move.args["send_updates"] = send
				}
				n := a.writesSoFar()
				c := a.http(a.agent(), move).change(t)
				if c.Outcome != "applied" {
					t.Fatalf("%+v", c)
				}
				if told := strings.Contains(c.Message, notifiesNobody); told != (send == "all" || send == "external") {
					t.Errorf("message %q", c.Message)
				}
				if p := a.stored(c.Proposal.ID); p.SendUpdates != "none" {
					t.Errorf("send_updates %q", p.SendUpdates)
				}
				a.wrote(n, want)
			})
		}
	}
}

// asStored makes a move as an earlier version stored it with send_updates.
func (a *agency) asStored(id string) {
	a.t.Helper()
	a.sqlDo(`UPDATE proposals SET send_updates = 'all', request = json_set(request, '$.send_updates', 'all')
		WHERE id = '` + id + `'`)
}

// A move that an earlier version stored with send_updates notifies nobody
// either, and is shown so once it is approved: whether it is then written, ends
// before that, or was approved by that version.
func TestWaitingMoveStoredWithSendUpdates(t *testing.T) {
	for provider, want := range quietMove {
		for _, end := range []string{"applied", "stale", "approved before"} {
			t.Run(provider+" "+end, func(t *testing.T) {
				a := newAgency(t, provider)
				a.policy(0, "approval_required")
				asked := a.http(a.agent(), a.moveOf("")).change(t)
				if asked.Outcome != "pending_approval" {
					t.Fatalf("%+v", asked)
				}
				id := asked.Proposal.ID
				a.asStored(id)
				if p := a.stored(id); p.SendUpdates != "none" {
					t.Errorf("waiting: send_updates %q", p.SendUpdates)
				}
				n := a.writesSoFar()
				path := "/api/v1/proposals/" + id
				status, wrote := "applied", want
				switch end {
				case "approved before":
					a.sqlDo(`UPDATE proposals SET status = 'approved', decided_by = 'user:test', expires_at = 0 WHERE id = '` + id + `'`)
					a.settle(id)
				case "stale":
					// The event is not the one the move was made against.
					status, wrote = "stale", nil
					a.sqlDo(`UPDATE proposals SET base_hash = 'other' WHERE id = '` + id + `'`)
					a.admin.Want(http.StatusOK, "POST", path+"/approve", map[string]any{}, nil, a.etag(path))
				default:
					a.admin.Want(http.StatusOK, "POST", path+"/approve", map[string]any{}, nil, a.etag(path))
				}
				if p := a.stored(id); p.Status != status || p.SendUpdates != "none" {
					t.Errorf("%+v", p)
				}
				a.wrote(n, wrote)
			})
		}
	}
}

// A key sent again for a move that an earlier version began with send_updates
// is not told that nobody was asked to be notified. (Once a move is applied its
// reference is gone, and the repeated request is not found.)
func TestRepeatedKeyOfAMoveBegunWithSendUpdates(t *testing.T) {
	a := newAgency(t, "Google")
	a.wire.set(func() { a.wire.lose = http.MethodDelete })
	move := a.moveOf("")
	move.args["send_updates"], move.args["idempotency_key"] = "all", "once"
	by := a.agent()
	first := a.http(by, move).change(t)
	if first.Outcome != "applying" || !strings.Contains(first.Message, notifiesNobody) {
		t.Fatalf("%+v", first)
	}
	a.asStored(first.Proposal.ID)
	again := a.http(by, move).change(t)
	if again.Proposal.ID != first.Proposal.ID || strings.Contains(again.Message, "send_updates") {
		t.Errorf("%+v", again)
	}
}

// A step that is written again asks for no more than the first time.
func TestRetriedMoveNotifiesNobody(t *testing.T) {
	for provider, want := range quietMove {
		for step, lost := range []string{"copy", "delete"} {
			t.Run(provider+" "+lost, func(t *testing.T) {
				a := newAgency(t, provider)
				method := http.MethodDelete
				if lost == "copy" {
					method = a.post
				}
				n := a.writesSoFar()
				_, id := a.lostMove(method, false)
				if p := a.settle(id); p.Status != "applied" {
					t.Fatalf("%+v", p)
				}
				// Where the copy is made and the original still there, both
				// steps are written again.
				again := slices.Concat(want, want)
				if step == 0 {
					again = slices.Insert(slices.Clone(want), 0, want[0])
				}
				a.wrote(n, again)
			})
		}
		t.Run(provider+" by a person", func(t *testing.T) {
			a := newAgency(t, provider)
			a.wire.set(func() { a.wire.lose, a.wire.status = http.MethodDelete, http.StatusForbidden })
			asked := a.http(a.agent(), a.moveOf("")).change(t)
			if p := a.stored(asked.Proposal.ID); p.Status != "failed" {
				t.Fatalf("%+v", p)
			}
			a.wire.set(func() { a.wire.lose = "" })
			n := a.writesSoFar()
			a.retryMoves(asked.Proposal.ID)
			a.wrote(n, want)
		})
	}
}

// A move that would lose or double something is refused before anything is
// written.
func TestMoveThatWouldLoseSomething(t *testing.T) {
	for to := range providers {
		t.Run(to, func(t *testing.T) {
			a := between(t, "CalDAV", to)
			at := soon()
			a.put(inICal(at, "", ""))
			a.refused(a.moveOf(at.Format("20060102T150405Z")), "the event does not repeat")

			// Without a rule, the object still holds the changed occurrence.
			for _, more := range []string{"", "STATUS:CANCELLED\r\n"} {
				a.put(inICal(at, "", changedAt(at.AddDate(0, 0, 7), more)))
				a.refused(a.moveOf(""), eventsWouldBeLost)
			}

			// It is checked again when the move is approved.
			a.put(inICal(at, "", ""))
			a.policy(0, "approval_required")
			asked := a.http(a.agent(), a.moveOf("")).change(t)
			if asked.Outcome != "pending_approval" {
				t.Fatalf("%+v", asked)
			}
			a.put(inICal(at, "", changedAt(at.AddDate(0, 0, 7), "")))
			before := a.state()
			path := "/api/v1/proposals/" + asked.Proposal.ID
			a.admin.Want(http.StatusOK, "POST", path+"/approve", map[string]any{}, nil, a.etag(path))
			if p := a.stored(asked.Proposal.ID); p.Status != "failed" || p.LastError != eventsWouldBeLost {
				t.Errorf("%+v", p)
			}
			if after := a.state(); after != before {
				t.Errorf("the providers hold\n%s\nbefore\n%s", after, before)
			}
		})
	}
}

// Google deletes an event written as cancelled, so a cancelled event stays where
// it is. Another CalDAV calendar takes it as it is.
func TestMoveOfACancelledEvent(t *testing.T) {
	t.Run("Google", func(t *testing.T) {
		a := between(t, "CalDAV", "Google")
		a.put(inICal(soon(), "STATUS:CANCELLED\r\n", ""))
		a.refused(a.moveOf(""), "a cancelled event cannot be moved to a Google calendar")
	})
	t.Run("CalDAV", func(t *testing.T) {
		a := between(t, "CalDAV", "CalDAV")
		a.put(inICal(soon(), "STATUS:CANCELLED\r\n", ""))
		if c := a.http(a.agent(), a.moveOf("")).change(t); c.Outcome != "applied" {
			t.Fatalf("%+v", c)
		}
		if got := a.events(); got != [2]int{0, 1} || !strings.Contains(a.state(), "STATUS:CANCELLED") {
			t.Errorf("events %v in\n%s", got, a.state())
		}
	})
}

const linkWouldBeLost = "an event with a video-call link cannot be moved to a Google calendar"

// call is the link of an invented video call.
const call = "https://calls.example.com/room-1"

// addCall gives the event of the first calendar a video call.
func (a *agency) addCall(from, line string) {
	a.t.Helper()
	if from == "CalDAV" {
		a.put(inICal(soon(), line, ""))
		return
	}
	g := a.google.events
	g.set(func() {
		e := g.calendars[firstGoogle]["meeting"]
		e["conferenceData"] = map[string]any{"entryPoints": []any{map[string]any{"entryPointType": "video", "uri": call}}}
		e["etag"] = "\"with a call\""
	})
	a.find()
}

var callsOf = map[string][]string{
	"CalDAV": {"CONFERENCE;VALUE=URI:" + call + "\r\n", "X-GOOGLE-CONFERENCE:" + call + "\r\n"},
	"Google": {""},
}

// Chronicle cannot hand a video-call link to Google, so an event with one stays
// where it is.
func TestMoveWithAVideoCallToGoogle(t *testing.T) {
	for from, links := range callsOf {
		t.Run(from, func(t *testing.T) {
			a := between(t, from, "Google")
			for _, link := range links {
				a.addCall(from, link)
				a.refused(a.moveOf(""), linkWouldBeLost)
			}
		})
		t.Run(from+" while waiting", func(t *testing.T) {
			a := between(t, from, "Google")
			a.policy(0, "approval_required")
			asked := a.http(a.agent(), a.moveOf("")).change(t)
			if asked.Outcome != "pending_approval" {
				t.Fatalf("%+v", asked)
			}
			a.addCall(from, links[0])
			before := a.state()
			path := "/api/v1/proposals/" + asked.Proposal.ID
			a.admin.Want(http.StatusOK, "POST", path+"/approve", map[string]any{}, nil, a.etag(path))
			if p := a.stored(asked.Proposal.ID); p.Status != "failed" || !strings.Contains(p.LastError, linkWouldBeLost) {
				t.Errorf("%+v", p)
			}
			if after := a.state(); after != before {
				t.Errorf("the providers hold\n%s\nbefore\n%s", after, before)
			}
		})
	}
}

// A CalDAV calendar takes the link, and a link in the text is only text.
func TestMoveThatKeepsTheLink(t *testing.T) {
	for from := range providers {
		t.Run(from+" to CalDAV", func(t *testing.T) {
			a := between(t, from, "CalDAV")
			a.addCall(from, callsOf[from][0])
			if c := a.http(a.agent(), a.moveOf("")).change(t); c.Outcome != "applied" {
				t.Fatalf("%+v", c)
			}
			if got := a.state(); !strings.Contains(strings.ReplaceAll(got, "\r\n ", ""), call) {
				t.Errorf("no link in\n%s", got)
			}
		})
	}
	t.Run("in the description, to Google", func(t *testing.T) {
		a := between(t, "CalDAV", "Google")
		a.put(inICal(soon(), "DESCRIPTION:Join "+call+"\r\nLOCATION:"+call+"\r\n", ""))
		if c := a.http(a.agent(), a.moveOf("")).change(t); c.Outcome != "applied" {
			t.Fatalf("%+v", c)
		}
		var original, copied int
		if err := a.Store.Read().QueryRowContext(t.Context(), `SELECT COUNT(*) FILTER (WHERE calendar_id = ?), COUNT(*) FILTER (WHERE calendar_id = ?)
			FROM calendar_events`, a.calendars[0], a.calendars[1]).Scan(&original, &copied); err != nil {
			t.Fatal(err)
		}
		if original != 0 || copied != 1 || !strings.Contains(a.state(), call) {
			t.Errorf("events %d and %d in\n%s", original, copied, a.state())
		}
	})
}

// A create or an update cannot ask for a status, so neither writes a cancelled
// event.
func TestChangesTakeNoStatus(t *testing.T) {
	a := newAgency(t, "Google")
	create := a.call("create")
	event := maps.Clone(create.args["event"].(map[string]any))
	event["status"] = "cancelled"
	create.args["event"] = event
	a.refused(create, "status")
	update := a.call("update")
	update.args["changes"] = map[string]any{"title": "Renamed", "status": "cancelled"}
	a.refused(update, "status")
}
