// Package google is the Google Calendar adapter: OAuth connection, calendar
// list, incremental sync with sync tokens and changes through the Calendar
// API v3 with ETag preconditions.
package google

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/oauth2"
	gcal "google.golang.org/api/calendar/v3"
	"google.golang.org/api/googleapi"
	"google.golang.org/api/option"

	"github.com/aurimasniekis/go-chronicle/internal/calendar"
	"github.com/aurimasniekis/go-chronicle/internal/provider"
)

// Scopes. Chronicle asks for the least it needs: the calendar list read-only
// and events (read-only when writes are off).
const (
	ScopeCalendarList   = "https://www.googleapis.com/auth/calendar.calendarlist.readonly"
	ScopeEvents         = "https://www.googleapis.com/auth/calendar.events"
	ScopeEventsReadOnly = "https://www.googleapis.com/auth/calendar.events.readonly"
)

// Endpoint is Google's OAuth endpoint.
//
//nolint:gochecknoglobals // read-only endpoint
var Endpoint = oauth2.Endpoint{ //nolint:gosec // G101: Google's public OAuth endpoints, not credentials
	AuthURL:   "https://accounts.google.com/o/oauth2/v2/auth",
	TokenURL:  "https://oauth2.googleapis.com/token",
	AuthStyle: oauth2.AuthStyleInParams,
}

// RevokeURL revokes a refresh token.
const RevokeURL = "https://oauth2.googleapis.com/revoke"

// Scopes returns the scopes to ask for.
func Scopes(write bool) []string {
	if write {
		return []string{ScopeCalendarList, ScopeEvents}
	}
	return []string{ScopeCalendarList, ScopeEventsReadOnly}
}

// Config connects one Google account.
type Config struct {
	OAuth *oauth2.Config
	// Token holds the refresh token.
	Token *oauth2.Token
	// Write is false when the account was authorized read-only.
	Write bool
	// APIBase replaces https://www.googleapis.com/calendar/v3/ in tests.
	APIBase string
	// HTTP is the base client (for timeouts). Default: 30 s timeout.
	HTTP *http.Client
}

// Client is a connected Google account. It is safe for concurrent use.
type Client struct {
	svc   *gcal.Service
	write bool
}

// New connects an account.
func New(ctx context.Context, cfg Config) (*Client, error) {
	base := cfg.HTTP
	if base == nil {
		base = &http.Client{Timeout: 30 * time.Second}
	}
	ctx = context.WithValue(ctx, oauth2.HTTPClient, base)
	ts := cfg.OAuth.TokenSource(ctx, cfg.Token)
	hc := oauth2.NewClient(ctx, ts)
	hc.Timeout = base.Timeout
	opts := []option.ClientOption{option.WithHTTPClient(hc)}
	if cfg.APIBase != "" {
		opts = append(opts, option.WithEndpoint(cfg.APIBase))
	}
	svc, err := gcal.NewService(ctx, opts...)
	if err != nil {
		return nil, fmt.Errorf("google: %w", err)
	}
	return &Client{svc: svc, write: cfg.Write}, nil
}

// PrimaryEmail returns the ID of the primary calendar, which is the
// account's e-mail address.
func (c *Client) PrimaryEmail(ctx context.Context) (string, error) {
	cal, err := c.svc.CalendarList.Get("primary").Context(ctx).Do()
	if err != nil {
		return "", classify(err, false)
	}
	return cal.Id, nil
}

