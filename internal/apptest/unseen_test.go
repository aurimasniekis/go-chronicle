package apptest_test

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"
)

const (
	cannotBeMade = "this change cannot be made through Chronicle; a person can make it in the calendar app"
	checkByHand  = "a person should check the event in the calendar app"
)

// sight is how a client sees the event: whether it sees the field that a test is
// about.
type sight struct {
	hidden  []string
	private bool
}

func (s sight) unseen() bool { return s.private || len(s.hidden) > 0 && s.hidden[0] != "organizer" }

// sights are every way to see an event, for a test about field. Another hidden
// field takes nothing from the message.
func sights(field string) map[string]sight {
	return map[string]sight{
		"shown":                {},
		"another field hidden": {hidden: []string{"organizer"}},
		"field hidden":         {hidden: []string{field}},
		"private":              {private: true},
	}
}

// restrict sets the policy and the hidden fields of the first calendar.
func (a *agency) restrict(policy string, attendeeChanges bool, hidden []string) {
	a.t.Helper()
	a.configure(a.calendars[0], map[string]any{"policy": policy, "sync_enabled": true, "restrictions": map[string]any{
		"allow_create": true, "allow_update": true, "allow_delete": true, "allow_attendee_changes": attendeeChanges, "allow_series_changes": true,
		"allow_invitations": true, "allow_responses": true, "allow_move_out": true, "own_events_only": false, "approve_destructive": false,
		"conflicts": "warn", "hidden_fields": append([]string{}, hidden...)}})
}

// onGoogle changes the event of the first calendar at Google and reads it.
func (a *agency) onGoogle(change func(e map[string]any)) {
	a.t.Helper()
	g := a.google.events
	g.set(func() {
		e := maps.Clone(g.calendars[firstGoogle]["meeting"])
		change(e)
		a.callers++
		e["etag"] = fmt.Sprintf("\"changed %d\"", a.callers)
		g.calendars[firstGoogle]["meeting"] = e
	})
	a.sync(0)
}

func (a *agency) makePrivate(provider string) {
	a.t.Helper()
	if provider == "Google" {
		a.onGoogle(func(e map[string]any) { e["visibility"] = "private" })
		return
	}
	a.guestsOnEvent("CLASS:PRIVATE\r\n")
	a.sync(0)
}

// seen is a proposal as its client reads it.
type seen struct {
	Status  string   `json:"status"`
	Title   string   `json:"title"`
	Error   string   `json:"error"`
	Changed []string `json:"changed"`
}

// read is the proposal as the client gets it, and as it lists it.
func (a *agency) read(by agent, id string) seen {
	a.t.Helper()
	var one seen
	var list struct {
		Proposals []seen `json:"proposals"`
	}
	client := a.WithToken(by.token)
	client.Want(http.StatusOK, "GET", "/agent/v1/proposals/"+id, nil, &one)
	client.Want(http.StatusOK, "GET", "/agent/v1/proposals", nil, &list)
	if len(list.Proposals) == 0 {
		a.t.Fatal("no proposals")
	}
	got, _ := json.Marshal(list.Proposals[0])
	want, _ := json.Marshal(one)
	if string(got) != string(want) {
		a.t.Errorf("listed %s, got %s", got, want)
	}
	return one
}

const sharedRoom = "room@example.com"

// unmet is something about an event that keeps a change from being made.
type unmet struct {
	field string
	// ask is the change, and arise what stands in its way.
	ask    func(a *agency) agentCall
	arise  func(a *agency, provider string)
	status int
	// says is in the message, secret is what only that message holds.
	says, secret string
	// target is the provider of the second calendar, "" for the same.
	target string
	// onAsking is set for what only a request is checked for.
	onAsking bool
}

