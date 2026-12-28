// Package eventstore keeps the local copy of provider events: the raw
// objects, their normalized components and the occurrences of series within
// a bounded window. Both synchronization and applied proposals write through
// it, so every change is detected, diffed and published the same way.
package eventstore

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/aurimasniekis/go-x/sqlitedb"
	"github.com/aurimasniekis/go-x/ulid"

	"github.com/aurimasniekis/go-chronicle/internal/calendar"
	"github.com/aurimasniekis/go-chronicle/internal/catalog"
	"github.com/aurimasniekis/go-chronicle/internal/provider"
	"github.com/aurimasniekis/go-chronicle/internal/store"
)

// Origin says how Chronicle came to change an event. It is about the last change
// Chronicle wrote; who created the event is its owner, see SetOwner.
type Origin struct {
	ClientID   string `json:"client_id,omitempty"`
	ProposalID string `json:"proposal_id,omitempty"`
}

// Change is one change of an event component.
type Change struct {
	// Kind is created, updated, deleted, cancelled or rescheduled.
	Kind         string
	EventID      string
	RecurrenceID string
	Calendar     catalog.Calendar
	Before       *calendar.Event
	After        *calendar.Event
	Fields       []calendar.FieldChange
	Origin       Origin
}

// Emitter publishes changes, inside the transaction that made them.
type Emitter interface {
	EventChanged(ctx context.Context, tx *sqlitedb.Tx, ch Change) error
}

// Window is the range occurrences are materialized in.
type Window struct{ From, To time.Time }

// Options of a write.
type Options struct {
	// Emit publishes the changes (not during a calendar's first sync).
	Emit   bool
	Origin Origin
	Window Window

	// batch is set for the writes of a Batch.
	batch *batch
}

// batch is what a run of writes leaves to do once, after the last of them.
type batch struct {
	// series has the UIDs of the series written, by their refs.
	series map[string]string
	// uids are the series and events to expand again.
	uids    map[string]bool
	written bool
}

// Batch runs write, whose writes must take the options it gets, in tx. What
// follows from them is then done once: occurrences stored apart from the series
// written join them, and every series they touched is expanded.
func (s *Store) Batch(ctx context.Context, tx *sqlitedb.Tx, cal catalog.Calendar, o Options, write func(Options) error) error {
	if o.batch != nil {
		return write(o)
	}
	b := &batch{series: map[string]string{}, uids: map[string]bool{}}
	o.batch = b
	if err := write(o); err != nil {
		return err
	}
	if err := s.rejoin(ctx, tx, cal, b); err != nil {
		return err
	}
	for _, uid := range slices.Sorted(maps.Keys(b.uids)) {
		if err := s.materialize(ctx, tx, cal, uid, o.Window); err != nil {
			return err
		}
	}
	if !b.written {
		return nil
	}
	_, err := tx.ExecContext(ctx, `UPDATE calendar_sync_state SET events_count = (SELECT COUNT(*) FROM calendar_events WHERE calendar_id = ?)
		WHERE calendar_id = ?`, cal.ID, cal.ID)
	return err
}

// Store writes events.
type Store struct {
	st   *store.Store
	emit Emitter
	log  *slog.Logger

	mu    sync.Mutex
	locks map[string]*sync.Mutex
}

// New returns a Store. emit may be nil.
func New(st *store.Store, emit Emitter, log *slog.Logger) *Store {
	return &Store{st: st, emit: emit, log: log, locks: map[string]*sync.Mutex{}}
}

// Lock serializes work on a calendar between synchronization and applied
// changes, so an older listing never overwrites a newer write. It returns
// the unlock function.
func (s *Store) Lock(calendarID string) func() {
	s.mu.Lock()
	l, ok := s.locks[calendarID]
	if !ok {
		l = &sync.Mutex{}
		s.locks[calendarID] = l
	}
	s.mu.Unlock()
	l.Lock()
	return l.Unlock
}

type row struct {
	id, objectID, hash string
	version            int64
	ev                 calendar.Event
	// unannounced: nothing has been published about the component.
	unannounced bool
}

// componentData is a component as the data column holds it.
type componentData struct {
	calendar.Event
	Unannounced bool `json:"unannounced,omitempty"`
}