// ListCalendars lists the calendars the account can read.
func (c *Client) ListCalendars(ctx context.Context) ([]provider.CalendarInfo, error) {
	var out []provider.CalendarInfo
	err := c.svc.CalendarList.List().MinAccessRole("reader").ShowHidden(true).MaxResults(250).Pages(ctx, func(l *gcal.CalendarList) error {
		for _, e := range l.Items {
			if e.Deleted {
				continue
			}
			name := e.SummaryOverride
			if name == "" {
				name = e.Summary
			}
			writable := c.write && (e.AccessRole == "owner" || e.AccessRole == "writer")
			out = append(out, provider.CalendarInfo{
				ProviderID: e.Id, Name: name, Description: e.Description, Color: e.BackgroundColor,
				Timezone: e.TimeZone, AccessRole: e.AccessRole, Primary: e.Primary,
				Capabilities: provider.Capabilities{
					Read: true, Write: writable, Attendees: writable, ThisAndFuture: writable,
					IncrementalSync: true, Move: writable,
				},
			})
		}
		return nil
	})
	if err != nil {
		return nil, classify(err, false)
	}
	return out, nil
}

// Sync lists changes since the token, or everything since req.Since.
func (c *Client) Sync(ctx context.Context, req provider.SyncRequest) (provider.SyncResult, error) {
	res := provider.SyncResult{Full: req.Token == ""}
	call := c.svc.Events.List(req.CalendarID).ShowDeleted(true).SingleEvents(false).MaxResults(2500)
	if req.Token != "" {
		call = call.SyncToken(req.Token)
	} else if !req.Since.IsZero() {
		call = call.TimeMin(req.Since.UTC().Format(time.RFC3339))
	}
	err := call.Pages(ctx, func(page *gcal.Events) error {
		for _, ev := range page.Items {
			// A cancelled series or single event is a deletion; a cancelled
			// occurrence is an override saying the occurrence is gone.
			if ev.Status == calendar.StatusCancelled && ev.RecurringEventId == "" {
				res.Deleted = append(res.Deleted, ev.Id)
				continue
			}
			obj, err := objectOf(ev)
			if err != nil {
				continue // a malformed event is skipped, not fatal for the calendar
			}
			res.Changed = append(res.Changed, obj)
			if res.Full {
				res.Seen = append(res.Seen, obj.Ref)
			}
		}
		if page.NextSyncToken != "" {
			res.Token = page.NextSyncToken
		}
		return nil
	})
	if err != nil {
		var ge *googleapi.Error
		if errors.As(err, &ge) && ge.Code == http.StatusGone {
			return res, &provider.Error{Kind: provider.KindSyncTokenExpired, Status: ge.Code, Msg: "the sync token expired; a full sync follows"}
		}
		return res, classify(err, false)
	}
	return res, nil
}

// endedBy is the private extended property of a series that holds
// provider.Object.EndedBy. Only this calendar's copy of the event has it, and
// Google Calendar does not show it.
const endedBy = "chronicleEndedBy"

func objectOf(ev *gcal.Event) (provider.Object, error) {
	n, err := normalize(ev)
	if err != nil {
		return provider.Object{}, err
	}
	raw, err := json.Marshal(ev)
	if err != nil {
		return provider.Object{}, err
	}
	obj := provider.Object{Ref: ev.Id, ETag: ev.Etag, Raw: raw, Events: []calendar.Event{n}}
	if ev.ExtendedProperties != nil {
		obj.EndedBy = ev.ExtendedProperties.Private[endedBy]
	}
	// Google promises only the IDs and the original start of a cancelled
	// occurrence.
	if ev.ICalUID == "" {
		obj.Series = ev.RecurringEventId
	}
	return obj, nil
}

// Get reads one event.
func (c *Client) Get(ctx context.Context, calendarID, ref string) (*provider.Object, error) {
	ev, err := c.svc.Events.Get(calendarID, ref).Context(ctx).Do()
	if err != nil {
		return nil, classify(err, false)
	}
	obj, err := objectOf(ev)
	if err != nil {
		return nil, provider.Errorf(provider.KindInvalid, "the event cannot be read: %v", err)
	}
	return &obj, nil
}

// NewRef is the ID a create asks for.
func (c *Client) NewRef(_, newID string) string { return newID }

