// Package caldav is the CalDAV adapter: RFC 6764 discovery, sync with
// sync-collection (RFC 6578) or, where a server lacks it, ETag comparison,
// and changes with If-Match / If-None-Match preconditions.
//
// Requests only ever go to the origin of the account's URL: redirects are
// not followed, and an href naming another host is refused, so credentials
// never leave for a server the account did not name.
package caldav

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/url"
	"path"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	xical "github.com/aurimasniekis/go-x/ical"
	"github.com/emersion/go-ical"
	"github.com/emersion/go-webdav"
	"github.com/emersion/go-webdav/caldav"

	"github.com/aurimasniekis/go-chronicle/internal/calendar"
	"github.com/aurimasniekis/go-chronicle/internal/provider"
)

// Config connects one CalDAV account.
type Config struct {
	// URL is the server or calendar home URL the person entered.
	URL      string
	Username string
	Password string
	// Email is the account's calendar address, to find its attendee entry.
	Email string
	// HTTP is the client: one that enforces the network policy, does not
	// follow redirects and has a timeout.
	HTTP *http.Client
	// Now is the clock (tests).
	Now func() time.Time
}

// Client is a connected CalDAV account.
type Client struct {
	cfg    Config
	origin *url.URL
	dav    *caldav.Client
	hc     webdav.HTTPClient
	// home is the calendar home set, once discovered.
	home string
}

// sameOrigin wraps the HTTP client: it refuses requests to another origin
// and adds credentials.
type sameOrigin struct {
	c        *http.Client
	origin   *url.URL
	user, pw string
}

func (s *sameOrigin) Do(req *http.Request) (*http.Response, error) {
	if !strings.EqualFold(req.URL.Scheme, s.origin.Scheme) || !strings.EqualFold(req.URL.Host, s.origin.Host) {
		return nil, provider.Errorf(provider.KindForbidden, "the server pointed to another host (%s); Chronicle only talks to %s", req.URL.Host, s.origin.Host)
	}
	if s.user != "" || s.pw != "" {
		req.SetBasicAuth(s.user, s.pw)
	}
	req.Header.Set("User-Agent", "Chronicle")
	return s.c.Do(req)
}

