package caldav

import (
	"bytes"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	xical "github.com/aurimasniekis/go-x/ical"
	"github.com/emersion/go-ical"

	"github.com/aurimasniekis/go-chronicle/internal/calendar"
)

const prodID = "-//Chronicle//Chronicle//EN"

// decode parses an iCalendar object.
func decode(raw []byte) (*ical.Calendar, error) {
	cal, err := ical.NewDecoder(bytes.NewReader(raw)).Decode()
	if err != nil {
		return nil, fmt.Errorf("caldav: invalid iCalendar data: %w", err)
	}
	return cal, nil
}

// encode serializes an iCalendar object.
func encode(cal *ical.Calendar) ([]byte, error) {
	var buf bytes.Buffer
	if err := ical.NewEncoder(&buf).Encode(cal); err != nil {
		return nil, fmt.Errorf("caldav: encoding iCalendar data: %w", err)
	}
	return buf.Bytes(), nil
}

// events returns the VEVENT components, masters first.
func events(cal *ical.Calendar) []*ical.Component {
	var out []*ical.Component
	for _, c := range cal.Children {
		if c.Name == ical.CompEvent {
			out = append(out, c)
		}
	}
	slices.SortStableFunc(out, func(a, b *ical.Component) int {
		ra, rb := a.Props.Get(ical.PropRecurrenceID) != nil, b.Props.Get(ical.PropRecurrenceID) != nil
		switch {
		case ra == rb:
			return 0
		case !ra:
			return -1
		}
		return 1
	})
	return out
}

// normalizeAll converts every VEVENT of an object. self is the account's
// address, to mark its attendee entry; def is the calendar's zone.
func normalizeAll(cal *ical.Calendar, self string, def *time.Location) ([]calendar.Event, error) {
	var out []calendar.Event
	for _, c := range events(cal) {
		e, err := normalize(c, self, def)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("caldav: the object has no VEVENT")
	}
	return out, nil
}

func text(c *ical.Component, name string) string {
	p := c.Props.Get(name)
	if p == nil {
		return ""
	}
	s, err := p.Text()
	if err != nil {
		return p.Value
	}
	return s
}

// timeProp reads DTSTART, DTEND or RECURRENCE-ID. A local time that a
// daylight-saving change skips or repeats is resolved as RFC 5545 says.
func timeProp(p *ical.Prop, def *time.Location) (calendar.EventTime, error) {
	v := strings.TrimSpace(p.Value)
	if p.ValueType() == ical.ValueDate && len(v) > 8 {
		v = v[:8]
	}
	var loc *time.Location
	if tzid := p.Params.Get(ical.ParamTimezoneID); tzid != "" && len(v) > 8 && !strings.HasSuffix(v, "Z") {
		var err error
		if loc, err = zoneOf(tzid); err != nil {
			loc = def
		}
	}
	e, err := xical.ParseEventTimeIn(v, loc)
	if err != nil {
		return calendar.EventTime{}, fmt.Errorf("%w: %q", calendar.ErrInvalidTime, v)
	}
	tz := ""
	if loc != nil {
		tz = loc.String()
	}
	return calendar.FromICal(e, tz), nil
}

// zoneOf maps a TZID to a zone: IANA names, Windows names and the prefixed
// IDs some clients write, such as /freeassociation.sourceforge.net/Europe/Vilnius.
func zoneOf(tzid string) (*time.Location, error) {
	tzid = strings.Trim(tzid, `"`)
	if loc, err := calendar.LoadLocation(tzid); err == nil {
		return loc, nil
	}
	parts := strings.Split(tzid, "/")
	for i := range parts {
		if loc, err := calendar.LoadLocation(strings.Join(parts[i:], "/")); err == nil {
			return loc, nil
		}
	}
	return nil, fmt.Errorf("caldav: unknown time zone %q", tzid)
}