func (r *row) read(data string) error {
	var d componentData
	err := json.Unmarshal([]byte(data), &d)
	r.ev, r.unannounced = d.Event, d.Unannounced
	return err
}

func (s *Store) component(ctx context.Context, tx *sqlitedb.Tx, calID, uid, rid string) (*row, error) {
	var r row
	var data string
	err := tx.QueryRowContext(ctx, `SELECT id, object_id, content_hash, version, data FROM calendar_events
		WHERE calendar_id = ? AND uid = ? AND recurrence_id = ?`, calID, uid, rid).Scan(&r.id, &r.objectID, &r.hash, &r.version, &data)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if err := r.read(data); err != nil {
		return nil, err
	}
	return &r, nil
}

func (s *Store) objectComponents(ctx context.Context, tx *sqlitedb.Tx, objectID string) ([]row, error) {
	rows, err := tx.QueryContext(ctx, `SELECT id, object_id, content_hash, version, data FROM calendar_events WHERE object_id = ?`, objectID)
	return store.Collect(rows, err, func(r *sql.Rows) (row, error) {
		var v row
		var data string
		if err := r.Scan(&v.id, &v.objectID, &v.hash, &v.version, &data); err != nil {
			return v, err
		}
		return v, v.read(data)
	})
}

// Put stores an object as the provider has it, and returns what changed. It
// sets the UID in obj.Events of an occurrence that came without one
// (provider.Object.Series) to its series', when it is known. Stored occurrences
// that still lack it get it, without announcing a change, when they or their
// series are stored.
func (s *Store) Put(ctx context.Context, tx *sqlitedb.Tx, cal catalog.Calendar, obj provider.Object, o Options) (changes []Change, err error) {
	err = s.Batch(ctx, tx, cal, o, func(o Options) error {
		changes, err = s.put(ctx, tx, cal, obj, o)
		return err
	})
	return changes, err
}