// New prepares a client; it makes no request.
func New(cfg Config) (*Client, error) {
	u, err := url.Parse(strings.TrimSpace(cfg.URL))
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return nil, provider.Errorf(provider.KindInvalid, "the CalDAV URL must be an http(s) URL")
	}
	if u.User != nil {
		return nil, provider.Errorf(provider.KindInvalid, "put the username and password in their own fields, not in the URL")
	}
	if cfg.HTTP == nil {
		cfg.HTTP = &http.Client{Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	origin := &url.URL{Scheme: u.Scheme, Host: u.Host}
	hc := &sameOrigin{c: cfg.HTTP, origin: origin, user: cfg.Username, pw: cfg.Password}
	dav, err := caldav.NewClient(hc, u.String())
	if err != nil {
		return nil, provider.Errorf(provider.KindInvalid, "the CalDAV URL: %v", err)
	}
	return &Client{cfg: cfg, origin: origin, dav: dav, hc: hc}, nil
}

// SetHome sets a known calendar home, skipping discovery.
func (c *Client) SetHome(home string) { c.home = home }

// Home returns the calendar home set found by Discover.
func (c *Client) Home() string { return c.home }

// Discover finds the calendar home set: from the URL as given, then
// /.well-known/caldav (following one same-origin redirect), then /.
func (c *Client) Discover(ctx context.Context) (string, error) {
	if c.home != "" {
		return c.home, nil
	}
	u, _ := url.Parse(c.cfg.URL)
	candidates := []string{u.String()}
	if wk, err := c.wellKnown(ctx); err == nil && wk != "" {
		candidates = append(candidates, wk)
	} else if provider.KindOf(err) == provider.KindAuth {
		return "", err
	}
	candidates = append(candidates, c.origin.String()+"/")
	var firstErr error
	for _, cand := range candidates {
		dav, err := caldav.NewClient(c.hc, cand)
		if err != nil {
			continue
		}
		principal, err := dav.FindCurrentUserPrincipal(ctx)
		if err == nil {
			home, herr := dav.FindCalendarHomeSet(ctx, principal)
			if herr == nil && home != "" {
				c.home = home
				c.dav = dav
				return home, nil
			}
			err = herr
		}
		err = classify(err, false)
		if provider.KindOf(err) == provider.KindAuth {
			return "", err
		}
		if firstErr == nil {
			firstErr = err
		}
		// The URL may be a calendar home or a calendar itself.
		if cals, ferr := dav.FindCalendars(ctx, ""); ferr == nil && len(cals) > 0 {
			c.home, c.dav = u.Path, dav
			return c.home, nil
		}
	}
	if firstErr == nil {
		firstErr = provider.Errorf(provider.KindNotFound, "no CalDAV calendar home was found")
	}
	return "", firstErr
}

func (c *Client) wellKnown(ctx context.Context) (string, error) {
	req, err := http.NewRequestWithContext(ctx, "PROPFIND", c.origin.String()+"/.well-known/caldav", strings.NewReader(
		`<?xml version="1.0" encoding="utf-8"?><propfind xmlns="DAV:"><prop><current-user-principal/></prop></propfind>`))
	if err != nil {
		return "", err
	}
	req.Header.Set("Depth", "0")
	req.Header.Set("Content-Type", "application/xml; charset=utf-8")
	resp, err := c.hc.Do(req)
	if err != nil {
		return "", classify(err, false)
	}
	_ = resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusUnauthorized:
		return "", provider.FromStatus(resp.StatusCode, "the server refused the username or password", nil)
	case resp.StatusCode >= 300 && resp.StatusCode < 400:
		loc, err := resp.Location()
		if err != nil || !strings.EqualFold(loc.Host, c.origin.Host) || loc.Scheme != c.origin.Scheme {
			return "", provider.Errorf(provider.KindNotFound, "the well-known URL redirects elsewhere")
		}
		return loc.String(), nil
	case resp.StatusCode == http.StatusMultiStatus:
		return c.origin.String() + "/.well-known/caldav", nil
	}
	return "", provider.Errorf(provider.KindNotFound, "no well-known CalDAV URL")
}

// ListCalendars lists the calendars that hold events.
func (c *Client) ListCalendars(ctx context.Context) ([]provider.CalendarInfo, error) {
	home, err := c.Discover(ctx)
	if err != nil {
		return nil, err
	}
	cals, err := c.dav.FindCalendars(ctx, home)
	if err != nil {
		return nil, classify(err, false)
	}
	zones := c.calendarZones(ctx, home)
	var out []provider.CalendarInfo
	for _, cal := range cals {
		if len(cal.SupportedComponentSet) > 0 && !slices.Contains(cal.SupportedComponentSet, ical.CompEvent) {
			continue
		}
		name := cal.Name
		if name == "" {
			name = path.Base(strings.TrimSuffix(cal.Path, "/"))
		}
		color := cal.Color
		if len(color) == 9 {
			color = color[:7]
		}
		role := "owner"
		if cal.ReadOnly {
			role = "reader"
		}
		out = append(out, provider.CalendarInfo{
			ProviderID: cal.Path, Name: name, Description: cal.Description, Color: color, AccessRole: role, Timezone: zones[cal.Path],
			Capabilities: provider.Capabilities{
				Read: true, Write: !cal.ReadOnly, Attendees: false, ThisAndFuture: !cal.ReadOnly, IncrementalSync: true,
			},
		})
	}
	return out, nil
}