// OccurrenceRef is the ID of the instance.
func (c *Client) OccurrenceRef(ref, recurrenceID string) string {
	if strings.HasSuffix(ref, instanceID("", recurrenceID)) {
		return ref
	}
	return instanceID(ref, recurrenceID)
}

// Locate reads one event, nil when it is deleted: Google keeps it as cancelled
// or does not find it in a calendar whose events the account can read.
func (c *Client) Locate(ctx context.Context, calendarID, ref string) (*provider.Object, error) {
	obj, err := c.Get(ctx, calendarID, ref)
	if provider.KindOf(err) == provider.KindNotFound {
		list, lerr := c.svc.Events.List(calendarID).MaxResults(1).Fields("accessRole").Context(ctx).Do()
		if lerr != nil {
			return nil, classify(lerr, false)
		}
		switch list.AccessRole {
		case "owner", "writer", "writerWithoutPrivateAccess", "reader":
		default:
			return nil, provider.Errorf(provider.KindForbidden, "the account may not be able to read the events of the calendar")
		}
		// Again, as the calendar may have been out of reach before.
		if obj, err = c.Get(ctx, calendarID, ref); provider.KindOf(err) == provider.KindNotFound {
			return nil, nil
		}
	}
	if err != nil || obj.Events[0].Status == calendar.StatusCancelled {
		return nil, err
	}
	return obj, nil
}

func sendUpdates(s string) string {
	switch s {
	case "all":
		return "all"
	case "external":
		return "externalOnly"
	}
	return "none"
}

// Apply makes a change.
func (c *Client) Apply(ctx context.Context, m provider.Mutation) (provider.Result, error) {
	if !c.write {
		return provider.Result{}, provider.Errorf(provider.KindForbidden, "the Google account was connected read-only")
	}
	switch m.Op {
	case "create":
		return c.create(ctx, m)
	case "update", "respond":
		return c.update(ctx, m)
	case "delete":
		return c.delete(ctx, m)
	}
	return provider.Result{}, provider.Errorf(provider.KindUnsupported, "operation %q", m.Op)
}

func (c *Client) create(ctx context.Context, m provider.Mutation) (provider.Result, error) {
	if m.After.Status == calendar.StatusCancelled {
		return provider.Result{}, errCancelled()
	}
	g := fullEvent(m.After, m.Zone)
	if validID(m.NewID) {
		g.Id = m.NewID
	}
	if m.After.UID != "" && !strings.HasSuffix(m.After.UID, "@google.com") {
		g.ICalUID = m.After.UID
	}
	call := c.svc.Events.Insert(m.CalendarID, g).SendUpdates(sendUpdates(m.SendUpdates)).Context(ctx)
	if m.After.Conference != nil && m.After.Conference.URL == "" && strings.Contains(strings.ToLower(m.After.Conference.Provider), "meet") {
		g.ConferenceData = &gcal.ConferenceData{CreateRequest: &gcal.CreateConferenceRequest{
			RequestId: m.NewID, ConferenceSolutionKey: &gcal.ConferenceSolutionKey{Type: "hangoutsMeet"},
		}}
		call = call.ConferenceDataVersion(1)
	}
	ev, err := call.Do()
	if err != nil {
		// The ID is taken: an earlier attempt made the event.
		var ge *googleapi.Error
		if errors.As(err, &ge) && ge.Code == http.StatusConflict && g.Id != "" {
			// A cancelled event is one deleted since: the create did not
			// succeed, so a move keeps its original.
			obj, gerr := c.Get(ctx, m.CalendarID, g.Id)
			switch {
			case gerr == nil && obj.Events[0].Status != calendar.StatusCancelled:
				return provider.Result{Objects: []provider.Object{*obj}, UID: obj.Events[0].UID}, nil
			case gerr == nil:
				return provider.Result{}, &provider.Error{Kind: provider.KindConflict, Status: ge.Code,
					Msg: "an earlier attempt created the event, and it was deleted since", Err: provider.ErrDeleted}
			}
		}
		return provider.Result{}, classify(err, true)
	}
	return c.result(ev)
}