var unmetCases = map[string]unmet{
	"guests share an address": {
		field: "attendees",
		ask: func(a *agency) agentCall {
			c := a.call("update")
			self := "other@example.com"
			if a.google.events != nil {
				self = firstGoogle
			}
			c.args["changes"] = map[string]any{"attendees": []any{map[string]any{"email": self}}}
			return c
		},
		arise: func(a *agency, provider string) {
			if provider == "Google" {
				a.onGoogle(func(e map[string]any) {
					e["attendees"] = append(slices.Clone(e["attendees"].([]any)),
						map[string]any{"email": sharedRoom, "displayName": "Ann"}, map[string]any{"email": sharedRoom, "displayName": "Bob"})
				})
				return
			}
			a.guestsOnEvent("ATTENDEE;CN=Ann:mailto:" + sharedRoom + "\r\nATTENDEE;CN=Bob:mailto:" + sharedRoom + "\r\n")
			a.sync(0)
		},
		status: http.StatusUnprocessableEntity, says: "several guests share the address", secret: sharedRoom,
		// An approved guest list is written as proposed, or not at all.
		onAsking: true,
	},
	"the owner is not invited": {
		field: "attendees",
		ask:   func(a *agency) agentCall { return a.call("respond") },
		arise: func(a *agency, provider string) {
			if provider == "Google" {
				a.onGoogle(func(e map[string]any) { delete(e, "attendees") })
				return
			}
			u := caldavURL(a.t) + "/" + davUser + "/" + a.names[0] + "/meeting.ics"
			_, body := dav(a.t, "GET", u, "", nil)
			body = strings.Replace(body, "other@example.com", "guest@example.com", 1)
			if st, b := dav(a.t, "PUT", u, body, map[string]string{"Content-Type": "text/calendar"}); st/100 != 2 {
				a.t.Fatalf("PUT: %d %s", st, b)
			}
			a.sync(0)
		},
		status: http.StatusConflict, says: "owner is not invited", secret: "not invited",
	},
	"a video-call link": {
		field: "conference",
		ask:   func(a *agency) agentCall { return a.moveOf("") },
		arise: func(a *agency, provider string) {
			if provider == "Google" {
				a.onGoogle(func(e map[string]any) {
					e["conferenceData"] = map[string]any{"entryPoints": []any{map[string]any{"entryPointType": "video", "uri": call}}}
				})
				return
			}
			a.guestsOnEvent(callsOf["CalDAV"][0])
			a.sync(0)
		},
		status: http.StatusUnprocessableEntity, says: linkWouldBeLost, secret: "video-call", target: "Google",
	},
}

// A change that cannot be made says why only to a client that sees what the
// reason is about, when it is asked for and when it is applied later. People
// always read the reason.
func TestRefusalsSayNothingOfUnseenFields(t *testing.T) {
	for name, u := range unmetCases {
		for provider := range providers {
			for view, s := range sights(u.field) {
				start := func(t *testing.T, policy string) *agency {
					target := u.target
					if target == "" {
						target = provider
					}
					a := between(t, provider, target)
					a.restrict(policy, true, s.hidden)
					if s.private {
						a.makePrivate(provider)
					}
					return a
				}
				says, status := u.says, u.status
				if s.unseen() {
					says, status = cannotBeMade, http.StatusUnprocessableEntity
				}
				check := func(t *testing.T, got string) {
					t.Helper()
					if !strings.Contains(got, says) || s.unseen() && strings.Contains(got, u.secret) {
						t.Errorf("%q, want %q", got, says)
					}
				}
				t.Run(name+"/"+provider+"/"+view+"/asked", func(t *testing.T) {
					a := start(t, "auto_approve")
					u.arise(a, provider)
					c := u.ask(a)
					a.answered(c, status, says)
					if got := a.mcp(a.agent(), c); got.status == http.StatusOK {
						t.Errorf("%s", got.body)
					} else {
						check(t, got.body)
					}
					var n int
					if err := a.Store.Read().QueryRowContext(t.Context(), `SELECT COUNT(*) FROM proposals`).Scan(&n); err != nil || n != 0 {
						t.Errorf("%d proposals, %v", n, err)
					}
				})
				if u.onAsking {
					continue
				}
				t.Run(name+"/"+provider+"/"+view+"/approved", func(t *testing.T) {
					a := start(t, "approval_required")
					by := a.agent()
					asked := a.http(by, u.ask(a)).change(t)
					if asked.Outcome != "pending_approval" {
						t.Fatalf("%+v", asked)
					}
					u.arise(a, provider)
					path := "/api/v1/proposals/" + asked.Proposal.ID
					a.admin.Want(http.StatusOK, "POST", path+"/approve", map[string]any{}, nil, a.etag(path))
					if p := a.stored(asked.Proposal.ID); p.Status != "failed" || !strings.Contains(p.LastError, u.says) {
						t.Fatalf("%+v", p)
					}
					p := a.read(by, asked.Proposal.ID)
					check(t, p.Error)
				})
			}
		}
	}
}