func normalize(c *ical.Component, self string, def *time.Location) (calendar.Event, error) {
	e := calendar.Event{
		UID:         text(c, ical.PropUID),
		Title:       text(c, ical.PropSummary),
		Description: text(c, ical.PropDescription),
		Location:    text(c, ical.PropLocation),
		Status:      strings.ToLower(text(c, ical.PropStatus)),
		URL:         text(c, ical.PropURL),
	}
	if e.UID == "" {
		return e, fmt.Errorf("caldav: a VEVENT has no UID")
	}
	switch e.Status {
	case "", "confirmed":
		e.Status = calendar.StatusConfirmed
	case "tentative", "cancelled":
	default:
		e.Status = calendar.StatusConfirmed
	}
	p := c.Props.Get(ical.PropDateTimeStart)
	if p == nil {
		return e, fmt.Errorf("caldav: event %s has no DTSTART", e.UID)
	}
	var err error
	if e.Start, err = timeProp(p, def); err != nil {
		return e, err
	}
	switch {
	case c.Props.Get(ical.PropDateTimeEnd) != nil:
		if e.End, err = timeProp(c.Props.Get(ical.PropDateTimeEnd), def); err != nil {
			return e, err
		}
	case c.Props.Get(ical.PropDuration) != nil:
		d, derr := c.Props.Get(ical.PropDuration).Duration()
		if derr != nil {
			return e, fmt.Errorf("caldav: event %s has an invalid DURATION", e.UID)
		}
		e.End = addDuration(e.Start, d)
	case e.Start.IsDate():
		e.End = addDuration(e.Start, 24*time.Hour)
	default:
		e.End = e.Start
	}
	if r := c.Props.Get(ical.PropRecurrenceID); r != nil {
		rt, err := timeProp(r, def)
		if err != nil {
			return e, err
		}
		if e.RecurrenceID, err = calendar.RecurrenceKeyOf(rt, def); err != nil {
			return e, err
		}
	}
	for _, name := range []string{ical.PropRecurrenceRule, ical.PropRecurrenceDates, ical.PropExceptionDates} {
		for _, p := range c.Props.Values(name) {
			e.Recurrence = append(e.Recurrence, propLine(&p))
		}
	}
	switch strings.ToUpper(text(c, ical.PropClass)) {
	case "PRIVATE":
		e.Visibility = calendar.VisibilityPrivate
	case "CONFIDENTIAL":
		e.Visibility = calendar.VisibilityConfidential
	case "PUBLIC":
		e.Visibility = calendar.VisibilityPublic
	}
	if strings.EqualFold(text(c, ical.PropTransparency), "TRANSPARENT") {
		e.Transparency = calendar.Transparent
	}
	if o := c.Props.Get(ical.PropOrganizer); o != nil {
		email := mailto(o.Value)
		e.Organizer = &calendar.Person{Email: email, Name: o.Params.Get(ical.ParamCommonName), Self: sameAddress(email, self)}
	}
	for _, a := range c.Props.Values(ical.PropAttendee) {
		email := mailto(a.Value)
		cu := strings.ToUpper(a.Params.Get(ical.ParamCalendarUserType))
		e.Attendees = append(e.Attendees, calendar.Attendee{
			Email:     email,
			Name:      a.Params.Get(ical.ParamCommonName),
			Response:  partstatFrom(a.Params.Get(ical.ParamParticipationStatus)),
			Optional:  strings.EqualFold(a.Params.Get(ical.ParamRole), "OPT-PARTICIPANT"),
			Organizer: e.Organizer != nil && sameAddress(email, e.Organizer.Email),
			Self:      sameAddress(email, self),
			Resource:  cu == "RESOURCE" || cu == "ROOM",
		})
	}
	if conf := c.Props.Get("CONFERENCE"); conf != nil {
		e.Conference = &calendar.Conference{URL: conf.Value, Provider: conf.Params.Get("LABEL")}
	} else if u := text(c, "X-GOOGLE-CONFERENCE"); u != "" {
		e.Conference = &calendar.Conference{URL: u, Provider: "Google Meet"}
	}
	for _, alarm := range c.Children {
		if alarm.Name != ical.CompAlarm {
			continue
		}
		trig := alarm.Props.Get(ical.PropTrigger)
		if trig == nil || trig.ValueType() == ical.ValueDateTime || strings.EqualFold(trig.Params.Get("RELATED"), "END") {
			continue
		}
		d, err := trig.Duration()
		if err != nil || d > 0 {
			continue
		}
		method := "popup"
		if strings.EqualFold(text(alarm, ical.PropAction), "EMAIL") {
			method = "email"
		}
		if e.Reminders == nil {
			e.Reminders = &calendar.Reminders{}
		}
		e.Reminders.Overrides = append(e.Reminders.Overrides, calendar.Reminder{Method: method, Minutes: int(-d / time.Minute)})
	}
	if s := text(c, ical.PropSequence); s != "" {
		e.Sequence, _ = strconv.Atoi(s)
	}
	if p := c.Props.Get(ical.PropCreated); p != nil {
		e.Created, _ = p.DateTime(time.UTC)
	}
	if p := c.Props.Get(ical.PropLastModified); p != nil {
		e.Updated, _ = p.DateTime(time.UTC)
	}
	return e, nil
}