func (s *Store) put(ctx context.Context, tx *sqlitedb.Tx, cal catalog.Calendar, obj provider.Object, o Options) ([]Change, error) {
	now := tx.NowMillis()
	var objectID, etag string
	err := tx.QueryRowContext(ctx, `SELECT id, etag FROM calendar_objects WHERE calendar_id = ? AND provider_ref = ?`, cal.ID, obj.Ref).Scan(&objectID, &etag)
	isNew := errors.Is(err, sql.ErrNoRows)
	if err != nil && !isNew {
		return nil, err
	}
	// orphan: the series of this occurrence is not known. It is kept, as the
	// series may be listed later without it, but it is nobody's news.
	orphan := false
	if obj.Series != "" {
		found, err := s.adopt(ctx, tx, cal, objectID, obj, o.batch)
		if err != nil {
			return nil, err
		}
		orphan = !found
	}
	if i := slices.IndexFunc(obj.Events, func(ev calendar.Event) bool { return ev.IsRecurring() }); i >= 0 {
		o.batch.series[obj.Ref] = obj.Events[i].UID
	}
	switch {
	case isNew:
		if objectID, err = ulid.NewPrefixed("obj"); err != nil {
			return nil, err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO calendar_objects (id, calendar_id, provider_ref, etag, raw, synced_at) VALUES (?, ?, ?, ?, ?, ?)`,
			objectID, cal.ID, obj.Ref, obj.ETag, obj.Raw, now); err != nil {
			return nil, err
		}
	default:
		if etag != "" && etag == obj.ETag {
			return nil, nil
		}
		if _, err := tx.ExecContext(ctx, `UPDATE calendar_objects SET etag = ?, raw = ?, synced_at = ? WHERE id = ?`, obj.ETag, obj.Raw, now, objectID); err != nil {
			return nil, err
		}
	}
	o.batch.written = true
	old, err := s.objectComponents(ctx, tx, objectID)
	if err != nil {
		return nil, err
	}
	loc := cal.Location(time.UTC)
	var changes []Change
	present := map[string]bool{}
	uids := o.batch.uids
	originJSON, _ := json.Marshal(o.Origin)
	for i := range obj.Events {
		ev := obj.Events[i]
		ev.RecurrenceID, err = calendar.NormalizeRecurrenceKey(ev.RecurrenceID)
		if err != nil {
			continue
		}
		uids[ev.UID] = true
		startAt, endAt := bounds(&ev, loc)
		hash := calendar.ContentHash(&ev)
		cur, err := s.component(ctx, tx, cal.ID, ev.UID, ev.RecurrenceID)
		if err != nil {
			return nil, err
		}
		// A cancelled occurrence without its series is not announced when it
		// appears, and stays so until a change of it is published.
		silent := orphan && ev.Status == calendar.StatusCancelled
		if cur != nil {
			silent = cur.unannounced && cur.hash == hash
		}
		data, err := json.Marshal(componentData{ev, silent})
		if err != nil {
			return nil, err
		}
		if cur == nil {
			id, err := ulid.NewPrefixed("evt")
			if err != nil {
				return nil, err
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO calendar_events (id, calendar_id, object_id, provider_id, uid, recurrence_id, status, title,
				all_day, start_at, end_at, recurring, data, content_hash, origin, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				id, cal.ID, objectID, ev.ProviderID, ev.UID, ev.RecurrenceID, ev.Status, ev.Title, ev.AllDay(), startAt, endAt, ev.IsRecurring(),
				string(data), hash, string(originJSON), now, now); err != nil {
				return nil, err
			}
			present[id] = true
			if silent {
				continue
			}
			kind := "created"
			if ev.RecurrenceID != "" && ev.Status == calendar.StatusCancelled {
				kind = "cancelled"
			}
			changes = append(changes, Change{Kind: kind, EventID: id, RecurrenceID: ev.RecurrenceID, Calendar: cal, After: &ev, Origin: o.Origin})
			continue
		}
		present[cur.id] = true
		if cur.hash == hash {
			if _, err := tx.ExecContext(ctx, `UPDATE calendar_events SET object_id = ?, provider_id = ?, data = ? WHERE id = ?`,
				objectID, ev.ProviderID, string(data), cur.id); err != nil {
				return nil, err
			}
			continue
		}
		q := `UPDATE calendar_events SET object_id = ?, provider_id = ?, status = ?, title = ?, all_day = ?, start_at = ?, end_at = ?, recurring = ?,
			data = ?, content_hash = ?, updated_at = ?, version = version + 1`
		args := []any{objectID, ev.ProviderID, ev.Status, ev.Title, ev.AllDay(), startAt, endAt, ev.IsRecurring(), string(data), hash, now}
		if o.Origin != (Origin{}) {
			q += `, origin = ?`
			args = append(args, string(originJSON))
		}
		if _, err := tx.ExecContext(ctx, q+` WHERE id = ?`, append(args, cur.id)...); err != nil {
			return nil, err
		}
		before := cur.ev
		fields := calendar.Diff(&before, &ev)
		changes = append(changes, Change{Kind: calendar.ChangeKind(&before, &ev, fields), EventID: cur.id, RecurrenceID: ev.RecurrenceID,
			Calendar: cal, Before: &before, After: &ev, Fields: fields, Origin: o.Origin})
	}
	for _, r := range old {
		if present[r.id] {
			continue
		}
		uids[r.ev.UID] = true
		if _, err := tx.ExecContext(ctx, `DELETE FROM calendar_events WHERE id = ?`, r.id); err != nil {
			return nil, err
		}
		before := r.ev
		if r.unannounced || unannounced(obj.Ref, &before) {
			continue
		}
		changes = append(changes, Change{Kind: "deleted", EventID: r.id, RecurrenceID: r.ev.RecurrenceID, Calendar: cal, Before: &before, Origin: o.Origin})
	}
	return changes, s.finish(ctx, tx, cal, changes, o)
}

// standIn is the UID of a Google event that came without one.
func standIn(ref string) string { return ref + "@google.com" }

// unannounced reports whether the component of the object at ref is a cancelled
// occurrence still under its stand-in UID: its series never came, so there is
// no news in removing it.
func unannounced(ref string, ev *calendar.Event) bool {
	return ev.RecurrenceID != "" && ev.Status == calendar.StatusCancelled && ev.UID == standIn(ref)
}

// adopt gives an occurrence that came without a UID the one of its series, as
// stored, or else the one the occurrence has had. found is false when neither is
// known.
func (s *Store) adopt(ctx context.Context, tx *sqlitedb.Tx, cal catalog.Calendar, objectID string, obj provider.Object, b *batch) (found bool, err error) {
	var own []row
	if objectID != "" {
		if own, err = s.objectComponents(ctx, tx, objectID); err != nil {
			return false, err
		}
	}
	var uid string
	err = tx.QueryRowContext(ctx, `SELECT e.uid FROM calendar_objects o JOIN calendar_events e ON e.object_id = o.id
		WHERE o.calendar_id = ? AND o.provider_ref = ? AND e.recurrence_id = ''`, cal.ID, obj.Series).Scan(&uid)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		// An occurrence is an object of one component.
		if len(own) == 0 || len(obj.Events) == 0 || own[0].ev.UID == obj.Events[0].UID {
			return false, nil
		}
		uid = own[0].ev.UID
	case err != nil:
		return false, err
	}
	for i := range obj.Events {
		obj.Events[i].UID = uid
	}
	return true, s.setUID(ctx, tx, own, uid, b)
}

// rejoin gives the stored occurrences that lack the UID of a series written in b
// that one. Such an occurrence has its stand-in UID still, and its Google event
// names the series, whatever its own ID looks like.
func (s *Store) rejoin(ctx context.Context, tx *sqlitedb.Tx, cal catalog.Calendar, b *batch) error {
	// Another provider's objects name no series this way, and are not JSON.
	if len(b.series) == 0 || cal.Provider != provider.Google {
		return nil
	}
	type apart struct {
		row
		ref string
		raw []byte
	}
	rows, err := tx.QueryContext(ctx, `SELECT e.id, e.data, o.provider_ref, o.raw FROM calendar_events e CROSS JOIN calendar_objects o ON o.id = e.object_id
		WHERE e.calendar_id = ? AND e.recurrence_id != '' AND e.uid = o.provider_ref || ?`, cal.ID, standIn(""))
	all, err := store.Collect(rows, err, func(r *sql.Rows) (apart, error) {
		var v apart
		var data string
		if err := r.Scan(&v.id, &data, &v.ref, &v.raw); err != nil {
			return v, err
		}
		return v, v.read(data)
	})
	if err != nil {
		return err
	}
	for _, v := range all {
		var event struct {
			RecurringEventID string `json:"recurringEventId"`
		}
		if err := json.Unmarshal(v.raw, &event); err != nil {
			return fmt.Errorf("event %s: %w", v.ref, err)
		}
		if uid, ok := b.series[event.RecurringEventID]; ok {
			if err := s.setUID(ctx, tx, []row{v.row}, uid, b); err != nil {
				return err
			}
		}
	}
	return nil
}

// setUID moves stored components to the UID of their series, which is then
// expanded. They stay the same events, so nothing is published.
func (s *Store) setUID(ctx context.Context, tx *sqlitedb.Tx, comps []row, uid string, b *batch) error {
	for _, r := range comps {
		if r.ev.UID == uid {
			continue
		}
		b.uids[uid], b.written = true, true
		r.ev.UID = uid
		data, err := json.Marshal(componentData{r.ev, r.unannounced})
		if err != nil {
			return err
		}
		// Ignored when the series has this occurrence already.
		if _, err := tx.ExecContext(ctx, `UPDATE OR IGNORE calendar_events SET uid = ?, data = ?, content_hash = ? WHERE id = ?`,
			uid, string(data), calendar.ContentHash(&r.ev), r.id); err != nil {
			return err
		}
		if err := s.st.Notify(ctx, tx, store.Change{Kind: "event", Action: "updated", ID: r.id}); err != nil {
			return err
		}
	}
	return nil
}

// Remove deletes an object the provider no longer has.
func (s *Store) Remove(ctx context.Context, tx *sqlitedb.Tx, cal catalog.Calendar, ref string, o Options) (changes []Change, err error) {
	err = s.Batch(ctx, tx, cal, o, func(o Options) error {
		changes, err = s.remove(ctx, tx, cal, ref, o)
		return err
	})
	return changes, err
}

func (s *Store) remove(ctx context.Context, tx *sqlitedb.Tx, cal catalog.Calendar, ref string, o Options) ([]Change, error) {
	var objectID string
	err := tx.QueryRowContext(ctx, `SELECT id FROM calendar_objects WHERE calendar_id = ? AND provider_ref = ?`, cal.ID, ref).Scan(&objectID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return s.removeObject(ctx, tx, cal, objectID, ref, o, time.Time{})
}

func (s *Store) removeObject(ctx context.Context, tx *sqlitedb.Tx, cal catalog.Calendar, objectID, ref string, o Options, emitAfter time.Time) ([]Change, error) {
	old, err := s.objectComponents(ctx, tx, objectID)
	if err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM calendar_objects WHERE id = ?`, objectID); err != nil {
		return nil, err
	}
	var changes []Change
	o.batch.written = true
	loc := cal.Location(time.UTC)
	for _, r := range old {
		o.batch.uids[r.ev.UID] = true
		before := r.ev
		if r.unannounced || unannounced(ref, &before) {
			continue
		}
		if !emitAfter.IsZero() && !before.IsRecurring() {
			// A full listing bounded in time: an event that ended before the
			// bound was not listed because it is old, not because it is gone.
			if _, end := bounds(&before, loc); end < emitAfter.UnixMilli() {
				continue
			}
		}
		changes = append(changes, Change{Kind: "deleted", EventID: r.id, RecurrenceID: r.ev.RecurrenceID, Calendar: cal, Before: &before, Origin: o.Origin})
	}
	return changes, s.finish(ctx, tx, cal, changes, o)
}

// Prune removes the objects of a full listing that the provider did not
// list. since is the listing's lower bound (zero: none).
func (s *Store) Prune(ctx context.Context, tx *sqlitedb.Tx, cal catalog.Calendar, seen []string, since time.Time, o Options) (changes []Change, err error) {
	err = s.Batch(ctx, tx, cal, o, func(o Options) error {
		changes, err = s.prune(ctx, tx, cal, seen, since, o)
		return err
	})
	return changes, err
}

func (s *Store) prune(ctx context.Context, tx *sqlitedb.Tx, cal catalog.Calendar, seen []string, since time.Time, o Options) ([]Change, error) {
	listed := make(map[string]bool, len(seen))
	for _, r := range seen {
		listed[r] = true
	}
	rows, err := tx.QueryContext(ctx, `SELECT id, provider_ref FROM calendar_objects WHERE calendar_id = ?`, cal.ID)
	objs, err := store.Collect(rows, err, func(r *sql.Rows) ([2]string, error) {
		var v [2]string
		return v, r.Scan(&v[0], &v[1])
	})
	if err != nil {
		return nil, err
	}
	var all []Change
	for _, obj := range objs {
		if listed[obj[1]] {
			continue
		}
		ch, err := s.removeObject(ctx, tx, cal, obj[0], obj[1], o, since)
		if err != nil {
			return nil, err
		}
		all = append(all, ch...)
	}
	return all, nil
}

func (s *Store) finish(ctx context.Context, tx *sqlitedb.Tx, cal catalog.Calendar, changes []Change, o Options) error {
	if len(changes) == 0 {
		return nil
	}
	for _, ch := range changes {
		if err := s.st.Notify(ctx, tx, store.Change{Kind: "event", Action: ch.Kind, ID: ch.EventID}); err != nil {
			return err
		}
		if o.Emit && s.emit != nil {
			if err := s.emit.EventChanged(ctx, tx, ch); err != nil {
				return err
			}
		}
	}
	return nil
}

// bounds returns the stored start and end of a component in milliseconds:
// for a series, its first occurrence's start and the end of its rule (or
// far in the future).
func bounds(ev *calendar.Event, loc *time.Location) (start, end int64) {
	s, err := ev.Start.Instant(loc)
	if err != nil {
		return 0, 0
	}
	e, err := ev.End.Instant(loc)
	if err != nil || e.Before(s) {
		e = s
	}
	if ev.IsRecurring() {
		e = seriesEnd(ev, s, loc)
	}
	return s.UnixMilli(), e.UnixMilli()
}

// farFuture marks series without an end.
var farFuture = time.Date(9999, 1, 1, 0, 0, 0, 0, time.UTC) //nolint:gochecknoglobals // constant

// seriesEnd expands in the calendar's zone, where floating and all-day
// occurrences fall.
func seriesEnd(ev *calendar.Event, start time.Time, loc *time.Location) time.Time {
	for _, l := range ev.Recurrence {
		name, value, _ := strings.Cut(l, ":")
		if !strings.EqualFold(strings.SplitN(name, ";", 2)[0], "RRULE") {
			continue
		}
		up := strings.ToUpper(value)
		if !strings.Contains(up, "UNTIL=") && !strings.Contains(up, "COUNT=") {
			return farFuture
		}
	}
	// Expansion works through every instance from the start up to the end
	// of the window, so grow the window: a long series (more than
	// calendar.MaxOccurrences) stops early, as having no end.
	for span := time.Hour; ; span *= 2 {
		to := start.Add(span)
		if span > farFuture.Sub(start)/2 {
			to = farFuture
		}
		occ, err := calendar.Expand(ev, nil, start, to, loc)
		switch {
		case err != nil:
			return farFuture
		case to.Equal(farFuture) && len(occ) == 0:
			return farFuture
		case to.Equal(farFuture):
			return occ[len(occ)-1].EndAt
		}
	}
}

// materialize rewrites the occurrences of one UID in a calendar.
func (s *Store) materialize(ctx context.Context, tx *sqlitedb.Tx, cal catalog.Calendar, uid string, w Window) error {
	rows, err := tx.QueryContext(ctx, `SELECT id, object_id, content_hash, version, data FROM calendar_events WHERE calendar_id = ? AND uid = ?`, cal.ID, uid)
	comps, err := store.Collect(rows, err, func(r *sql.Rows) (row, error) {
		var v row
		var data string
		if err := r.Scan(&v.id, &v.objectID, &v.hash, &v.version, &data); err != nil {
			return v, err
		}
		return v, json.Unmarshal([]byte(data), &v.ev)
	})
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM calendar_occurrences WHERE calendar_id = ? AND event_id IN (SELECT id FROM calendar_events
		WHERE calendar_id = ? AND uid = ?)`, cal.ID, cal.ID, uid); err != nil {
		return err
	}
	var master *row
	var overrides []*calendar.Event
	byRID := map[string]string{}
	for i := range comps {
		if comps[i].ev.RecurrenceID == "" {
			master = &comps[i]
			continue
		}
		overrides = append(overrides, &comps[i].ev)
		byRID[comps[i].ev.RecurrenceID] = comps[i].id
	}
	loc := cal.Location(time.UTC)
	insert := func(eventID string, o calendar.Occurrence, overrideID string) error {
		var ov any
		if overrideID != "" {
			ov = overrideID
		}
		transparent := o.Event != nil && o.Event.Transparency == calendar.Transparent
		_, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO calendar_occurrences (event_id, recurrence_id, calendar_id, override_id, start_at, end_at,
			all_day, start_date, end_date, status, transparent) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			eventID, o.RecurrenceID, cal.ID, ov, o.StartAt.UnixMilli(), o.EndAt.UnixMilli(), o.AllDay, o.Start.Date, o.End.Date, o.Status(), transparent)
		return err
	}
	if master == nil {
		// Only modified instances of a series the calendar does not have
		// (an invitation to one occurrence): each stands alone.
		for i := range comps {
			if comps[i].ev.Status == calendar.StatusCancelled {
				continue
			}
			single := comps[i].ev
			rid := single.RecurrenceID
			single.RecurrenceID = ""
			occ, err := calendar.Expand(&single, nil, time.Time{}, farFuture, loc)
			if err != nil {
				return err
			}
			for _, o := range occ {
				o.RecurrenceID = rid
				if err := insert(comps[i].id, o, ""); err != nil {
					return err
				}
			}
		}
		return nil
	}
	from, to := w.From, w.To
	if !master.ev.IsRecurring() {
		from, to = time.Time{}, farFuture
	}
	occ, err := calendar.Expand(&master.ev, overrides, from, to, loc)
	if err != nil && !errors.Is(err, calendar.ErrExpansionLimit) {
		s.log.Warn("expanding a series failed", "calendar", cal.ID, "uid", uid, "error", err)
		return nil
	}
	for _, o := range occ {
		ovID := ""
		if o.Override != nil {
			ovID = byRID[o.RecurrenceID]
		}
		if err := insert(master.id, o, ovID); err != nil {
			return fmt.Errorf("occurrence %s: %w", o.RecurrenceID, err)
		}
	}
	return nil
}

// Rematerialize expands every series of a calendar again for a new window,
// as time moves on.
func (s *Store) Rematerialize(ctx context.Context, tx *sqlitedb.Tx, cal catalog.Calendar, w Window) error {
	rows, err := tx.QueryContext(ctx, `SELECT DISTINCT uid FROM calendar_events WHERE calendar_id = ? AND recurring = 1`, cal.ID)
	uids, err := store.Collect(rows, err, func(r *sql.Rows) (string, error) {
		var u string
		return u, r.Scan(&u)
	})
	if err != nil {
		return err
	}
	for _, u := range uids {
		if err := s.materialize(ctx, tx, cal, u, w); err != nil {
			return err
		}
	}
	return nil
}

// OwnerColumn selects the owner of the event in row e of calendar_events. An
// occurrence belongs to the owner of its series.
const OwnerColumn = `COALESCE((SELECT s.owner FROM calendar_events s WHERE s.calendar_id = e.calendar_id AND s.uid = e.uid AND s.recurrence_id = ''), '')`

// SetOwner stores the MCP client that created an event or series through
// Chronicle. Syncs and later changes keep it for as long as the event is stored:
// one that a sync removes and later brings back is a new event without an owner.
func (s *Store) SetOwner(ctx context.Context, tx *sqlitedb.Tx, eventID, clientID string) error {
	_, err := tx.ExecContext(ctx, `UPDATE calendar_events SET owner = ? WHERE id = ? AND recurrence_id = ''`, clientID, eventID)
	return err
}

// Owner is the MCP client that created an event through Chronicle, as stored in
// tx: "" when none did, it is not known or the event is not stored.
func (s *Store) Owner(ctx context.Context, tx *sqlitedb.Tx, eventID string) (owner string, err error) {
	err = tx.QueryRowContext(ctx, `SELECT `+OwnerColumn+` FROM calendar_events e WHERE e.id = ?`, eventID).Scan(&owner)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return owner, err
}

// Known returns the stored ETags of a calendar's objects by ref.
func (s *Store) Known(ctx context.Context, calendarID string) (map[string]string, error) {
	rows, err := s.st.Read().QueryContext(ctx, `SELECT provider_ref, etag FROM calendar_objects WHERE calendar_id = ?`, calendarID)
	list, err := store.Collect(rows, err, func(r *sql.Rows) ([2]string, error) {
		var v [2]string
		return v, r.Scan(&v[0], &v[1])
	})
	if err != nil {
		return nil, err
	}
	out := make(map[string]string, len(list))
	for _, v := range list {
		out[v[0]] = v[1]
	}
	return out, nil
}

// Object reads a stored object with its components, masters first.
func (s *Store) Object(ctx context.Context, objectID string) (*provider.Object, error) {
	var o provider.Object
	err := s.st.Read().QueryRowContext(ctx, `SELECT provider_ref, etag, raw FROM calendar_objects WHERE id = ?`, objectID).Scan(&o.Ref, &o.ETag, &o.Raw)
	if err != nil {
		return nil, err
	}
	rows, err := s.st.Read().QueryContext(ctx, `SELECT data FROM calendar_events WHERE object_id = ? ORDER BY recurrence_id != '', recurrence_id`, objectID)
	o.Events, err = store.Collect(rows, err, func(r *sql.Rows) (calendar.Event, error) {
		var data string
		var ev calendar.Event
		if err := r.Scan(&data); err != nil {
			return ev, err
		}
		return ev, json.Unmarshal([]byte(data), &ev)
	})
	return &o, err
}
