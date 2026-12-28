package proposals

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/aurimasniekis/go-x/apperr"
	"github.com/aurimasniekis/go-x/sqlitedb"

	"github.com/aurimasniekis/go-chronicle/internal/agenda"
	"github.com/aurimasniekis/go-chronicle/internal/calendar"
	"github.com/aurimasniekis/go-chronicle/internal/catalog"
	"github.com/aurimasniekis/go-chronicle/internal/eventstore"
	"github.com/aurimasniekis/go-chronicle/internal/provider"
)

// split is how a change of this and future occurrences divides a series: the
// old series ends before the occurrence, then a new series continues from it
// with the change. It is stored with every attempt, because the provider holds
// nothing of the new part between the two steps.
type split struct {
	// Head and Next are the recurrences of the old series and its new part.
	Head []string `json:"head"`
	Next []string `json:"next,omitempty"`
	// Rest is the hash of the old series without its recurrence.
	Rest string `json:"rest"`
}

func newSplit(series, after *calendar.Event, recurrenceID string, loc *time.Location) (*split, error) {
	head, tail, err := calendar.SplitRecurrence(series, recurrenceID, loc)
	if err != nil {
		return nil, err
	}
	next := after.Recurrence
	if len(next) == 0 || slices.Equal(next, series.Recurrence) {
		next = tail
	}
	return &split{Head: head, Next: next, Rest: restHash(series)}, nil
}

func restHash(series *calendar.Event) string {
	c := series.Clone()
	c.Recurrence = nil
	return calendar.ContentHash(c)
}

func splits(op, scope string) bool {
	return (op == OpUpdate || op == OpRespond) && scope == calendar.ScopeThisAndFuture
}

// attempt is an earlier attempt to write a proposal, as begin stored it.
type attempt struct {
	// etag is the event's ETag that the attempt was conditional on.
	ref, etag           string
	scope, recurrenceID string
	// occurrence is the ETag of an occurrence that is an object of its own.
	occurrence string
	split      *split
	started    time.Time
}

// lastAttempt is the latest attempt to write a proposal, nil when there is none.
func (s *Service) lastAttempt(ctx context.Context, proposalID string) (*attempt, error) {
	var at attempt
	var request string
	var started int64
	err := s.st.Read().QueryRowContext(ctx, `SELECT provider_ref, request, started_at FROM change_executions WHERE proposal_id = ?
		ORDER BY started_at DESC, rowid DESC LIMIT 1`, proposalID).Scan(&at.ref, &request, &started)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var r struct {
		Scope        string `json:"scope"`
		RecurrenceID string `json:"recurrence_id"`
		ETag         string `json:"etag"`
		Occurrence   string `json:"occurrence_etag"`
		Split        *split `json:"split"`
	}
	if err := json.Unmarshal([]byte(request), &r); err != nil {
		return nil, fmt.Errorf("reading the last attempt: %w", err)
	}
	at.etag, at.scope, at.recurrenceID, at.split, at.started = r.ETag, r.Scope, r.RecurrenceID, r.Split, sqlitedb.FromMillis(started)
	at.occurrence = r.Occurrence
	return &at, nil
}

// mayAskAgain tells whether the reconciler goes on asking about an attempt whose
// outcome the provider does not tell.
func (s *Service) mayAskAgain(ctx context.Context, at *attempt) bool {
	return ctx.Err() != nil || s.Now().Sub(at.started) < giveUp
}

// split ends the old series, unless that is done, and creates its new part. The
// first step is conditional on the series' ETag, the new part has a stable ID,
// so neither writes over an edit or makes a second copy.
func (s *Service) split(ctx context.Context, prov provider.Provider, p Proposal, pl *plan, m provider.Mutation) (provider.Result, error) {
	res := provider.Result{}
	if pl.ended != nil {
		res.Objects = []provider.Object{*pl.ended}
	} else {
		m.Op, m.After = "delete", nil
		var err error
		if res, err = prov.Apply(ctx, m); err != nil {
			return provider.Result{}, err
		}
	}
	next := pl.after.Clone()
	next.RecurrenceID, next.UID, next.ProviderID = "", "", ""
	next.Recurrence = pl.split.Next
	made, err := prov.Apply(ctx, provider.Mutation{Op: "create", CalendarID: pl.cal.ProviderID, After: next, NewID: m.NewID,
		SendUpdates: p.SendUpdates, Zone: m.Zone})
	if err != nil {
		return res, err // the caller finds out what is there
	}
	return provider.Result{Objects: append(res.Objects, made.Objects...), UID: made.UID}, nil
}