// Sync uses sync-collection when the server supports it, else compares
// ETags. A token starting with "etag:" marks a calendar without
// sync-collection support.
func (c *Client) Sync(ctx context.Context, req provider.SyncRequest) (provider.SyncResult, error) {
	if _, err := c.Discover(ctx); err != nil {
		return provider.SyncResult{}, err
	}
	if !strings.HasPrefix(req.Token, "etag:") {
		res, err := c.syncCollection(ctx, req)
		if err == nil {
			return res, nil
		}
		switch provider.KindOf(err) {
		case provider.KindSyncTokenExpired, provider.KindAuth, provider.KindTransient, provider.KindRateLimited:
			return res, err
		}
		if req.Token != "" {
			// The token was refused for another reason: start over.
			return res, &provider.Error{Kind: provider.KindSyncTokenExpired, Msg: "the server refused the sync token", Err: err}
		}
	}
	return c.syncETags(ctx, req)
}

func (c *Client) syncCollection(ctx context.Context, req provider.SyncRequest) (provider.SyncResult, error) {
	res := provider.SyncResult{Full: req.Token == ""}
	q := &caldav.SyncQuery{CompRequest: caldav.CalendarCompRequest{Name: ical.CompCalendar, AllProps: true, AllComps: true}, SyncToken: req.Token}
	sr, err := c.dav.SyncCollection(ctx, req.CalendarID, q)
	if err != nil && (sr == nil || sr.SyncToken == "") {
		e := classify(err, false)
		if req.Token != "" && (statusOf(err) == http.StatusForbidden || statusOf(err) == http.StatusConflict) && strings.Contains(err.Error(), "valid-sync-token") {
			return res, &provider.Error{Kind: provider.KindSyncTokenExpired, Msg: "the sync token expired", Err: err}
		}
		return res, e
	}
	if sr.SyncToken == "" {
		return res, provider.Errorf(provider.KindUnsupported, "the server returned no sync token")
	}
	res.Token = sr.SyncToken
	var missing []string
	for _, o := range sr.Updated {
		if res.Full {
			res.Seen = append(res.Seen, o.Path)
		}
		if o.Data == nil {
			if req.Known != nil && o.ETag != "" && req.Known[o.Path] == quoteETag(o.ETag) {
				continue
			}
			missing = append(missing, o.Path)
			continue
		}
		if req.Known != nil && o.ETag != "" && req.Known[o.Path] == quoteETag(o.ETag) && !res.Full {
			continue
		}
		if obj, err := c.object(o); err == nil {
			res.Changed = append(res.Changed, obj)
		}
	}
	more, err := c.multiGet(ctx, req.CalendarID, missing)
	if err != nil {
		return res, err
	}
	res.Changed = append(res.Changed, more...)
	res.Deleted = append(res.Deleted, sr.Deleted...)
	return res, nil
}

// syncETags lists every object's ETag and fetches those that changed.
func (c *Client) syncETags(ctx context.Context, req provider.SyncRequest) (provider.SyncResult, error) {
	res := provider.SyncResult{Full: true, Token: "etag:"}
	q := &caldav.CalendarQuery{
		CompRequest: caldav.CalendarCompRequest{Name: ical.CompCalendar},
		CompFilter:  caldav.CompFilter{Name: ical.CompCalendar, Comps: []caldav.CompFilter{{Name: ical.CompEvent}}},
	}
	objs, err := c.dav.QueryCalendar(ctx, req.CalendarID, q)
	if err != nil {
		return res, classify(err, false)
	}
	var changed []string
	for _, o := range objs {
		res.Seen = append(res.Seen, o.Path)
		if req.Known == nil || o.ETag == "" || req.Known[o.Path] != quoteETag(o.ETag) {
			changed = append(changed, o.Path)
		}
	}
	more, err := c.multiGet(ctx, req.CalendarID, changed)
	if err != nil {
		return res, err
	}
	res.Changed = more
	return res, nil
}

func (c *Client) multiGet(ctx context.Context, cal string, paths []string) ([]provider.Object, error) {
	var out []provider.Object
	for chunk := range slices.Chunk(paths, 100) {
		objs, err := c.dav.MultiGetCalendar(ctx, cal, &caldav.CalendarMultiGet{
			Paths: chunk, CompRequest: caldav.CalendarCompRequest{Name: ical.CompCalendar, AllProps: true, AllComps: true},
		})
		if err != nil {
			return nil, classify(err, false)
		}
		for _, o := range objs {
			if o.Data == nil {
				continue
			}
			if obj, err := c.object(o); err == nil {
				out = append(out, obj)
			}
		}
	}
	return out, nil
}