func addDuration(t calendar.EventTime, d time.Duration) calendar.EventTime {
	if t.IsDate() {
		days := int(d / (24 * time.Hour))
		if days < 1 {
			days = 1
		}
		s, _ := calendar.AddDays(t.Date, days)
		return calendar.DateOf(s)
	}
	out := t
	out.DateTime = t.DateTime.Add(d)
	return out
}

// propLine formats a property as a content line without folding, the form
// calendar.Event.Recurrence keeps.
func propLine(p *ical.Prop) string {
	var b strings.Builder
	b.WriteString(p.Name)
	keys := make([]string, 0, len(p.Params))
	for k := range p.Params {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		b.WriteString(";" + k + "=" + strings.Join(p.Params[k], ","))
	}
	b.WriteString(":" + p.Value)
	return b.String()
}

// parseLine reads a content line written by propLine (or Google).
func parseLine(line string) (*ical.Prop, error) {
	head, value, ok := strings.Cut(line, ":")
	if !ok {
		return nil, fmt.Errorf("caldav: recurrence line %q has no value", line)
	}
	parts := strings.Split(head, ";")
	p := ical.NewProp(strings.ToUpper(parts[0]))
	for _, kv := range parts[1:] {
		k, v, _ := strings.Cut(kv, "=")
		p.Params[strings.ToUpper(k)] = strings.Split(v, ",")
	}
	p.Value = value
	return p, nil
}

func mailto(v string) string {
	v = strings.TrimSpace(v)
	if len(v) > 7 && strings.EqualFold(v[:7], "mailto:") {
		v = v[7:]
	}
	return v
}

func sameAddress(a, b string) bool { return a != "" && strings.EqualFold(a, b) }

func partstatFrom(s string) string {
	switch strings.ToUpper(s) {
	case "ACCEPTED":
		return calendar.ResponseAccepted
	case "DECLINED":
		return calendar.ResponseDeclined
	case "TENTATIVE":
		return calendar.ResponseTentative
	}
	return calendar.ResponseNeedsAction
}

func partstatTo(s string) string {
	switch s {
	case calendar.ResponseAccepted:
		return "ACCEPTED"
	case calendar.ResponseDeclined:
		return "DECLINED"
	case calendar.ResponseTentative:
		return "TENTATIVE"
	}
	return "NEEDS-ACTION"
}

// timeWriter sets time properties and remembers the zones used, so the
// object gets their VTIMEZONEs, and the span of the times written, which
// the VTIMEZONEs cover.
type timeWriter struct {
	def      *time.Location
	zones    map[string]*time.Location
	from, to time.Time
}