func (c *Client) patch(ctx context.Context, m provider.Mutation, id, etag string, p *gcal.Event) (*gcal.Event, error) {
	call := c.svc.Events.Patch(m.CalendarID, id, p).SendUpdates(sendUpdates(m.SendUpdates)).Context(ctx)
	if etag != "" {
		call.Header().Set("If-Match", etag)
	}
	if p.ConferenceData != nil || slices.Contains(p.NullFields, "ConferenceData") {
		call = call.ConferenceDataVersion(1)
	}
	ev, err := call.Do()
	if err != nil {
		// A write whose answer was lost may have happened: the reconciler checks.
		return nil, classify(err, true)
	}
	return ev, nil
}

func (c *Client) update(ctx context.Context, m provider.Mutation) (provider.Result, error) {
	if m.Target == nil || m.Before == nil || m.After == nil {
		return provider.Result{}, provider.Errorf(provider.KindInvalid, "update without the current event")
	}
	seriesID := m.Target.Ref
	if len(m.Target.Events) > 0 && m.Target.Events[0].RecurrenceID != "" {
		// The target is an override object: its series has the ID before "_".
		seriesID, _, _ = strings.Cut(m.Target.Ref, "_")
	}
	var id, etag string
	switch m.Scope {
	case "", calendar.ScopeEntireSeries:
		id, etag = m.Target.Ref, m.Target.ETag
	case calendar.ScopeThisOccurrence:
		id = instanceID(seriesID, m.RecurrenceID)
		if len(m.Target.Events) > 0 && m.Target.Events[0].RecurrenceID == m.RecurrenceID {
			id, etag = m.Target.Ref, m.Target.ETag
		}
	default:
		return provider.Result{}, provider.Errorf(provider.KindUnsupported, "recurrence scope %q", m.Scope)
	}
	if m.Op == "respond" {
		return c.respond(ctx, m, id, etag)
	}
	p, err := patchOf(m.Before, m.After, m.Zone, m.NewID)
	if err != nil {
		return provider.Result{}, err
	}
	if p.Attendees != nil {
		// A patch replaces the whole list: the guests who stay go back as
		// Google has them, with what Chronicle does not model.
		now, err := c.read(ctx, m.CalendarID, id)
		if err != nil {
			return provider.Result{}, err
		}
		p.Attendees = keepGuests(now.Attendees, p.Attendees, m.Before.Attendees, m.After.Attendees)
		// An answer given in between is not overwritten.
		etag = cmp.Or(etag, now.Etag)
	}
	ev, err := c.patch(ctx, m, id, etag, p)
	if err != nil {
		return provider.Result{}, err
	}
	return c.result(ev)
}

// read reads an event as Google has it.
func (c *Client) read(ctx context.Context, calendarID, id string) (*gcal.Event, error) {
	ev, err := c.svc.Events.Get(calendarID, id).Context(ctx).Do()
	if err != nil {
		return nil, classify(err, false)
	}
	return ev, nil
}

// respond writes the owner's answer. A patch replaces the guest list, so the
// whole list goes back as it was just read, on the condition that the event is
// still the same, with only the owner's answer changed. Only when Google left
// guests out of what was read is the owner's entry sent alone.
func (c *Client) respond(ctx context.Context, m provider.Mutation, id, etag string) (provider.Result, error) {
	now, err := c.read(ctx, m.CalendarID, id)
	if err != nil {
		return provider.Result{}, err
	}
	i := slices.IndexFunc(now.Attendees, func(a *gcal.EventAttendee) bool { return a.Self })
	if i < 0 {
		return provider.Result{}, provider.Errorf(provider.KindConflict, "the calendar's owner is not invited to this event")
	}
	me := *now.Attendees[i]
	me.ResponseStatus = responseTo(m.Response)
	p := &gcal.Event{Attendees: slices.Clone(now.Attendees)}
	p.Attendees[i] = &me
	if now.AttendeesOmitted {
		p = &gcal.Event{Attendees: []*gcal.EventAttendee{&me}, AttendeesOmitted: true}
	}
	ev, err := c.patch(ctx, m, id, cmp.Or(etag, now.Etag), p)
	if err != nil {
		return provider.Result{}, err
	}
	res, err := c.result(ev)
	if err == nil {
		res.GuestsMissing = calendar.Lacks(addresses(now.Attendees), addresses(ev.Attendees))
	}
	return res, err
}