func (c *Client) object(o caldav.CalendarObject) (provider.Object, error) {
	raw, err := encode(o.Data)
	if err != nil {
		return provider.Object{}, err
	}
	return c.objectOf(o.Path, o.ETag, raw)
}

// quoteETag returns the ETag as HTTP headers carry it: go-webdav strips
// the quotes from multistatus getetag values.
func quoteETag(etag string) string {
	if etag == "" || strings.HasPrefix(etag, `"`) || strings.HasPrefix(etag, "W/") {
		return etag
	}
	return `"` + etag + `"`
}

// propEndedBy is the property of a series that holds provider.Object.EndedBy.
// Calendar apps keep properties they do not know and do not show them.
const propEndedBy = "X-CHRONICLE-ENDED-BY"

func (c *Client) objectOf(ref, etag string, raw []byte) (provider.Object, error) {
	etag = quoteETag(etag)
	cal, err := decode(raw)
	if err != nil {
		return provider.Object{}, err
	}
	evs, err := normalizeAll(cal, c.cfg.Email, time.UTC)
	if err != nil {
		return provider.Object{}, err
	}
	for i := range evs {
		evs[i].ProviderID = ref
	}
	obj := provider.Object{Ref: ref, ETag: etag, Raw: raw, Events: evs}
	if master, _ := split(cal); master != nil {
		if p := master.Props.Get(propEndedBy); p != nil {
			obj.EndedBy = p.Value
		}
	}
	return obj, nil
}

// Get reads one object.
func (c *Client) Get(ctx context.Context, _, ref string) (*provider.Object, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.resolve(ref), nil)
	if err != nil {
		return nil, unbuilt()
	}
	req.Header.Set("Accept", ical.MIMEType)
	resp, err := c.hc.Do(req)
	if err != nil {
		return nil, classify(err, false)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, provider.FromStatus(resp.StatusCode, "reading the event failed", resp.Header)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, classify(err, false)
	}
	obj, err := c.objectOf(ref, resp.Header.Get("ETag"), raw)
	if err != nil {
		return nil, provider.Errorf(provider.KindInvalid, "the server returned an event that cannot be read: %v", err)
	}
	return &obj, nil
}

// NewRef is the path a create writes to.
func (c *Client) NewRef(calendarID, newID string) string { return objectPath(calendarID, newID) }

// OccurrenceRef is "": an object holds its series and every occurrence of it.
func (c *Client) OccurrenceRef(_, _ string) string { return "" }

// Locate reads one object, nil when the server lists the calendar without it.
func (c *Client) Locate(ctx context.Context, calendarID, ref string) (*provider.Object, error) {
	obj, err := c.Get(ctx, calendarID, ref)
	if provider.KindOf(err) != provider.KindNotFound {
		return obj, err
	}
	listed, err := c.lists(ctx, calendarID, ref)
	if err != nil {
		return nil, err
	}
	if listed {
		return nil, provider.Errorf(provider.KindTransient, "the server lists the event but does not return it")
	}
	return nil, nil
}