// The warning of a response that lost guests says so only to a client that sees
// the guests.
func TestGuestWarningSaysNothingOfUnseenGuests(t *testing.T) {
	const warning = "no longer lists every guest"
	for view, s := range sights("attendees") {
		t.Run(view, func(t *testing.T) {
			a := newAgency(t, "Google")
			a.restrict("auto_approve", true, s.hidden)
			a.onGoogle(func(e map[string]any) {
				e["attendees"] = append(slices.Clone(e["attendees"].([]any)), map[string]any{"email": "eve@example.com"})
				if s.private {
					e["visibility"] = "private"
				}
			})
			g := a.google.events
			g.set(func() { g.drops = true })
			by := a.agent()
			c := a.http(by, a.call("respond")).change(t)
			if c.Outcome != "applied" {
				t.Fatalf("%+v", c)
			}
			says := warning
			if s.unseen() {
				says = checkByHand
			}
			for _, got := range []string{c.Message, a.read(by, c.Proposal.ID).Error} {
				if !strings.Contains(got, says) || s.unseen() && strings.Contains(got, "guest") {
					t.Errorf("%q, want %q", got, says)
				}
			}
			if p := a.stored(c.Proposal.ID); !strings.Contains(p.LastError, warning) {
				t.Errorf("%+v", p)
			}
		})
	}
}

// What a proposal says a change touches, and its title, tell nothing about the
// fields that its client does not see.
func TestProposalsSayNothingOfUnseenFields(t *testing.T) {
	const room = "Room 1"
	for provider := range providers {
		for view, s := range sights("location") {
			t.Run(provider+"/"+view, func(t *testing.T) {
				a := newAgency(t, provider)
				a.restrict("approval_required", true, s.hidden)
				if provider == "Google" {
					a.onGoogle(func(e map[string]any) { e["location"] = room })
				} else {
					a.guestsOnEvent("LOCATION:" + room + "\r\n")
					a.sync(0)
				}
				title := "Meeting"
				if s.private {
					a.makePrivate(provider)
					title = "Busy"
				}
				by := a.agent()
				deleted := a.read(by, a.http(by, a.call("delete")).change(t).Proposal.ID)
				if got := slices.Contains(deleted.Changed, "location"); got == s.unseen() || deleted.Title != title ||
					!slices.Contains(deleted.Changed, "start") {
					t.Errorf("%+v", deleted)
				}
				// The location is what the client gives it, so whether that
				// differs says what it was.
				c := a.call("update")
				c.args["changes"] = map[string]any{"location": room}
				same := a.read(by, a.http(by, c).change(t).Proposal.ID)
				if got := slices.Contains(same.Changed, "location"); got != s.unseen() || same.Title != title {
					t.Errorf("%+v", same)
				}
				c.args["changes"] = map[string]any{"title": "Renamed"}
				renamed := a.read(by, a.http(by, c).change(t).Proposal.ID)
				if renamed.Title != "Renamed" || !slices.Equal(renamed.Changed, []string{"title"}) {
					t.Errorf("%+v", renamed)
				}
			})
		}
	}
}

// For a client that does not see the guests every guest list is a change of
// them, so a calendar that refuses such changes refuses every list.
func TestGuestListsOfUnseenGuests(t *testing.T) {
	const refused = "changing attendees is not allowed"
	for view, s := range sights("attendees") {
		t.Run(view, func(t *testing.T) {
			a := newAgency(t, "Google")
			a.restrict("approval_required", false, s.hidden)
			if s.private {
				a.makePrivate("Google")
			}
			by := a.agent()
			list := func(guests ...string) response {
				c := a.call("update")
				entries := []any{}
				for _, g := range guests {
					entries = append(entries, map[string]any{"email": g})
				}
				c.args["changes"] = map[string]any{"attendees": entries}
				return a.http(by, c)
			}
			same := list(firstGoogle)
			if s.unseen() != (same.status == http.StatusForbidden && strings.Contains(same.body, refused)) {
				t.Errorf("%d %s", same.status, same.body)
			}
			if more := list(firstGoogle, "eve@example.com"); more.status != http.StatusForbidden || !strings.Contains(more.body, refused) {
				t.Errorf("%d %s", more.status, more.body)
			}
		})
	}
}

// What is wrong in a field of a stored event is not told to a client that
// neither sees the field nor gave it.
func TestValidationSaysNothingOfUnseenFields(t *testing.T) {
	for view, s := range sights("description") {
		t.Run(view, func(t *testing.T) {
			a := newAgency(t, "Google")
			a.restrict("auto_approve", true, s.hidden)
			a.onGoogle(func(e map[string]any) {
				e["description"] = strings.Repeat("long ", 14_000)
				if s.private {
					e["visibility"] = "private"
				}
			})
			says := "too long"
			if s.unseen() {
				says = cannotBeMade
			}
			a.refused(a.call("update"), says)
			c := a.call("update")
			c.args["changes"] = map[string]any{"description": strings.Repeat("x", 65_000), "title": ""}
			a.refused(c, "must not be empty")
		})
	}
}

