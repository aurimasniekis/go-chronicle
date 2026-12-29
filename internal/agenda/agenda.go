// Package agenda answers questions about the stored events: occurrences in
// a range, single events, search, availability, free slots and conflicts.
// It returns full data; callers shape it for who asks (a person or an MCP
// client) before it leaves the server.
package agenda

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/aurimasniekis/go-x/apperr"
	"github.com/aurimasniekis/go-x/sqlitedb"

	"github.com/aurimasniekis/go-chronicle/internal/calendar"
	"github.com/aurimasniekis/go-chronicle/internal/eventstore"
	"github.com/aurimasniekis/go-chronicle/internal/store"
)

// Occurrence is one instance of an event.
type Occurrence struct {
	// Ref names the occurrence: the event ID, and ":" and the recurrence
	// ID for an occurrence of a series.
	Ref          string             `json:"ref"`
	EventID      string             `json:"event_id"`
	RecurrenceID string             `json:"recurrence_id,omitempty"`
	CalendarID   string             `json:"calendar_id"`
	Start        calendar.EventTime `json:"start"`
	End          calendar.EventTime `json:"end"`
	StartAt      time.Time          `json:"start_at"`
	EndAt        time.Time          `json:"end_at"`
	AllDay       bool               `json:"all_day"`
	Status       string             `json:"status"`
	Busy         bool               `json:"busy"`
	Recurring    bool               `json:"recurring"`
	Modified     bool               `json:"modified,omitempty" doc:"This occurrence differs from its series"`
	// Event is the occurrence's data (the override's for a modified one).
	Event calendar.Event `json:"event"`
	// Origin is set when Chronicle created or changed the event.
	Origin eventstore.Origin `json:"origin"`
	// Owner is the MCP client that created the event through Chronicle.
	Owner string `json:"-"`
	// OverrideID is the event ID under which a modified occurrence is stored.
	OverrideID string `json:"-"`
}

// Ref builds an occurrence reference.
func Ref(eventID, recurrenceID string) string {
	if recurrenceID == "" {
		return eventID
	}
	return eventID + ":" + recurrenceID
}

// ParseRef splits an occurrence reference.
func ParseRef(ref string) (eventID, recurrenceID string) {
	eventID, recurrenceID, _ = strings.Cut(ref, ":")
	return eventID, recurrenceID
}

// Query selects occurrences.
type Query struct {
	CalendarIDs []string
	From, To    time.Time
	// Text matches title, location and description (case-insensitive).
	Text string
	// Hidden are, by calendar ID, the fields Text is not matched in, and
	// NoPrivate keeps private events from matching it: what the reader does
	// not see counts for nothing, also not against Limit.
	Hidden    map[string][]string
	NoPrivate bool
	// IncludeCancelled keeps cancelled occurrences.
	IncludeCancelled bool
	Limit            int
}

// Agenda reads events.
type Agenda struct {
	st *store.Store
}

// New returns an Agenda.
func New(st *store.Store) *Agenda { return &Agenda{st: st} }

// MaxRange is the widest range one query may ask for.
const MaxRange = 366 * 24 * time.Hour

// List returns the occurrences that overlap [From, To), by start.
func (a *Agenda) List(ctx context.Context, q Query) ([]Occurrence, error) {
	if q.To.Before(q.From) || q.To.Sub(q.From) > MaxRange {
		return nil, apperr.New(apperr.CodeInvalid, "the range must be at most 366 days, and end after it starts")
	}
	if len(q.CalendarIDs) == 0 {
		return []Occurrence{}, nil
	}
	if q.Limit <= 0 || q.Limit > 5000 {
		q.Limit = 5000
	}
	sqlq := `SELECT o.event_id, o.recurrence_id, o.calendar_id, o.start_at, o.end_at, o.all_day, o.start_date, o.end_date, o.status, o.transparent,
		e.recurring, COALESCE(o.override_id, ''), COALESCE(ov.data, e.data), COALESCE(ov.origin, e.origin), e.owner
		FROM calendar_occurrences o JOIN calendar_events e ON e.id = o.event_id LEFT JOIN calendar_events ov ON ov.id = o.override_id
		WHERE o.calendar_id IN (` + placeholders(len(q.CalendarIDs)) + `) AND o.start_at < ? AND (o.end_at > ? OR (o.end_at = o.start_at AND o.start_at >= ?))`
	args := make([]any, 0, len(q.CalendarIDs)+6)
	for _, id := range q.CalendarIDs {
		args = append(args, id)
	}
	args = append(args, q.To.UnixMilli(), q.From.UnixMilli(), q.From.UnixMilli())
	if !q.IncludeCancelled {
		sqlq += ` AND o.status != 'cancelled'`
	}
	if q.Text != "" {
		like := "%" + strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`).Replace(strings.ToLower(q.Text)) + "%"
		if q.NoPrivate {
			sqlq += ` AND COALESCE(json_extract(COALESCE(ov.data, e.data), '$.visibility'), '') NOT IN (?, ?)`
			args = append(args, calendar.VisibilityPrivate, calendar.VisibilityConfidential)
		}
		var in []string
		for _, field := range []string{calendar.FieldTitle, calendar.FieldLocation, calendar.FieldDescription} {
			match := `lower(COALESCE(json_extract(COALESCE(ov.data, e.data), '$.` + field + `'), '')) LIKE ? ESCAPE '\'`
			args = append(args, like)
			var not []any
			for id, hidden := range q.Hidden {
				if slices.Contains(hidden, field) {
					not = append(not, id)
				}
			}
			if len(not) > 0 {
				match = "(" + match + " AND o.calendar_id NOT IN (" + placeholders(len(not)) + "))"
				args = append(args, not...)
			}
			in = append(in, match)
		}
		sqlq += " AND (" + strings.Join(in, " OR ") + ")"
	}
	sqlq += ` ORDER BY o.start_at, o.end_at, o.event_id LIMIT ?`
	args = append(args, q.Limit)
	rows, err := a.st.Read().QueryContext(ctx, sqlq, args...)
	return store.Collect(rows, err, scanOccurrence)
}