// divided: both steps of a split are made. The new part is written only after the
// old series has ended, so with it there, a series that is gone was deleted later.
func (h held) divided() bool { return h.copied == there && (h.original == gone || h.ended) }

// half: this change ended the old series, and the new part is not there. A series
// that has ended proves nothing, as someone else can have ended it: then the later
// occurrences were deleted, or are in a new part of theirs.
func (h held) half() bool {
	return h.copied == gone && h.original == there && h.ended && h.marked && h.asLeft
}

// lookSplit asks the provider what a split has left: the old series is the
// original, its new part the copy.
func (s *Service) lookSplit(ctx context.Context, p Proposal, cal catalog.Calendar, at *attempt) (h held) {
	ctx, cancel := context.WithTimeout(ctx, applyTimeout)
	defer cancel()
	prov, err := s.provider(ctx, cal)
	if err != nil {
		return held{err: err}
	}
	if h.copied, h.copy, h.err = locate(ctx, prov, cal, prov.NewRef(cal.ProviderID, NewID(p.ID))); h.err != nil {
		return h
	}
	if h.original, h.series, h.err = locate(ctx, prov, cal, at.ref); h.series == nil {
		return h
	}
	loc := s.loc(cal)
	h.ended = endsBefore(h.series, at.recurrenceID, loc)
	h.marked = h.series.EndedBy == NewID(p.ID)
	if master := component(h.series, ""); h.ended && at.split != nil {
		wanted := master.Clone()
		wanted.Recurrence = at.split.Head
		h.asLeft = calendar.EndsAs(master, at.split.Head, loc)
		h.untouched = h.asLeft && restHash(master) == at.split.Rest && calendar.SameOccurrences(master, wanted, loc)
	}
	return h
}

// component is the event of an object with a recurrence ID ("": the series or
// single event), nil when there is none.
func component(obj *provider.Object, recurrenceID string) *calendar.Event {
	for i := range obj.Events {
		if obj.Events[i].RecurrenceID == recurrenceID {
			return &obj.Events[i]
		}
	}
	return nil
}

// endsBefore tells whether nothing of a series is left from an occurrence on.
func endsBefore(series *provider.Object, recurrenceID string, loc *time.Location) bool {
	master := component(series, "")
	if master == nil || !calendar.EndsBefore(master, recurrenceID, loc) {
		return false
	}
	cut, err := calendar.ParseRecurrenceKey(recurrenceID)
	return err == nil && !slices.ContainsFunc(series.Events, func(ev calendar.Event) bool {
		at, err := calendar.ParseRecurrenceKey(ev.RecurrenceID)
		return err == nil && !at.Instant(loc).Before(cut.Instant(loc)) && ev.Status != calendar.StatusCancelled
	})
}

// cutOf names the occurrence a split starts from.
func cutOf(p Proposal) string {
	_, rid := agenda.ParseRef(p.Request.Ref)
	at, err := calendar.ParseRecurrenceKey(rid)
	switch {
	case err != nil:
		return rid
	case at.IsDate():
		return at.Wall().Format(calendar.DateLayout)
	}
	loc := time.UTC
	if p.Original != nil {
		loc = p.Original.Start.Location(loc)
	}
	return at.Instant(nil).In(loc).Format("2006-01-02 15:04 MST")
}

// halfSplit, mayBeHalfSplit, partDeleted and notSplit say what is there of a split that is
// not complete.
func halfSplit(p Proposal) string {
	return fmt.Sprintf("the series in %s ends before %s and its new part is missing", p.Calendar, cutOf(p))
}

func mayBeHalfSplit(p Proposal) string {
	return fmt.Sprintf("the series in %s may end before %s without its new part: check the calendar", p.Calendar, cutOf(p))
}

// retryMakesPart follows halfSplit and mayBeHalfSplit in the reason of a failed
// change.
const retryMakesPart = "a retry creates the missing part, so do not also create it by hand"

func partDeleted(p Proposal) string {
	return fmt.Sprintf("the series in %s ends before %s, and its new part was created and then deleted; a retry cannot create it again: to have these occurrences, create a new event",
		p.Calendar, cutOf(p))
}

func notSplit(p Proposal) string {
	return fmt.Sprintf("the series in %s is not divided and has no new part", p.Calendar)
}