// lists tells whether the server's listing of a calendar has the object ref. A
// listing counts only when it is complete and names the calendar itself.
func (c *Client) lists(ctx context.Context, calendarID, ref string) (bool, error) {
	req, err := http.NewRequestWithContext(ctx, "PROPFIND", c.resolve(calendarID), strings.NewReader(
		`<?xml version="1.0" encoding="utf-8"?><propfind xmlns="DAV:"><prop><getetag/></prop></propfind>`))
	if err != nil {
		return false, unbuilt()
	}
	req.Header.Set("Depth", "1")
	req.Header.Set("Content-Type", "application/xml; charset=utf-8")
	resp, err := c.hc.Do(req)
	if err != nil {
		return false, classify(err, false)
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return false, provider.FromStatus(resp.StatusCode, "reading the calendar failed", resp.Header)
	}
	unreadable := provider.Errorf(provider.KindTransient, "the server returned no complete list of the calendar")
	if resp.StatusCode != http.StatusMultiStatus {
		return false, unreadable
	}
	var ms struct {
		XMLName   xml.Name `xml:"DAV: multistatus"`
		Responses []struct {
			Hrefs  []string `xml:"DAV: href"`
			Status string   `xml:"DAV: status"`
		} `xml:"DAV: response"`
	}
	if err := xml.NewDecoder(io.LimitReader(resp.Body, 64<<20)).Decode(&ms); err != nil {
		return false, unreadable
	}
	self, listed := false, false
	for _, r := range ms.Responses {
		for _, h := range r.Hrefs {
			u, err := url.Parse(strings.TrimSpace(h))
			if err != nil {
				return false, unreadable
			}
			switch path.Base(u.Path) {
			case path.Base(calendarID):
				// Such as 507 when the server cuts the list off.
				if f := strings.Fields(r.Status); len(f) > 1 && f[1][0] != '2' {
					return false, unreadable
				}
				self = true
			case path.Base(ref):
				listed = true
			}
		}
	}
	if !self {
		return false, unreadable
	}
	return listed, nil
}

// resolve is the address of ref, a decoded path on the account's server.
func (c *Client) resolve(ref string) string {
	return (&url.URL{Scheme: c.origin.Scheme, Host: c.origin.Host, Path: ref}).String()
}

// unbuilt is told when a request cannot be made: Go's reason quotes the address.
func unbuilt() error {
	return provider.Errorf(provider.KindPermanent, "the request to the CalDAV server cannot be built")
}

// objectPath is where an object with this ID is created: a name derived from
// the ID, so a retried create finds the first attempt's object.
func objectPath(calendarID, id string) string {
	name := id
	if !safeName(name) {
		sum := sha256.Sum256([]byte(id))
		name = hex.EncodeToString(sum[:16])
	}
	if !strings.HasSuffix(calendarID, "/") {
		calendarID += "/"
	}
	return calendarID + name + ".ics"
}

func safeName(s string) bool {
	if s == "" || len(s) > 200 {
		return false
	}
	for _, r := range s {
		if !nameRune(r) {
			return false
		}
	}
	return true
}

// put writes an object; etag "" creates it (If-None-Match: *).
func (c *Client) put(ctx context.Context, ref, etag string, cal *ical.Calendar) (provider.Object, error) {
	raw, err := encode(cal)
	if err != nil {
		return provider.Object{}, provider.Errorf(provider.KindInvalid, "%v", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, c.resolve(ref), bytes.NewReader(raw))
	if err != nil {
		return provider.Object{}, unbuilt()
	}
	req.Header.Set("Content-Type", ical.MIMEType+"; charset=utf-8")
	if etag == "" {
		req.Header.Set("If-None-Match", "*")
	} else {
		req.Header.Set("If-Match", etag)
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		return provider.Object{}, classify(err, true)
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	_ = resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return provider.Object{}, provider.FromStatus(resp.StatusCode, "the server refused the change", resp.Header)
	}
	newTag := resp.Header.Get("ETag")
	if newTag == "" {
		// The server changed the data as it stored it: read it back.
		obj, err := c.Get(ctx, "", ref)
		if err != nil {
			return provider.Object{}, &provider.Error{Kind: provider.KindTransient, Uncertain: true,
				Msg: "the server took the change, but the event could not be read back", Err: err}
		}
		return *obj, nil
	}
	obj, err := c.objectOf(ref, newTag, raw)
	if err != nil {
		return provider.Object{}, &provider.Error{Kind: provider.KindInvalid, Uncertain: true,
			Msg: "the server took the change, but the event cannot be read", Err: err}
	}
	return obj, nil
}

// remove deletes an object. noReply asks a server that schedules by itself
// (RFC 6638) not to answer the organizer for an invited owner. missing: the
// server does not find the object.
func (c *Client) remove(ctx context.Context, ref, etag string, noReply bool) (missing bool, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, c.resolve(ref), nil)
	if err != nil {
		return false, unbuilt()
	}
	if etag != "" {
		req.Header.Set("If-Match", etag)
	}
	if noReply {
		req.Header.Set("Schedule-Reply", "F")
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		return false, classify(err, true)
	}
	_ = resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return true, nil
	}
	if resp.StatusCode/100 != 2 {
		return false, provider.FromStatus(resp.StatusCode, "the server refused to delete the event", resp.Header)
	}
	return false, nil
}