// zoneHorizon is how far past its last written time the VTIMEZONEs of a
// recurring object reach: its series may run that long.
const zoneHorizon = 20

func (w *timeWriter) track(t time.Time) {
	if w.from.IsZero() || t.Before(w.from) {
		w.from = t
	}
	if t.After(w.to) {
		w.to = t
	}
}

func (w *timeWriter) prop(name string, t calendar.EventTime) (*ical.Prop, error) {
	p := ical.NewProp(name)
	switch {
	case t.IsDate():
		d, err := time.Parse(calendar.DateLayout, t.Date)
		if err != nil {
			return nil, err
		}
		p.SetDate(d)
	case t.Floating:
		p.Value = t.DateTime.UTC().Format("20060102T150405")
	case t.TimeZone == "" || t.TimeZone == "UTC":
		p.Value = t.DateTime.UTC().Format("20060102T150405Z")
	default:
		loc, err := calendar.LoadLocation(t.TimeZone)
		if err != nil {
			return nil, err
		}
		w.zones[loc.String()] = loc
		w.track(t.DateTime)
		p.Params.Set(ical.ParamTimezoneID, loc.String())
		p.Value = t.DateTime.In(loc).Format("20060102T150405")
	}
	return p, nil
}

// recurrenceIDProp writes RECURRENCE-ID in the form of the master's DTSTART,
// as RFC 5545 requires.
func (w *timeWriter) recurrenceIDProp(master *ical.Component, key string) (*ical.Prop, error) {
	rid, err := calendar.ParseRecurrenceKey(key)
	if err != nil {
		return nil, err
	}
	if rid.IsDate() {
		return w.prop(ical.PropRecurrenceID, calendar.FromICal(rid, ""))
	}
	t := rid.Instant(nil)
	if master != nil {
		if ds := master.Props.Get(ical.PropDateTimeStart); ds != nil {
			if tzid := ds.Params.Get(ical.ParamTimezoneID); tzid != "" {
				if loc, err := zoneOf(tzid); err == nil {
					p := ical.NewProp(ical.PropRecurrenceID)
					p.Params.Set(ical.ParamTimezoneID, tzid)
					p.Value = t.In(loc).Format("20060102T150405")
					return p, nil
				}
			}
			if !strings.HasSuffix(ds.Value, "Z") && ds.Params.Get(ical.ParamTimezoneID) == "" && len(ds.Value) > 8 {
				// A floating master: so is the recurrence ID.
				p := ical.NewProp(ical.PropRecurrenceID)
				p.Value = t.In(w.def).Format("20060102T150405")
				return p, nil
			}
		}
	}
	return w.prop(ical.PropRecurrenceID, calendar.EventTime{DateTime: t})
}