func placeholders(n int) string { return strings.TrimSuffix(strings.Repeat("?,", n), ",") }

func scanOccurrence(r *sql.Rows) (Occurrence, error) {
	var o Occurrence
	var start, end int64
	var startDate, endDate, data, origin string
	var transparent bool
	if err := r.Scan(&o.EventID, &o.RecurrenceID, &o.CalendarID, &start, &end, &o.AllDay, &startDate, &endDate, &o.Status, &transparent,
		&o.Recurring, &o.OverrideID, &data, &origin, &o.Owner); err != nil {
		return o, err
	}
	if err := json.Unmarshal([]byte(data), &o.Event); err != nil {
		return o, err
	}
	_ = json.Unmarshal([]byte(origin), &o.Origin)
	o.Ref = Ref(o.EventID, o.RecurrenceID)
	o.Modified = o.OverrideID != ""
	o.StartAt, o.EndAt = sqlitedb.FromMillis(start).UTC(), sqlitedb.FromMillis(end).UTC()
	switch {
	case o.AllDay:
		o.Start, o.End = calendar.DateOf(startDate), calendar.DateOf(endDate)
	case o.Modified || o.RecurrenceID == "":
		o.Start, o.End = o.Event.Start, o.Event.End
	default:
		// An unmodified occurrence of a series: the series' zone and the
		// occurrence's instants.
		tz := o.Event.Start.TimeZone
		loc := o.Event.Start.Location(time.UTC)
		o.Start = calendar.EventTime{DateTime: o.StartAt.In(loc), TimeZone: tz}
		o.End = calendar.EventTime{DateTime: o.EndAt.In(o.Event.End.Location(loc)), TimeZone: o.Event.End.TimeZone}
	}
	o.Busy = !transparent && o.Status != calendar.StatusCancelled
	if o.Recurring || o.RecurrenceID != "" {
		o.Recurring = true
	}
	o.Event.Start, o.Event.End = o.Start, o.End
	return o, nil
}

// EventRecord is a stored event component.
type EventRecord struct {
	ID           string            `json:"id"`
	CalendarID   string            `json:"calendar_id"`
	ObjectID     string            `json:"-"`
	ETag         string            `json:"-"`
	Event        calendar.Event    `json:"event"`
	ContentHash  string            `json:"content_hash"`
	Origin       eventstore.Origin `json:"origin"`
	Owner        string            `json:"-"`
	CreatedAt    time.Time         `json:"created_at"`
	UpdatedAt    time.Time         `json:"updated_at"`
	Version      int64             `json:"version"`
	OverrideIDs  map[string]string `json:"-"`
	RecurrenceID string            `json:"recurrence_id,omitempty"`
}

// ErrNotFound is returned for events that do not exist.
var ErrNotFound = apperr.New(apperr.CodeNotFound, "event not found")