// lostSplit tells how a split ends that can neither be complete nor go on, from
// what is there; "" when it can.
func lostSplit(p Proposal, h held) string {
	switch {
	case h.divided() || !h.known():
	case h.copied == there:
		return fmt.Sprintf("the old series in %s goes on after %s beside its new part: someone changed it", p.Calendar, cutOf(p))
	case h.original == gone:
		return fmt.Sprintf("the series is no longer in %s and its new part is missing", p.Calendar)
	case h.ended && !h.marked:
		return fmt.Sprintf("the series in %s already ends before %s, and nothing shows that this change ended it: no new part was created; check the calendar",
			p.Calendar, cutOf(p))
	case h.ended && !h.asLeft:
		return fmt.Sprintf("the series in %s ends before %s, but not where this change ended it, so someone changed it: no new part was created; check the calendar",
			p.Calendar, cutOf(p))
	}
	return ""
}

// resume plans the second step of a split: the old series has ended and stays as
// it is. What is stored may be from before or after the first step.
func (s *Service) resume(ctx context.Context, p Proposal, cal catalog.Calendar, at *attempt, h held) (*plan, error) {
	pl := &plan{cal: cal, object: h.series, ended: h.series, shown: p.Original, after: p.Proposed.Clone(), recurrenceID: at.recurrenceID,
		scope: at.scope, series: true, split: at.split}
	if pl.after == nil || pl.shown == nil {
		return nil, apperr.New(apperr.CodeInvalid, "the proposal has no event")
	}
	rec, err := s.agenda.Event(ctx, p.EventID)
	switch {
	case err == nil:
		pl.rec, pl.owner = &rec, rec.Owner
	case apperr.CodeOf(err) != apperr.CodeNotFound:
		return nil, err
	}
	return pl, pl.times(s.loc(cal))
}

// keepEnded stores an old series that has ended, whoever ended it, so that the next
// change of the event is worked out against it.
func (s *Service) keepEnded(ctx context.Context, p Proposal, cal catalog.Calendar, h held) {
	if h.series == nil || !h.ended || h.divided() {
		return
	}
	if err := s.storeObject(ctx, p, cal, *h.series); err != nil {
		s.log.Warn("storing what an unfinished change left", "proposal", p.ID, "error", err)
	}
}

// splitMade marks a split applied: the new part is there and the old series has
// ended or is gone.
func (s *Service) splitMade(ctx context.Context, p Proposal, cal catalog.Calendar, ref string, h held) error {
	return s.resolved(ctx, p, cal, *h.copy, func(tx *sqlitedb.Tx, opts eventstore.Options) (err error) {
		if h.series == nil {
			_, err = s.events.Remove(ctx, tx, cal, ref, opts)
		} else {
			_, err = s.events.Put(ctx, tx, cal, *h.series, opts)
		}
		return err
	})
}

// failedSplit finishes a split that a provider answered with an error. The
// provider may have carried out the request all the same, so the proposal ends
// by what the calendar holds. The reconciler goes on with it when the provider
// cannot tell, or made the first step.
func (s *Service) failedSplit(ctx context.Context, p Proposal, pl *plan, execID string, res provider.Result, callErr error) (Proposal, error) {
	creating := len(res.Objects) > 0
	end := func(status Status, msg string) (Proposal, error) {
		if err := s.endExecution(ctx, execID, "failed", msg); err != nil {
			return p, err
		}
		return s.finish(ctx, p, status, msg, nil)
	}
	if !creating && (unsent(callErr) || provider.KindOf(callErr) == provider.KindAuth) {
		// Nothing was written.
		tried, err := attempted(ctx, s.st.Read(), p, execID)
		if err != nil {
			return p, err
		}
		if !tried {
			return end(Failed, callErr.Error())
		}
	}
	h := s.lookSplit(ctx, p, pl.cal, &attempt{ref: pl.object.Ref, scope: pl.scope, recurrenceID: pl.recurrenceID, split: pl.split})
	if h.divided() {
		if err := s.splitMade(ctx, p, pl.cal, pl.object.Ref, h); err != nil {
			return p, err
		}
		return s.Get(ctx, p.ID)
	}
	if h.series != nil {
		res.Objects = []provider.Object{*h.series}
	}
	if len(res.Objects) > 0 && h.original != gone {
		if err := s.store(ctx, p, pl, res, nil); err != nil {
			s.log.Warn("storing what a failed change left", "proposal", p.ID, "error", err)
		}
	}
	msg := callErr.Error()
	if !h.known() || h.half() && !creating && h.untouched {
		return s.unanswered(ctx, p, execID, msg, callErr)
	}
	if lost := lostSplit(p, h); lost != "" {
		return end(Stale, msg+"; "+lost)
	}
	switch {
	case errors.Is(callErr, provider.ErrDeleted):
		return end(Failed, msg+"; "+partDeleted(p))
	case !refused(callErr):
		// The change can still be made.
		return end(Failed, msg+"; "+mayBeHalfSplit(p))
	case h.half():
		return end(Failed, msg+"; "+halfSplit(p))
	case provider.KindOf(callErr) == provider.KindConflict:
		return end(Stale, "the event changed at the provider: "+msg+"; "+notSplit(p))
	}
	return end(Failed, msg+"; "+notSplit(p))
}