// setFields writes the changed fields of after into the component, or all
// fields when before is nil. Properties Chronicle does not model are kept.
func (w *timeWriter) setFields(c *ical.Component, before, after *calendar.Event, now time.Time) error {
	all := before == nil
	changed := map[string]bool{}
	if !all {
		for _, ch := range calendar.Diff(before, after) {
			changed[ch.Field] = true
		}
	}
	want := func(f string) bool { return all || changed[f] }
	setText := func(name, v string) {
		if v == "" {
			c.Props.Del(name)
			return
		}
		c.Props.SetText(name, calendar.Lines(v))
	}
	if want(calendar.FieldTitle) {
		setText(ical.PropSummary, after.Title)
	}
	if want(calendar.FieldDescription) {
		setText(ical.PropDescription, after.Description)
	}
	if want(calendar.FieldLocation) {
		setText(ical.PropLocation, after.Location)
	}
	if want(calendar.FieldStart) || want(calendar.FieldEnd) {
		s, err := w.prop(ical.PropDateTimeStart, after.Start)
		if err != nil {
			return err
		}
		e, err := w.prop(ical.PropDateTimeEnd, after.End)
		if err != nil {
			return err
		}
		c.Props.Set(s)
		c.Props.Set(e)
		c.Props.Del(ical.PropDuration)
	}
	if want(calendar.FieldStatus) {
		if after.Status == "" || after.Status == calendar.StatusConfirmed {
			c.Props.SetText(ical.PropStatus, "CONFIRMED")
		} else {
			c.Props.SetText(ical.PropStatus, strings.ToUpper(after.Status))
		}
	}
	if want(calendar.FieldVisibility) {
		switch after.Visibility {
		case calendar.VisibilityPrivate:
			c.Props.SetText(ical.PropClass, "PRIVATE")
		case calendar.VisibilityConfidential:
			c.Props.SetText(ical.PropClass, "CONFIDENTIAL")
		case calendar.VisibilityPublic:
			c.Props.SetText(ical.PropClass, "PUBLIC")
		default:
			c.Props.Del(ical.PropClass)
		}
	}
	if want(calendar.FieldTransparency) {
		if after.Transparency == calendar.Transparent {
			c.Props.SetText(ical.PropTransparency, "TRANSPARENT")
		} else {
			c.Props.Del(ical.PropTransparency)
		}
	}
	if want(calendar.FieldRecurrence) && after.RecurrenceID == "" {
		for _, n := range []string{ical.PropRecurrenceRule, ical.PropRecurrenceDates, ical.PropExceptionDates} {
			c.Props.Del(n)
		}
		for _, line := range after.Recurrence {
			p, err := parseLine(line)
			if err != nil {
				return err
			}
			if tz := p.Params.Get(ical.ParamTimezoneID); tz != "" {
				if loc, err := zoneOf(tz); err == nil {
					w.zones[loc.String()] = loc
					p.Params.Set(ical.ParamTimezoneID, loc.String())
				}
			}
			c.Props.Add(p)
		}
	}
	if want(calendar.FieldAttendees) || want(calendar.FieldOrganizer) {
		// Guests can share an address, such as the placeholder of those who
		// have none: each entry is taken once.
		old := map[string][]ical.Prop{}
		for _, a := range c.Props.Values(ical.PropAttendee) {
			key := strings.ToLower(mailto(a.Value))
			old[key] = append(old[key], a)
		}
		c.Props.Del(ical.PropAttendee)
		for _, a := range after.Attendees {
			var p ical.Prop
			key := strings.ToLower(a.Email)
			left := old[key]
			ok := len(left) > 0
			if ok {
				i := max(0, slices.IndexFunc(left, func(p ical.Prop) bool { return p.Params.Get(ical.ParamCommonName) == a.Name }))
				p = left[i]
				old[key] = slices.Delete(left, i, i+1)
			} else {
				p = *ical.NewProp(ical.PropAttendee)
				p.Value = "mailto:" + a.Email
				p.Params.Set(ical.ParamRSVP, "TRUE")
			}
			if a.Name != "" {
				p.Params.Set(ical.ParamCommonName, a.Name)
			}
			// iCalendar knows more statuses and roles than Chronicle: of a
			// guest on the event only what differs is written.
			if !ok || a.Response != "" && a.Response != partstatFrom(p.Params.Get(ical.ParamParticipationStatus)) {
				p.Params.Set(ical.ParamParticipationStatus, partstatTo(a.Response))
			}
			switch optional := strings.EqualFold(p.Params.Get(ical.ParamRole), "OPT-PARTICIPANT"); {
			case a.Optional && !optional:
				p.Params.Set(ical.ParamRole, "OPT-PARTICIPANT")
			case !a.Optional && (optional || !ok):
				p.Params.Set(ical.ParamRole, "REQ-PARTICIPANT")
			}
			c.Props.Add(&p)
		}
		if len(after.Attendees) > 0 && after.Organizer != nil && after.Organizer.Email != "" && c.Props.Get(ical.PropOrganizer) == nil {
			o := ical.NewProp(ical.PropOrganizer)
			o.Value = "mailto:" + after.Organizer.Email
			if after.Organizer.Name != "" {
				o.Params.Set(ical.ParamCommonName, after.Organizer.Name)
			}
			c.Props.Set(o)
		}
	}
	if want(calendar.FieldConference) {
		c.Props.Del("CONFERENCE")
		if after.Conference != nil && after.Conference.URL != "" {
			p := ical.NewProp("CONFERENCE")
			p.SetValueType(ical.ValueURI)
			p.Value = after.Conference.URL
			if after.Conference.Provider != "" {
				p.Params.Set("LABEL", after.Conference.Provider)
			}
			c.Props.Add(p)
		}
	}
	if want(calendar.FieldReminders) {
		kept := c.Children[:0]
		for _, ch := range c.Children {
			if ch.Name != ical.CompAlarm {
				kept = append(kept, ch)
			}
		}
		c.Children = kept
		if after.Reminders != nil {
			for _, r := range after.Reminders.Overrides {
				a := ical.NewComponent(ical.CompAlarm)
				if r.Method == "email" {
					a.Props.SetText(ical.PropAction, "EMAIL")
				} else {
					a.Props.SetText(ical.PropAction, "DISPLAY")
				}
				a.Props.SetText(ical.PropDescription, calendar.Lines(after.Title))
				t := ical.NewProp(ical.PropTrigger)
				t.SetDuration(-time.Duration(r.Minutes) * time.Minute)
				a.Props.Set(t)
				c.Children = append(c.Children, a)
			}
		}
	}
	seq := 0
	if s := text(c, ical.PropSequence); s != "" {
		seq, _ = strconv.Atoi(s)
	}
	if !all && (changed[calendar.FieldStart] || changed[calendar.FieldEnd] || changed[calendar.FieldRecurrence] || changed[calendar.FieldStatus] || changed[calendar.FieldLocation]) {
		seq++
	}
	xical.SetText(c.Props, ical.PropSequence, strconv.Itoa(seq))
	c.Props.SetDateTime(ical.PropDateTimeStamp, now.UTC())
	c.Props.SetDateTime(ical.PropLastModified, now.UTC())
	if c.Props.Get(ical.PropCreated) == nil {
		c.Props.SetDateTime(ical.PropCreated, now.UTC())
	}
	return nil
}