func addresses(in []*gcal.EventAttendee) []calendar.Attendee {
	out := make([]calendar.Attendee, len(in))
	for i, a := range in {
		out[i].Email = a.Email
	}
	return out
}

// endSeries ends the series before the occurrence.
func (c *Client) endSeries(ctx context.Context, m provider.Mutation) (provider.Result, error) {
	if len(m.Target.Events) == 0 {
		return provider.Result{}, provider.Errorf(provider.KindInvalid, "the series is not in the event")
	}
	head, _, err := calendar.SplitRecurrence(&m.Target.Events[0], m.RecurrenceID, m.Zone)
	if err != nil {
		return provider.Result{}, provider.Errorf(provider.KindInvalid, "%v", err)
	}
	ev, err := c.patch(ctx, m, m.Target.Ref, m.Target.ETag, &gcal.Event{Recurrence: head,
		ExtendedProperties: &gcal.EventExtendedProperties{Private: map[string]string{endedBy: m.NewID}}})
	if err != nil {
		return provider.Result{}, err
	}
	return c.result(ev)
}

func (c *Client) delete(ctx context.Context, m provider.Mutation) (provider.Result, error) {
	if m.Target == nil {
		return provider.Result{}, provider.Errorf(provider.KindInvalid, "delete without the current event")
	}
	seriesID := m.Target.Ref
	if len(m.Target.Events) > 0 && m.Target.Events[0].RecurrenceID != "" {
		seriesID, _, _ = strings.Cut(m.Target.Ref, "_")
	}
	switch m.Scope {
	case "", calendar.ScopeEntireSeries:
		call := c.svc.Events.Delete(m.CalendarID, seriesID).SendUpdates(sendUpdates(m.SendUpdates)).Context(ctx)
		if seriesID == m.Target.Ref && m.Target.ETag != "" {
			call.Header().Set("If-Match", m.Target.ETag)
		}
		if err := call.Do(); err != nil {
			if provider.KindOf(classify(err, false)) == provider.KindNotFound {
				return provider.Result{Deleted: []string{seriesID}, Missing: true}, nil
			}
			return provider.Result{}, classify(err, true)
		}
		return provider.Result{Deleted: []string{seriesID}}, nil
	case calendar.ScopeThisOccurrence:
		id, etag := instanceID(seriesID, m.RecurrenceID), ""
		if len(m.Target.Events) > 0 && m.Target.Events[0].RecurrenceID == m.RecurrenceID {
			id, etag = m.Target.Ref, m.Target.ETag
		}
		ev, err := c.patch(ctx, m, id, etag, &gcal.Event{Status: calendar.StatusCancelled})
		if err != nil {
			return provider.Result{}, err
		}
		return c.result(ev)
	case calendar.ScopeThisAndFuture:
		return c.endSeries(ctx, m)
	}
	return provider.Result{}, provider.Errorf(provider.KindUnsupported, "recurrence scope %q", m.Scope)
}

// result is what a change that Google made has left.
func (c *Client) result(ev *gcal.Event) (provider.Result, error) {
	obj, err := objectOf(ev)
	if err != nil {
		return provider.Result{}, &provider.Error{Kind: provider.KindInvalid, Uncertain: true,
			Msg: "Google took the change, but returned an event that cannot be read", Err: err}
	}
	return provider.Result{Objects: []provider.Object{obj}, UID: obj.Events[0].UID, RecurrenceID: obj.Events[0].RecurrenceID}, nil
}