// findSplit is findOut for a split. With the old series ended and as the change
// left it, only the new part is missing and can be made. When someone changed the
// old series meanwhile, a person decides whether to go on.
func (s *Service) findSplit(ctx context.Context, p Proposal, cal catalog.Calendar, at *attempt) (again bool, found held, err error) {
	h := s.lookSplit(ctx, p, cal, at)
	s.keepEnded(ctx, p, cal, h)
	switch {
	case !h.known():
		if s.mayAskAgain(ctx, at) {
			return false, held{}, h.err
		}
		return false, held{}, s.endUnfinished(ctx, p, Failed, fmt.Sprintf("the outcome could not be confirmed: %v; %s", h.err, mayBeHalfSplit(p)))
	case h.divided():
		return false, held{}, s.splitMade(ctx, p, cal, at.ref, h)
	case h.half() && h.untouched:
		return true, h, nil
	case h.half():
		return false, held{}, s.endUnfinished(ctx, p, Failed, "the event changed meanwhile; "+halfSplit(p))
	}
	if lost := lostSplit(p, h); lost != "" {
		return false, held{}, s.endUnfinished(ctx, p, Stale, lost)
	}
	switch same, err := s.unchanged(ctx, p, at, h.series); {
	case err != nil:
		return false, held{}, err
	case same:
		return true, h, nil
	}
	return false, held{}, s.endUnfinished(ctx, p, Stale, "the event changed; "+notSplit(p))
}

// unchanged tells whether nothing has written to an event since the last attempt,
// so that the change can be written again. An event that someone restored counts as
// changed, although it is as it was. An error means that the store cannot tell.
func (s *Service) unchanged(ctx context.Context, p Proposal, at *attempt, obj *provider.Object) (bool, error) {
	if at.etag != "" && obj.ETag != at.etag && at.occurrence == "" {
		return false, nil
	}
	pl, err := s.plan(ctx, p.Request, p.Proposed)
	if apperr.CodeOf(err) == apperr.CodeInternal {
		return false, err
	}
	// Any other error says that the event is not there to be changed like this.
	planned := err == nil && pl.before != nil && calendar.ContentHash(pl.before) == p.baseHash
	if planned && at.occurrence != "" {
		// The stored object is the series.
		return obj.ETag == at.occurrence, nil
	}
	return planned && obj.ETag == pl.object.ETag, nil
}

// changesInPlace tells whether a change alters an event in one step and keeps it:
// an update, a response or a delete of occurrences.
func changesInPlace(op, scope string) bool {
	switch op {
	case OpUpdate, OpRespond:
		return !splits(op, scope)
	case OpDelete:
		return scope == calendar.ScopeThisOccurrence || scope == calendar.ScopeThisAndFuture
	}
	return false
}

// lookChange asks the provider about the event of a change made in place. made:
// the event has what the change writes, which is the only proof that it was made.
func (s *Service) lookChange(ctx context.Context, p Proposal, cal catalog.Calendar, at *attempt) (is presence, obj *provider.Object, made bool, err error) {
	ctx, cancel := context.WithTimeout(ctx, applyTimeout)
	defer cancel()
	prov, err := s.provider(ctx, cal)
	if err != nil {
		return unknown, nil, false, err
	}
	ref, own := at.ref, ""
	if at.scope == calendar.ScopeThisOccurrence {
		if own = prov.OccurrenceRef(at.ref, at.recurrenceID); own != "" {
			// Also what the caller finishes the change with.
			ref, at.ref = own, own
		}
	}
	is, obj, err = locate(ctx, prov, cal, ref)
	if obj == nil {
		if is == gone && own != "" && p.Operation == OpDelete {
			// A cancelled occurrence says that its series leaves it out.
			if obj, err = prov.Get(ctx, cal.ProviderID, own); err != nil && provider.KindOf(err) != provider.KindNotFound {
				return unknown, nil, false, err
			}
			return is, obj, true, nil
		}
		// Without the event, its occurrences are gone too.
		return is, nil, is == gone && p.Operation == OpDelete, err
	}
	loc := s.loc(cal)
	switch {
	case p.Operation == OpDelete && at.scope == calendar.ScopeThisAndFuture:
		made = endsBefore(obj, at.recurrenceID, loc)
	case p.Operation == OpDelete && own != "":
		// It is there, so it is not cancelled.
	case p.Operation == OpDelete:
		master := component(obj, "")
		made = master != nil && component(obj, at.recurrenceID) == nil && calendar.Excludes(master, at.recurrenceID, loc)
	default:
		rid := ""
		if at.scope == calendar.ScopeThisOccurrence {
			rid = at.recurrenceID
		}
		ev := component(obj, rid)
		made = ev != nil && calendar.Holds(ev, p.Original, p.Proposed)
	}
	return is, obj, made, nil
}