// Event reads a stored event component.
func (a *Agenda) Event(ctx context.Context, id string) (EventRecord, error) {
	var r EventRecord
	var data, origin string
	var created, updated int64
	err := a.st.Read().QueryRowContext(ctx, `SELECT e.id, e.calendar_id, e.object_id, o.etag, e.data, e.content_hash, e.origin, e.created_at, e.updated_at,
		e.version, e.recurrence_id, `+eventstore.OwnerColumn+` FROM calendar_events e JOIN calendar_objects o ON o.id = e.object_id WHERE e.id = ?`, id).
		Scan(&r.ID, &r.CalendarID, &r.ObjectID, &r.ETag, &data, &r.ContentHash, &origin, &created, &updated, &r.Version, &r.RecurrenceID, &r.Owner)
	if errors.Is(err, sql.ErrNoRows) {
		return r, ErrNotFound
	}
	if err != nil {
		return r, err
	}
	if err := json.Unmarshal([]byte(data), &r.Event); err != nil {
		return r, err
	}
	_ = json.Unmarshal([]byte(origin), &r.Origin)
	r.CreatedAt, r.UpdatedAt = sqlitedb.FromMillis(created), sqlitedb.FromMillis(updated)
	return r, nil
}

// Override returns the stored override of a series occurrence, if any.
func (a *Agenda) Override(ctx context.Context, master EventRecord, recurrenceID string) (*EventRecord, error) {
	var id string
	err := a.st.Read().QueryRowContext(ctx, `SELECT id FROM calendar_events WHERE calendar_id = ? AND uid = ? AND recurrence_id = ?`,
		master.CalendarID, master.Event.UID, recurrenceID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	r, err := a.Event(ctx, id)
	return &r, err
}

// Changed lists the recurrence keys of the occurrences of a series that are
// stored on their own, changed or cancelled. Google may give a cancelled one no
// UID, but its ID is that of the series and the recurrence key.
func (a *Agenda) Changed(ctx context.Context, master EventRecord) ([]string, error) {
	rows, err := a.st.Read().QueryContext(ctx, `SELECT recurrence_id FROM calendar_events WHERE calendar_id = ? AND recurrence_id != ''
		AND (uid = ? OR provider_id = ? || '_' || recurrence_id) ORDER BY recurrence_id`,
		master.CalendarID, master.Event.UID, master.Event.ProviderID)
	return store.Collect(rows, err, func(r *sql.Rows) (key string, err error) { return key, r.Scan(&key) })
}

// ChangedPrivate reports whether an occurrence of the series that was changed
// on its own is private.
func (a *Agenda) ChangedPrivate(ctx context.Context, master EventRecord) (private bool, err error) {
	err = a.st.Read().QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM calendar_events WHERE calendar_id = ? AND recurrence_id != ''
		AND (uid = ? OR provider_id = ? || '_' || recurrence_id) AND json_extract(data, '$.visibility') IN (?, ?))`,
		master.CalendarID, master.Event.UID, master.Event.ProviderID, calendar.VisibilityPrivate, calendar.VisibilityConfidential).Scan(&private)
	return private, err
}

// SeriesPrivate reports whether the series of an occurrence that is stored on
// its own is private.
func (a *Agenda) SeriesPrivate(ctx context.Context, changed EventRecord) (private bool, err error) {
	err = a.st.Read().QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM calendar_events WHERE calendar_id = ? AND recurrence_id = ''
		AND uid = ? AND json_extract(data, '$.visibility') IN (?, ?))`,
		changed.CalendarID, changed.Event.UID, calendar.VisibilityPrivate, calendar.VisibilityConfidential).Scan(&private)
	return private, err
}

// Occurrence reads one occurrence by reference.
func (a *Agenda) Occurrence(ctx context.Context, ref string) (Occurrence, error) {
	eventID, rid := ParseRef(ref)
	rows, err := a.st.Read().QueryContext(ctx, `SELECT o.event_id, o.recurrence_id, o.calendar_id, o.start_at, o.end_at, o.all_day, o.start_date,
		o.end_date, o.status, o.transparent, e.recurring, COALESCE(o.override_id, ''), COALESCE(ov.data, e.data), COALESCE(ov.origin, e.origin), e.owner
		FROM calendar_occurrences o JOIN calendar_events e ON e.id = o.event_id LEFT JOIN calendar_events ov ON ov.id = o.override_id
		WHERE o.event_id = ? AND o.recurrence_id = ?`, eventID, rid)
	list, err := store.Collect(rows, err, scanOccurrence)
	if err != nil {
		return Occurrence{}, err
	}
	if len(list) == 0 {
		return Occurrence{}, ErrNotFound
	}
	return list[0], nil
}

// Interval is a span of time.
type Interval struct {
	Start time.Time `json:"start"`
	End   time.Time `json:"end"`
}

// Busy merges the busy occurrences of calendars in [from, to) into
// intervals.
func (a *Agenda) Busy(ctx context.Context, calendarIDs []string, from, to time.Time, extra []Interval) ([]Interval, error) {
	occ, err := a.List(ctx, Query{CalendarIDs: calendarIDs, From: from, To: to})
	if err != nil {
		return nil, err
	}
	var spans []Interval
	for _, o := range occ {
		if !o.Busy || o.AllDay {
			continue
		}
		spans = append(spans, Interval{Start: maxTime(o.StartAt, from), End: minTime(o.EndAt, to)})
	}
	spans = append(spans, extra...)
	return Merge(spans), nil
}