// Apply makes a change.
func (c *Client) Apply(ctx context.Context, m provider.Mutation) (provider.Result, error) {
	if m.Zone == nil {
		m.Zone = time.UTC
	}
	w := &timeWriter{def: m.Zone, zones: map[string]*time.Location{}}
	now := c.cfg.Now()
	switch m.Op {
	case "create":
		cal := newCalendar()
		comp := ical.NewComponent(ical.CompEvent)
		uid := m.After.UID
		if uid == "" {
			uid = m.NewID + "@chronicle"
		}
		comp.Props.SetText(ical.PropUID, uid)
		if err := w.setFields(comp, nil, m.After, now); err != nil {
			return provider.Result{}, provider.Errorf(provider.KindInvalid, "%v", err)
		}
		cal.Children = append(cal.Children, comp)
		w.addTimezones(cal, now)
		ref := objectPath(m.CalendarID, m.NewID)
		obj, err := c.put(ctx, ref, "", cal)
		if provider.KindOf(err) == provider.KindConflict {
			// The name is taken: an earlier attempt made it.
			if got, gerr := c.Get(ctx, m.CalendarID, ref); gerr == nil && got.Events[0].UID == uid {
				return provider.Result{Objects: []provider.Object{*got}, UID: uid}, nil
			}
		}
		var refused *provider.Error
		if m.After.UID == "" && errors.As(err, &refused) && refused.Status == http.StatusConflict {
			// The event has a UID of its own, so there is nothing it can collide
			// with: the server has no such calendar. Nothing was written.
			refused.Kind = provider.KindPermanent
		}
		if err != nil {
			return provider.Result{}, err
		}
		return provider.Result{Objects: []provider.Object{obj}, UID: uid}, nil
	case "update", "respond", "delete":
		if m.Target == nil {
			return provider.Result{}, provider.Errorf(provider.KindInvalid, "%s without the current event", m.Op)
		}
		return c.change(ctx, m, w, now)
	}
	return provider.Result{}, provider.Errorf(provider.KindUnsupported, "operation %q", m.Op)
}