// changeMade marks a change made in place applied. obj is nil when the event is
// gone.
func (s *Service) changeMade(ctx context.Context, p Proposal, cal catalog.Calendar, ref string, obj *provider.Object) error {
	if obj == nil {
		return s.resolvedDelete(ctx, p, cal, ref)
	}
	if p.Operation == OpRespond && lacksGuests(p, obj) {
		s.warnOfGuests(&p)
	}
	return s.resolved(ctx, p, cal, *obj)
}

// failedChange finishes a change made in place that a provider answered with an
// error, by what the provider holds where the answer leaves that open.
func (s *Service) failedChange(ctx context.Context, p Proposal, pl *plan, execID string, callErr error) (Proposal, error) {
	status, msg := Failed, callErr.Error()
	kind := provider.KindOf(callErr)
	var e *provider.Error
	answered := errors.As(callErr, &e) && e.Status != 0
	if answered && (!refused(callErr) || kind == provider.KindConflict || kind == provider.KindNotFound) {
		is, obj, made, err := s.lookChange(ctx, p, pl.cal, &attempt{ref: pl.object.Ref, scope: pl.scope, recurrenceID: pl.recurrenceID})
		if made {
			if err := s.changeMade(ctx, p, pl.cal, pl.object.Ref, obj); err != nil {
				return p, err
			}
			return s.Get(ctx, p.ID)
		}
		if err != nil {
			s.log.Warn("finding out what became of a failed change", "proposal", p.ID, "error", err)
		}
		switch {
		case is == gone:
			status, msg = Stale, msg+"; the event is no longer in "+pl.cal.Alias
		case is == unknown || !refused(callErr):
			msg += "; the change may have been made: check the event in " + pl.cal.Alias
		default:
			status, msg = Stale, "the event changed at the provider: "+msg
		}
	} else if kind == provider.KindNotFound {
		status, msg = Stale, "the event changed at the provider: "+msg
	}
	if err := s.endExecution(ctx, execID, "failed", msg); err != nil {
		return p, err
	}
	return s.finish(ctx, p, status, msg, nil)
}

// findChange is findOut for a change made in place.
func (s *Service) findChange(ctx context.Context, p Proposal, cal catalog.Calendar, at *attempt) (again bool, err error) {
	asked := at.ref
	is, obj, made, err := s.lookChange(ctx, p, cal, at)
	// An occurrence that is an object of its own is compared by its own ETag. An
	// attempt stored without one leaves nothing to compare it with.
	unproven := at.ref != asked && at.occurrence == ""
	switch {
	case made:
		return false, s.changeMade(ctx, p, cal, at.ref, obj)
	case is == unknown:
		if s.mayAskAgain(ctx, at) {
			return false, err
		}
		return false, s.endUnfinished(ctx, p, Failed, fmt.Sprintf("the outcome could not be confirmed: %v; check the event in %s", err, cal.Alias))
	case is == gone:
		return false, s.endUnfinished(ctx, p, Stale, "the event is no longer in "+cal.Alias)
	}
	switch same, err := s.unchanged(ctx, p, at, obj); {
	case err != nil:
		return false, err
	case same:
		return true, nil
	}
	if unproven {
		return false, s.endUnfinished(ctx, p, Stale, "the outcome could not be confirmed, and whether the occurrence has changed since cannot be checked; check it in "+
			cal.Alias+" and propose the change again")
	}
	return false, s.endUnfinished(ctx, p, Stale, "the outcome could not be confirmed and the event has changed since; check it at the provider")
}