// Watch asks Google to POST to address whenever an event of the calendar
// changes, for at most ttl. token comes back with every notification, as
// X-Goog-Channel-Token. It returns Google's ID of the watched resource,
// needed to stop the channel, and when the channel expires.
func (c *Client) Watch(ctx context.Context, calendarID, channelID, address, token string, ttl time.Duration) (string, time.Time, error) {
	ch, err := c.svc.Events.Watch(calendarID, &gcal.Channel{
		Id: channelID, Type: "web_hook", Address: address, Token: token,
		Params: map[string]string{"ttl": strconv.FormatInt(int64(ttl.Seconds()), 10)},
	}).Context(ctx).Do()
	if err != nil {
		return "", time.Time{}, classify(err, false)
	}
	return ch.ResourceId, time.UnixMilli(ch.Expiration), nil
}

// StopWatch stops a channel Watch opened. A channel Google no longer knows
// is not an error.
func (c *Client) StopWatch(ctx context.Context, channelID, resourceID string) error {
	err := c.svc.Channels.Stop(&gcal.Channel{Id: channelID, ResourceId: resourceID}).Context(ctx).Do()
	if err != nil && provider.KindOf(classify(err, false)) != provider.KindNotFound {
		return classify(err, false)
	}
	return nil
}

// classify turns a Google API error into a provider error. mutating says the
// request may have changed data, so a transport failure is uncertain.
func classify(err error, mutating bool) error {
	if err == nil {
		return nil
	}
	var ge *googleapi.Error
	if errors.As(err, &ge) {
		e := provider.FromStatus(ge.Code, googleMessage(ge), ge.Header)
		if ge.Code == http.StatusForbidden {
			for _, item := range ge.Errors {
				if item.Reason == "rateLimitExceeded" || item.Reason == "userRateLimitExceeded" {
					e.Kind = provider.KindRateLimited
					if e.RetryAfter == 0 {
						e.RetryAfter = 30 * time.Second
					}
				}
			}
		}
		e.Err = err
		return e
	}
	var re *oauth2.RetrieveError
	if errors.As(err, &re) {
		switch re.ErrorCode {
		case "invalid_grant", "unauthorized_client", "invalid_client":
			return &provider.Error{Kind: provider.KindAuth, Msg: "Google refused the stored authorization (" + re.ErrorCode + "); reconnect the account"}
		}
		return &provider.Error{Kind: provider.KindTransient, Msg: "refreshing the Google access token failed"}
	}
	if errors.Is(err, context.Canceled) {
		return err
	}
	var ue *url.Error
	var ne net.Error
	if errors.As(err, &ue) || errors.As(err, &ne) || errors.Is(err, context.DeadlineExceeded) {
		return &provider.Error{Kind: provider.KindTransient, Msg: "Google could not be reached", Uncertain: mutating, Err: err}
	}
	// Such as an answer that cannot be read.
	return &provider.Error{Kind: provider.KindPermanent, Msg: "Google request failed", Uncertain: mutating, Err: err}
}

func googleMessage(ge *googleapi.Error) string {
	msg := ge.Message
	if msg == "" && len(ge.Errors) > 0 {
		msg = ge.Errors[0].Message
	}
	if len(msg) > 300 {
		msg = msg[:300]
	}
	return msg
}

// Revoke revokes a refresh token at Google.
func Revoke(ctx context.Context, hc *http.Client, refreshToken string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, RevokeURL, strings.NewReader(url.Values{"token": {refreshToken}}.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := hc.Do(req)
	if err != nil {
		return err
	}
	_ = resp.Body.Close()
	if resp.StatusCode >= 300 && resp.StatusCode != http.StatusBadRequest {
		return fmt.Errorf("google: revoke answered %d", resp.StatusCode)
	}
	return nil
}