func (c *Client) change(ctx context.Context, m provider.Mutation, w *timeWriter, now time.Time) (provider.Result, error) {
	cal, err := decode(m.Target.Raw)
	if err != nil {
		return provider.Result{}, provider.Errorf(provider.KindInvalid, "%v", err)
	}
	master, overrides := split(cal)
	scope := m.Scope
	if m.RecurrenceID == "" {
		scope = calendar.ScopeEntireSeries
	}
	if scope == calendar.ScopeEntireSeries && m.Op == "delete" {
		missing, err := c.remove(ctx, m.Target.Ref, m.Target.ETag, m.Moved)
		if err != nil {
			return provider.Result{}, err
		}
		return provider.Result{Deleted: []string{m.Target.Ref}, Missing: missing, UID: m.UID}, nil
	}
	switch scope {
	case calendar.ScopeEntireSeries:
		target := master
		if target == nil && len(overrides) > 0 {
			target = overrides[0]
		}
		if err := w.setFields(target, m.Before, m.After, now); err != nil {
			return provider.Result{}, provider.Errorf(provider.KindInvalid, "%v", err)
		}
	case calendar.ScopeThisOccurrence:
		ov := findOverride(overrides, m.RecurrenceID, w.def)
		if m.Op == "delete" {
			if master == nil {
				return provider.Result{}, provider.Errorf(provider.KindUnsupported, "the occurrence has no series in this object")
			}
			removeComponent(cal, ov)
			ex, err := w.recurrenceIDProp(master, m.RecurrenceID)
			if err != nil {
				return provider.Result{}, provider.Errorf(provider.KindInvalid, "%v", err)
			}
			ex.Name = ical.PropExceptionDates
			master.Props.Add(ex)
			bumpSequence(master, now)
			break
		}
		if ov == nil {
			if master == nil {
				return provider.Result{}, provider.Errorf(provider.KindNotFound, "the series of the occurrence is not in the object")
			}
			ov = ical.NewComponent(ical.CompEvent)
			for name, props := range master.Props {
				switch name {
				case ical.PropRecurrenceRule, ical.PropRecurrenceDates, ical.PropExceptionDates:
					continue
				}
				// The parameters too: a response changes the override's own.
				ov.Props[name] = slices.Clone(props)
				for i := range ov.Props[name] {
					ov.Props[name][i].Params = maps.Clone(ov.Props[name][i].Params)
				}
			}
			ov.Children = append(ov.Children, master.Children...)
			rid, err := w.recurrenceIDProp(master, m.RecurrenceID)
			if err != nil {
				return provider.Result{}, provider.Errorf(provider.KindInvalid, "%v", err)
			}
			ov.Props.Set(rid)
			cal.Children = append(cal.Children, ov)
			before := m.Before.Clone()
			// The new override starts as a copy of the master: write the
			// occurrence's own times as well as the changes.
			before.Start, before.End = calendar.EventTime{}, calendar.EventTime{}
			if err := w.setFields(ov, before, m.After, now); err != nil {
				return provider.Result{}, provider.Errorf(provider.KindInvalid, "%v", err)
			}
			if m.Op == "respond" {
				// Only the organizer raises the sequence.
				xical.SetText(ov.Props, ical.PropSequence, cmp.Or(text(master, ical.PropSequence), "0"))
			}
		} else if err := w.setFields(ov, m.Before, m.After, now); err != nil {
			return provider.Result{}, provider.Errorf(provider.KindInvalid, "%v", err)
		}
	case calendar.ScopeThisAndFuture:
		if m.Op != "delete" {
			return provider.Result{}, provider.Errorf(provider.KindUnsupported, "recurrence scope %q", scope)
		}
		return c.endSeries(ctx, m, w, cal, master, overrides, now)
	default:
		return provider.Result{}, provider.Errorf(provider.KindUnsupported, "recurrence scope %q", scope)
	}
	w.addTimezones(cal, now)
	obj, err := c.put(ctx, m.Target.Ref, m.Target.ETag, cal)
	if err != nil {
		return provider.Result{}, err
	}
	return provider.Result{Objects: []provider.Object{obj}, UID: m.UID, RecurrenceID: m.RecurrenceID}, nil
}

// endSeries ends the series before the occurrence.
func (c *Client) endSeries(ctx context.Context, m provider.Mutation, w *timeWriter, cal *ical.Calendar, master *ical.Component, overrides []*ical.Component, now time.Time) (provider.Result, error) {
	if master == nil {
		return provider.Result{}, provider.Errorf(provider.KindNotFound, "the series is not in the object")
	}
	at, err := calendar.ParseRecurrenceKey(m.RecurrenceID)
	if err != nil {
		return provider.Result{}, provider.Errorf(provider.KindInvalid, "%v", err)
	}
	cut := at.Instant(w.def)
	ev, err := normalize(master, c.cfg.Email, w.def)
	if err != nil {
		return provider.Result{}, provider.Errorf(provider.KindInvalid, "%v", err)
	}
	head, _, err := calendar.SplitRecurrence(&ev, m.RecurrenceID, w.def)
	if err != nil {
		return provider.Result{}, provider.Errorf(provider.KindInvalid, "%v", err)
	}
	ended := ev.Clone()
	ended.Recurrence = head
	if err := w.setFields(master, &ev, ended, now); err != nil {
		return provider.Result{}, provider.Errorf(provider.KindInvalid, "%v", err)
	}
	mark := ical.NewProp(propEndedBy)
	mark.Value = m.NewID
	master.Props.Set(mark)
	for _, ov := range overrides {
		if r := ov.Props.Get(ical.PropRecurrenceID); r != nil {
			if rt, err := timeProp(r, w.def); err == nil {
				if i, err := rt.Instant(w.def); err == nil && !i.Before(cut) {
					removeComponent(cal, ov)
				}
			}
		}
	}
	w.addTimezones(cal, now)
	obj, err := c.put(ctx, m.Target.Ref, m.Target.ETag, cal)
	if err != nil {
		return provider.Result{}, err
	}
	return provider.Result{Objects: []provider.Object{obj}, UID: m.UID}, nil
}