// Merge sorts and joins overlapping intervals.
func Merge(spans []Interval) []Interval {
	sort.Slice(spans, func(i, j int) bool { return spans[i].Start.Before(spans[j].Start) })
	out := []Interval{}
	for _, s := range spans {
		if !s.End.After(s.Start) {
			continue
		}
		if n := len(out); n > 0 && !s.Start.After(out[n-1].End) {
			if s.End.After(out[n-1].End) {
				out[n-1].End = s.End
			}
			continue
		}
		out = append(out, s)
	}
	return out
}

func maxTime(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

// SlotQuery asks for free slots.
type SlotQuery struct {
	CalendarIDs []string
	From, To    time.Time
	Duration    time.Duration
	// Zone, WorkStart and WorkEnd ("09:00") limit slots to working hours on
	// working days; empty WorkStart: any time.
	Zone      *time.Location
	WorkStart string
	WorkEnd   string
	WorkDays  []time.Weekday
	Buffer    time.Duration
	Step      time.Duration
	Limit     int
	Extra     []Interval
}

// FreeSlots finds slots of the duration where no calendar is busy.
func (a *Agenda) FreeSlots(ctx context.Context, q SlotQuery) ([]Interval, error) {
	if q.Duration < time.Minute || q.Duration > 24*time.Hour {
		return nil, apperr.New(apperr.CodeInvalid, "the duration must be between 1 minute and 24 hours")
	}
	if q.Step <= 0 {
		q.Step = 15 * time.Minute
	}
	if q.Limit <= 0 || q.Limit > 200 {
		q.Limit = 20
	}
	if q.Zone == nil {
		q.Zone = time.UTC
	}
	busy, err := a.Busy(ctx, q.CalendarIDs, q.From.Add(-q.Buffer), q.To.Add(q.Buffer), q.Extra)
	if err != nil {
		return nil, err
	}
	for i := range busy {
		busy[i].Start, busy[i].End = busy[i].Start.Add(-q.Buffer), busy[i].End.Add(q.Buffer)
	}
	busy = Merge(busy)
	out := []Interval{}
	t := q.From.Truncate(q.Step)
	if t.Before(q.From) {
		t = t.Add(q.Step)
	}
	bi := 0
	for ; !t.Add(q.Duration).After(q.To) && len(out) < q.Limit; t = t.Add(q.Step) {
		slot := Interval{Start: t, End: t.Add(q.Duration)}
		if !q.inWorkingHours(slot) {
			continue
		}
		for bi < len(busy) && !busy[bi].End.After(slot.Start) {
			bi++
		}
		if bi < len(busy) && busy[bi].Start.Before(slot.End) {
			continue
		}
		if n := len(out); n > 0 && out[n-1].End.After(slot.Start) {
			continue // slots do not overlap each other
		}
		out = append(out, slot)
	}
	return out, nil
}

func (q SlotQuery) inWorkingHours(s Interval) bool {
	if q.WorkStart == "" {
		return true
	}
	ls, le := s.Start.In(q.Zone), s.End.In(q.Zone)
	if len(q.WorkDays) > 0 {
		ok := false
		for _, d := range q.WorkDays {
			if ls.Weekday() == d {
				ok = true
			}
		}
		if !ok {
			return false
		}
	}
	if ls.Format("2006-01-02") != le.Add(-time.Nanosecond).Format("2006-01-02") {
		return false
	}
	end := q.WorkEnd
	if end == "24:00" {
		end = "23:59:59"
	}
	return ls.Format("15:04") >= q.WorkStart && le.Format("15:04:05") <= padSeconds(end)
}

func padSeconds(hm string) string {
	if len(hm) == 5 {
		return hm + ":00"
	}
	return hm
}

// Conflicts lists the busy occurrences of calendars overlapping [start,
// end), leaving out the ones named in skip (the event being changed).
func (a *Agenda) Conflicts(ctx context.Context, calendarIDs []string, start, end time.Time, skip map[string]bool) ([]Occurrence, error) {
	if !end.After(start) {
		end = start.Add(time.Minute)
	}
	occ, err := a.List(ctx, Query{CalendarIDs: calendarIDs, From: start, To: end})
	if err != nil {
		return nil, err
	}
	out := []Occurrence{}
	for _, o := range occ {
		if !o.Busy || o.AllDay || skip[o.EventID] || skip[o.Ref] || (o.OverrideID != "" && skip[o.OverrideID]) {
			continue
		}
		if o.StartAt.Before(end) && o.EndAt.After(start) {
			out = append(out, o)
		}
	}
	return out, nil
}