// A client that may not make the change at all hears so, whether or not the
// event holds something that it does not see.
func TestPolicyAnswersBeforeUnseenFields(t *testing.T) {
	cases := maps.Clone(unmetCases)
	cases["a description over the limit"] = unmet{
		field: "description",
		ask:   func(a *agency) agentCall { return a.call("update") },
		arise: func(a *agency, provider string) {
			long := strings.Repeat("long ", 14_000)
			if provider == "Google" {
				a.onGoogle(func(e map[string]any) { e["description"] = long })
				return
			}
			a.guestsOnEvent("DESCRIPTION:" + long + "\r\n")
			a.sync(0)
		},
	}
	// A guest list is also refused where guests cannot be changed.
	cases["guests share an address, no guest changes"] = cases["guests share an address"]
	for name, u := range cases {
		for provider := range providers {
			for view, s := range sights(u.field) {
				if !s.unseen() {
					continue
				}
				t.Run(name+"/"+provider+"/"+view, func(t *testing.T) {
					target := u.target
					if target == "" {
						target = provider
					}
					a := between(t, provider, target)
					policy, says := "read_only", "read-only"
					if strings.HasSuffix(name, "no guest changes") {
						policy, says = "approval_required", "changing attendees is not allowed"
					}
					a.restrict(policy, false, s.hidden)
					if s.private {
						a.makePrivate(provider)
					}
					by, c := a.agent(), u.ask(a)
					absent, tool := a.http(by, c), a.mcp(by, c)
					if absent.status != http.StatusForbidden || !strings.Contains(absent.body, says) {
						t.Fatalf("absent: %d %s", absent.status, absent.body)
					}
					u.arise(a, provider)
					if present := a.http(by, c); present != absent {
						t.Errorf("%d %s, want %d %s", present.status, present.body, absent.status, absent.body)
					}
					if present := a.mcp(by, c); present != tool {
						t.Errorf("%d %s, want %d %s", present.status, present.body, tool.status, tool.body)
					}
				})
			}
		}
	}
}

// A client that does not see the guests cannot tell from a guest list who they
// are: on an event with shared addresses every list is refused, and an address
// without an @ is refused also when a guest there has it.
func TestGuessedGuestListsTellNothing(t *testing.T) {
	const nomail = "invalid:nomail"
	guest := func(email, name string) map[string]any { return map[string]any{"email": email, "name": name} }
	for provider := range providers {
		for view, s := range sights("attendees") {
			t.Run(provider+"/"+view, func(t *testing.T) {
				a := newAgency(t, provider)
				a.restrict("approval_required", true, s.hidden)
				if s.private {
					a.makePrivate(provider)
				}
				by := a.agent()
				list := func(guests ...map[string]any) response {
					c := a.call("update")
					entries := []any{}
					for _, g := range guests {
						entries = append(entries, g)
					}
					c.args["changes"] = map[string]any{"attendees": entries}
					return a.http(by, c)
				}
				before := list(guest(nomail, "Nia"))
				if provider == "Google" {
					a.onGoogle(func(e map[string]any) {
						e["attendees"] = append(slices.Clone(e["attendees"].([]any)),
							map[string]any{"email": sharedRoom, "displayName": "Ann"}, map[string]any{"email": sharedRoom, "displayName": "Bob"},
							map[string]any{"email": nomail, "displayName": "Nia"})
					})
				} else {
					a.guestsOnEvent("ATTENDEE;CN=Ann:mailto:" + sharedRoom + "\r\nATTENDEE;CN=Bob:mailto:" + sharedRoom +
						"\r\nATTENDEE;CN=Nia:" + nomail + "\r\n")
					a.sync(0)
				}
				there := list(guest(nomail, "Nia"))
				right := list(guest(sharedRoom, "Ann"), guest(sharedRoom, "Bob"))
				wrong := list(guest(sharedRoom, "Ann"), guest(sharedRoom, "Cid"))
				if s.unseen() {
					if before.status != http.StatusUnprocessableEntity || there != before {
						t.Errorf("without @: %d %s, before %d %s", there.status, there.body, before.status, before.body)
					}
					if right != wrong || right.status != http.StatusUnprocessableEntity || !strings.Contains(right.body, cannotBeMade) {
						t.Errorf("right: %d %s\nwrong: %d %s", right.status, right.body, wrong.status, wrong.body)
					}
				} else {
					if right.status != http.StatusOK {
						t.Errorf("right: %d %s", right.status, right.body)
					}
					if wrong.status != http.StatusUnprocessableEntity || !strings.Contains(wrong.body, "several guests share the address") {
						t.Errorf("wrong: %d %s", wrong.status, wrong.body)
					}
				}
				// What does not touch the guests is not concerned.
				if r := a.http(by, a.call("update")); r.status != http.StatusOK {
					t.Errorf("title: %d %s", r.status, r.body)
				}
			})
		}
	}
}