func split(cal *ical.Calendar) (master *ical.Component, overrides []*ical.Component) {
	for _, c := range cal.Children {
		if c.Name != ical.CompEvent {
			continue
		}
		if c.Props.Get(ical.PropRecurrenceID) == nil {
			if master == nil {
				master = c
			}
			continue
		}
		overrides = append(overrides, c)
	}
	return master, overrides
}

func findOverride(overrides []*ical.Component, key string, def *time.Location) *ical.Component {
	for _, ov := range overrides {
		r := ov.Props.Get(ical.PropRecurrenceID)
		rt, err := timeProp(r, def)
		if err != nil {
			continue
		}
		if k, err := calendar.RecurrenceKeyOf(rt, def); err == nil && k == key {
			return ov
		}
	}
	return nil
}

func removeComponent(cal *ical.Calendar, comp *ical.Component) {
	if comp == nil {
		return
	}
	cal.Children = slices.DeleteFunc(cal.Children, func(c *ical.Component) bool { return c == comp })
}

func bumpSequence(c *ical.Component, now time.Time) {
	seq := 0
	if s := text(c, ical.PropSequence); s != "" {
		if n, err := strconv.Atoi(strings.TrimSpace(s)); err == nil {
			seq = n
		}
	}
	xical.SetText(c.Props, ical.PropSequence, fmt.Sprint(seq+1))
	c.Props.SetDateTime(ical.PropDateTimeStamp, now.UTC())
	c.Props.SetDateTime(ical.PropLastModified, now.UTC())
}

// statusOf returns the HTTP status of a go-webdav error (its error type is
// internal, so it is read by its Code field).
func statusOf(err error) int {
	for e := err; e != nil; e = errors.Unwrap(e) {
		v := reflect.ValueOf(e)
		if v.Kind() == reflect.Pointer && !v.IsNil() && v.Elem().Kind() == reflect.Struct {
			if f := v.Elem().FieldByName("Code"); f.IsValid() && f.Kind() == reflect.Int {
				return int(f.Int())
			}
		}
	}
	return 0
}

func classify(err error, mutating bool) error {
	if err == nil {
		return nil
	}
	var pe *provider.Error
	if errors.As(err, &pe) {
		return pe
	}
	if code := statusOf(err); code != 0 {
		msg := http.StatusText(code)
		if code == http.StatusUnauthorized {
			msg = "the server refused the username or password"
		}
		e := provider.FromStatus(code, msg, nil)
		e.Err = err
		return e
	}
	if errors.Is(err, context.Canceled) {
		// Not err: an HTTP error quotes the address.
		return context.Canceled
	}
	var ne net.Error
	var ue *url.Error
	if errors.As(err, &ne) || errors.As(err, &ue) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, io.ErrUnexpectedEOF) {
		msg := "the CalDAV server could not be reached"
		if strings.Contains(err.Error(), "blocked address") {
			return &provider.Error{Kind: provider.KindForbidden, Msg: "the CalDAV server's address is not allowed: add its network in Settings → CalDAV", Err: err}
		}
		return &provider.Error{Kind: provider.KindTransient, Msg: msg, Uncertain: mutating, Err: err}
	}
	return &provider.Error{Kind: provider.KindPermanent, Msg: "the CalDAV request failed", Uncertain: mutating, Err: err}
}

// nameRune reports whether r may appear in a generated object name.
func nameRune(r rune) bool {
	return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.'
}