// newCalendar returns an empty VCALENDAR.
func newCalendar() *ical.Calendar {
	cal := ical.NewCalendar()
	cal.Props.SetText(ical.PropVersion, "2.0")
	cal.Props.SetText(ical.PropProductID, prodID)
	return cal
}

// addTimezones adds a VTIMEZONE for every zone used that the object lacks,
// covering the times written (from around when none were) and, for a
// recurring object, [zoneHorizon] years after them.
func (w *timeWriter) addTimezones(cal *ical.Calendar, around time.Time) {
	have := map[string]bool{}
	recurs := false
	for _, c := range cal.Children {
		switch c.Name {
		case ical.CompTimezone:
			have[text(c, ical.PropTimezoneID)] = true
		case ical.CompEvent:
			recurs = recurs || c.Props.Get(ical.PropRecurrenceRule) != nil || c.Props.Get(ical.PropRecurrenceDates) != nil
		}
	}
	from, to := w.from, w.to
	if from.IsZero() {
		from, to = around, around
	}
	if recurs {
		to = to.AddDate(zoneHorizon, 0, 0)
	}
	from, to = from.AddDate(0, -1, 0), to.AddDate(0, 1, 0)
	var add []*ical.Component
	names := make([]string, 0, len(w.zones))
	for n := range w.zones {
		names = append(names, n)
	}
	slices.Sort(names)
	for _, n := range names {
		if !have[n] && n != "UTC" {
			// Fails only for a nil zone or a reversed range.
			if vtz, err := xical.VTimezone(w.zones[n], from, to); err == nil {
				add = append(add, vtz)
			}
		}
	}
	cal.Children = append(add, cal.Children...)
}
