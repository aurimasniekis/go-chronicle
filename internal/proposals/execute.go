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
	"github.com/aurimasniekis/go-x/ulid"

	"github.com/aurimasniekis/go-chronicle/internal/calendar"
	"github.com/aurimasniekis/go-chronicle/internal/catalog"
	"github.com/aurimasniekis/go-chronicle/internal/clients"
	"github.com/aurimasniekis/go-chronicle/internal/eventstore"
	"github.com/aurimasniekis/go-chronicle/internal/policy"
	"github.com/aurimasniekis/go-chronicle/internal/provider"
	"github.com/aurimasniekis/go-chronicle/internal/store"
)

// applyTimeout bounds one provider call.
const applyTimeout = 45 * time.Second

// Execute applies an approved proposal and returns it in its new state:
// applied, stale, failed, or applying when the provider's answer was lost
// (then the reconciler finishes it). The stored approval is what allows it, so
// it is the server's own work, whoever approved. An approval by the policy
// alone is checked again and may end withdrawn; see stopped.
func (s *Service) Execute(ctx context.Context, id string) (Proposal, error) {
	return s.execute(ctx, id, copyUnknown)
}

// moveCopy is what the providers were last seen to hold of a move.
type moveCopy int

const (
	// copyUnknown: not asked, so an earlier attempt may have left a copy.
	copyUnknown moveCopy = iota
	// copyNone: there is no copy in the target calendar.
	copyNone
	// copyBoth: the copy and the original both exist.
	copyBoth
)

func (s *Service) execute(ctx context.Context, id string, found moveCopy) (Proposal, error) {
	ctx = store.OwnWork(ctx)
	p, err := s.Get(ctx, id)
	if err != nil {
		return p, err
	}
	if p.Status != Approved {
		return p, apperr.New(apperr.CodeConflict, "proposal #%d is %s, not approved", p.Number, p.Status)
	}
	if _, err := s.cat.Calendar(ctx, p.CalendarID); err != nil {
		return p, err
	}
	defer s.lock(p)()
	// Re-read under the lock: the syncer may have changed the event.
	if p, err = s.Get(ctx, id); err != nil || p.Status != Approved {
		return p, err
	}
	pl, err := s.plan(ctx, p.Request, p.Proposed)
	if err != nil {
		if apperr.CodeOf(err) != apperr.CodeNotFound {
			return s.abandon(ctx, p, Failed, err.Error(), found)
		}
		left, err := s.left(ctx, s.st.Read(), p, found)
		if err != nil {
			return p, err
		}
		if left != "" {
			return s.finish(ctx, p, Stale, fmt.Sprintf("the event no longer exists in %s; check %s for a copy", p.Calendar, p.Target), nil)
		}
		return s.finish(ctx, p, Stale, "the event no longer exists", nil)
	}
	if pl.before != nil && calendar.ContentHash(pl.before) != p.baseHash {
		return s.abandon(ctx, p, Stale, "the event changed after the proposal was made", found)
	}
	if !pl.cal.Writable() || p.Operation == OpMove && !pl.target.Writable() {
		return s.abandon(ctx, p, Failed, "Chronicle cannot write to this calendar", found)
	}
	execID, err := s.begin(ctx, p, pl, found)
	if err != nil {
		return p, err
	}
	if p, err = s.Get(ctx, id); err != nil || p.Status != Applying {
		return p, err // stopped
	}
	res, err := s.call(ctx, p, pl)
	return s.complete(ctx, p, pl, execID, res, err)
}

// abandon ends a change that is not going to be written, saying what an earlier
// attempt of a move left behind.
func (s *Service) abandon(ctx context.Context, p Proposal, to Status, reason string, found moveCopy) (Proposal, error) {
	left, err := s.left(ctx, s.st.Read(), p, found)
	if err != nil {
		return p, err
	}
	if left != "" {
		reason += "; " + left
	}
	return s.finish(ctx, p, to, reason, nil)
}

// left tells where the event of an unfinished move is, when an attempt has or
// may have made the copy; else "".
func (s *Service) left(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, p Proposal, found moveCopy) (string, error) {
	if p.Operation != OpMove || found == copyNone {
		return "", nil
	}
	if found == copyBoth {
		return inBoth(p.Calendar, p.Target), nil
	}
	var tried bool
	if err := q.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM change_executions WHERE proposal_id = ?)`, p.ID).Scan(&tried); err != nil || !tried {
		return "", err
	}
	return mayBeInBoth(p.Calendar, p.Target), nil
}

// inBoth and mayBeInBoth say where the event of a move is. Only what the
// providers were seen to hold suggests deleting anything.
func inBoth(from, to string) string {
	return fmt.Sprintf("the event is in both calendars: the original stays in %s, and the extra copy in %s can be deleted", from, to)
}

func mayBeInBoth(from, to string) string {
	return fmt.Sprintf("the event may be in both calendars: check %s and %s", from, to)
}

// lock holds the calendars p changes until the returned function is called. A
// move holds both, always locked in the same order so two opposite moves
// cannot wait on each other.
func (s *Service) lock(p Proposal) (unlock func()) {
	ids := []string{p.CalendarID}
	if p.Operation == OpMove && p.TargetID != p.CalendarID {
		ids = append(ids, p.TargetID)
		slices.Sort(ids)
	}
	var held []func()
	for _, id := range ids {
		held = append(held, s.events.Lock(id))
	}
	return func() {
		for _, u := range held {
			u()
		}
	}
}

// begin marks the proposal applying and writes the execution row before the
// provider is called, so a crash leaves a trace to reconcile. A change that is
// to be stopped becomes withdrawn instead.
func (s *Service) begin(ctx context.Context, p Proposal, pl *plan, found moveCopy) (string, error) {
	execID, err := ulid.NewPrefixed("exe")
	if err != nil {
		return "", err
	}
	reqJSON, _ := json.Marshal(map[string]any{"operation": p.Operation, "scope": pl.scope, "recurrence_id": pl.recurrenceID,
		"base_etag": p.baseETag, "new_id": NewID(p.ID)})
	ref := ""
	if pl.object != nil {
		ref = pl.object.Ref
	}
	var clientID any
	if p.ClientID != "" {
		clientID = p.ClientID
	}
	return execID, s.st.Tx(ctx, "proposal.applying", func(tx *sqlitedb.Tx) error {
		if ended, err := s.stopped(ctx, tx, p, pl, found); err != nil {
			return err
		} else if ended != nil {
			return s.finishTx(ctx, tx, p, Withdrawn, ended.Message, ended.Reason, System)
		}
		if err := s.transition(ctx, tx, p, Applying, ""); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO change_executions (id, proposal_id, client_id, calendar_id, operation, provider_ref, state,
			request, started_at) VALUES (?, ?, ?, ?, ?, ?, 'running', ?, ?)`, execID, p.ID, clientID, pl.cal.ID, p.Operation, ref, string(reqJSON),
			tx.NowMillis()); err != nil {
			return err
		}
		return s.history(ctx, tx, p.ID, "applying", System, map[string]any{"execution": execID})
	})
}

// stopped tells why an approved change is not written, as stored in tx: only
// the policy approved it, and the client may not have it written any more. nil:
// it is written.
func (s *Service) stopped(ctx context.Context, tx *sqlitedb.Tx, p Proposal, pl *plan, found moveCopy) (*clients.Ended, error) {
	if p.ClientID == "" || p.DecidedBy != policyApproval {
		return nil, nil
	}
	ended, err := s.clients.EndedTx(ctx, tx, p.ClientID, p.tokenID, toolFor[p.Operation])
	if err != nil {
		return nil, err
	}
	if ended == nil {
		d, _, err := s.decideTx(ctx, tx, p.Request, pl, p.ClientID, len(p.Conflicts) > 0)
		if err != nil || d.Outcome == policy.Apply {
			return nil, err
		}
		ended = &clients.Ended{Reason: "calendar_access", Message: "the calendar's policy does not approve it: " + d.Reason}
	}
	kept, err := s.left(ctx, tx, p, found)
	if err != nil {
		return nil, err
	}
	if kept == "" {
		kept = "nothing changed"
	}
	return &clients.Ended{Reason: ended.Reason, Message: ended.Message + "; " + kept}, nil
}

func (s *Service) provider(ctx context.Context, cal catalog.Calendar) (provider.Provider, error) {
	acc, err := s.cat.Account(ctx, cal.AccountID)
	if err != nil {
		return nil, err
	}
	return s.conn.Provider(ctx, acc)
}

// call makes the provider change.
func (s *Service) call(ctx context.Context, p Proposal, pl *plan) (provider.Result, error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), applyTimeout)
	defer cancel()
	prov, err := s.provider(ctx, pl.cal)
	if err != nil {
		return provider.Result{}, err
	}
	m := provider.Mutation{CalendarID: pl.cal.ProviderID, Target: pl.object, RecurrenceID: pl.recurrenceID, Scope: pl.scope,
		Before: pl.before, After: pl.after, NewID: NewID(p.ID), SendUpdates: p.SendUpdates, Zone: s.loc(pl.cal)}
	if pl.rec != nil {
		m.UID = pl.rec.Event.UID
	}
	switch p.Operation {
	case OpCreate:
		m.Op = "create"
		m.UID = ""
	case OpUpdate:
		m.Op = "update"
	case OpDelete:
		m.Op = "delete"
	case OpRespond:
		m.Op = "respond"
		m.Response = p.Request.Response
	case OpMove:
		return s.move(ctx, prov, p, pl, m)
	}
	return prov.Apply(ctx, m)
}

// move copies the event to the target calendar, then deletes the original.
// Both steps are idempotent: the copy has a stable ID, the delete is
// conditional on the original's ETag.
func (s *Service) move(ctx context.Context, src provider.Provider, p Proposal, pl *plan, m provider.Mutation) (provider.Result, error) {
	dst := src
	if pl.target.AccountID != pl.cal.AccountID {
		var err error
		if dst, err = s.provider(ctx, pl.target); err != nil {
			return provider.Result{}, err
		}
	}
	copied := pl.after.Clone()
	copied.ProviderID, copied.URL = "", ""
	created, err := dst.Apply(ctx, provider.Mutation{Op: "create", CalendarID: pl.target.ProviderID, After: copied, NewID: m.NewID,
		SendUpdates: "none", Zone: s.loc(pl.target)})
	if err != nil {
		return provider.Result{}, err
	}
	m.Op = "delete"
	m.After = nil
	removed, err := src.Apply(ctx, m)
	if err != nil {
		return created, err // complete finds out where the event is
	}
	created.Deleted = append(created.Deleted, removed.Deleted...)
	created.Objects = append(created.Objects, removed.Objects...)
	return created, nil
}

// complete stores what the provider returned and finishes the proposal.
func (s *Service) complete(ctx context.Context, p Proposal, pl *plan, execID string, res provider.Result, callErr error) (Proposal, error) {
	ctx = context.WithoutCancel(ctx)
	if callErr != nil {
		state, status := "failed", Failed
		switch {
		case provider.IsUncertain(callErr):
			state, status = "uncertain", Applying
		case provider.KindOf(callErr) == provider.KindConflict || provider.KindOf(callErr) == provider.KindNotFound && p.Operation != OpCreate:
			status = Stale
		}
		msg := callErr.Error()
		if status == Stale {
			msg = "the event changed at the provider: " + msg
		}
		if p.Operation == OpMove && status != Applying {
			return s.failedMove(ctx, p, pl, execID, res, status, msg)
		}
		// A move whose copy succeeded keeps the copy.
		if len(res.Objects) > 0 {
			if err := s.store(ctx, p, pl, res, nil); err != nil {
				s.log.Warn("storing the result of a failed change", "proposal", p.ID, "error", err)
			}
		}
		if err := s.endExecution(ctx, execID, state, msg); err != nil {
			return p, err
		}
		if status == Applying {
			s.log.Warn("the provider's answer was lost; the change will be reconciled", "proposal", p.ID, "error", callErr)
			err := s.st.Tx(ctx, "proposal.uncertain", func(tx *sqlitedb.Tx) error {
				if _, err := tx.ExecContext(ctx, `UPDATE proposals SET last_error = ?, updated_at = ?, version = version + 1 WHERE id = ?`,
					msg, tx.NowMillis(), p.ID); err != nil {
					return err
				}
				if err := s.history(ctx, tx, p.ID, "uncertain", System, map[string]any{"error": msg}); err != nil {
					return err
				}
				return s.st.Notify(ctx, tx, store.Change{Kind: "proposal", Action: "uncertain", ID: p.ID})
			})
			if err != nil {
				return p, err
			}
			return s.Get(ctx, p.ID)
		}
		return s.finish(ctx, p, status, msg, nil)
	}
	var eventID string
	err := s.st.Tx(ctx, "proposal.applied", func(tx *sqlitedb.Tx) error {
		var err error
		if eventID, err = s.storeTx(ctx, tx, p, pl, res); err != nil {
			return err
		}
		result, _ := json.Marshal(map[string]any{"uid": res.UID, "recurrence_id": res.RecurrenceID, "event_id": eventID, "deleted": res.Deleted})
		if _, err := tx.ExecContext(ctx, `UPDATE change_executions SET state = 'succeeded', result = ?, finished_at = ? WHERE id = ?`,
			string(result), tx.NowMillis(), execID); err != nil {
			return err
		}
		return s.applied(ctx, tx, p, eventID)
	})
	if err != nil {
		return p, err
	}
	return s.Get(ctx, p.ID)
}

func (s *Service) endExecution(ctx context.Context, execID, state, msg string) error {
	return s.st.Tx(ctx, "proposal.execution", func(tx *sqlitedb.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE change_executions SET state = ?, error = ?, finished_at = ? WHERE id = ?`, state, msg,
			tx.NowMillis(), execID)
		return err
	})
}

// failedMove finishes a move that a provider answered with an error. The
// provider may have carried out the request all the same, so the proposal ends
// by what both calendars are found to hold.
func (s *Service) failedMove(ctx context.Context, p Proposal, pl *plan, execID string, res provider.Result, status Status, msg string) (Proposal, error) {
	look, cancel := context.WithTimeout(ctx, applyTimeout)
	defer cancel()
	original, copied, lookErr := s.look(look, p, pl.cal, pl.target, pl.object.Ref)
	switch {
	case lookErr != nil:
		s.log.Warn("finding out where the event of a failed move is", "proposal", p.ID, "error", lookErr)
		msg += "; " + mayBeInBoth(pl.cal.Alias, pl.target.Alias)
		if len(res.Objects) > 0 {
			copied = &res.Objects[0]
		}
	case !original && copied != nil:
		if err := s.moved(ctx, p, pl.cal, pl.target, pl.object.Ref, *copied); err != nil {
			return p, err
		}
		return s.Get(ctx, p.ID)
	case !original:
		msg += "; " + inNeither(pl.cal.Alias, pl.target.Alias)
	case copied != nil:
		msg += "; " + inBoth(pl.cal.Alias, pl.target.Alias)
	}
	if copied != nil {
		if err := s.storeCopy(ctx, p, pl.target, *copied); err != nil {
			s.log.Warn("storing the copy of a failed move", "proposal", p.ID, "error", err)
		}
	}
	if err := s.endExecution(ctx, execID, "failed", msg); err != nil {
		return p, err
	}
	return s.finish(ctx, p, status, msg, nil)
}

func inNeither(from, to string) string {
	return fmt.Sprintf("the event is in neither calendar: not in %s and not in %s", from, to)
}

// look asks the providers what a move has left of the event: whether the
// original is there, and the copy, nil when there is none. It asks them about
// both, as a sync may have stored either of them or not.
func (s *Service) look(ctx context.Context, p Proposal, cal, target catalog.Calendar, ref string) (original bool, copied *provider.Object, err error) {
	src, err := s.provider(ctx, cal)
	if err != nil {
		return false, nil, err
	}
	dst := src
	if target.AccountID != cal.AccountID {
		if dst, err = s.provider(ctx, target); err != nil {
			return false, nil, err
		}
	}
	if copied, err = dst.Find(ctx, target.ProviderID, NewID(p.ID)); err != nil {
		return false, nil, err
	}
	if copied != nil {
		if gone, err := s.deleted(ctx, target, copied); err != nil {
			return false, nil, err
		} else if gone {
			copied = nil
		}
	}
	obj, err := src.Get(ctx, cal.ProviderID, ref)
	if provider.KindOf(err) == provider.KindNotFound {
		return false, copied, nil
	}
	if err != nil {
		return false, nil, err
	}
	gone, err := s.deleted(ctx, cal, obj)
	return !gone, copied, err
}

// moved marks a move applied: the copy is there and the original is gone.
func (s *Service) moved(ctx context.Context, p Proposal, cal, target catalog.Calendar, ref string, copied provider.Object) error {
	return s.resolved(ctx, p, target, copied, func(tx *sqlitedb.Tx, opts eventstore.Options) error {
		_, err := s.events.Remove(ctx, tx, cal, ref, opts)
		return err
	})
}

func (s *Service) storeCopy(ctx context.Context, p Proposal, target catalog.Calendar, copied provider.Object) error {
	return s.st.Tx(ctx, "proposal.copy", func(tx *sqlitedb.Tx) error {
		_, err := s.events.Put(ctx, tx, target, copied, eventstore.Options{Emit: true,
			Origin: eventstore.Origin{ClientID: p.ClientID, ProposalID: p.ID}, Window: s.Window()})
		return err
	})
}

// applied moves an applying proposal to applied.
func (s *Service) applied(ctx context.Context, tx *sqlitedb.Tx, p Proposal, eventID string) error {
	cur, err := s.get(ctx, tx, p.ID)
	if err != nil {
		return err
	}
	if err := s.transition(ctx, tx, cur, Applied, `result_event_id = ?, last_error = ''`, eventID); err != nil {
		return err
	}
	if err := s.history(ctx, tx, p.ID, "applied", System, map[string]any{"event_id": eventID}); err != nil {
		return err
	}
	if err := s.st.Audit.RecordTx(ctx, tx, auditEvent("proposal.applied", cur)); err != nil {
		return err
	}
	return s.emit(ctx, tx, cur, "applied", Applied, "", "", cur.DecidedBy)
}

func (s *Service) store(ctx context.Context, p Proposal, pl *plan, res provider.Result, _ error) error {
	return s.st.Tx(ctx, "proposal.store", func(tx *sqlitedb.Tx) error {
		_, err := s.storeTx(ctx, tx, p, pl, res)
		return err
	})
}

// storeTx writes the provider's objects into the event store, so the change
// shows at once instead of with the next sync, and returns the ID of the
// event the change produced.
func (s *Service) storeTx(ctx context.Context, tx *sqlitedb.Tx, p Proposal, pl *plan, res provider.Result) (string, error) {
	opts := eventstore.Options{Emit: true, Origin: eventstore.Origin{ClientID: p.ClientID, ProposalID: p.ID}, Window: s.Window()}
	for _, ref := range res.Deleted {
		if _, err := s.events.Remove(ctx, tx, pl.cal, ref, opts); err != nil {
			return "", err
		}
	}
	dest := pl.cal
	if p.Operation == OpMove {
		dest = pl.target
	}
	for i, obj := range res.Objects {
		cal := dest
		// A move's later objects (none today) and a split series stay in
		// the source calendar.
		if p.Operation == OpMove && i > 0 {
			cal = pl.cal
		}
		if _, err := s.events.Put(ctx, tx, cal, obj, opts); err != nil {
			return "", err
		}
	}
	if res.UID == "" {
		if pl.rec != nil && p.Operation != OpMove {
			return pl.rec.ID, nil
		}
		return "", nil
	}
	var id string
	err := tx.QueryRowContext(ctx, `SELECT id FROM calendar_events WHERE calendar_id = ? AND uid = ? AND recurrence_id = ?`, dest.ID, res.UID,
		res.RecurrenceID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		err = tx.QueryRowContext(ctx, `SELECT id FROM calendar_events WHERE calendar_id = ? AND uid = ? AND recurrence_id = ''`, dest.ID, res.UID).Scan(&id)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return id, err
}

// finish moves a proposal to a final or failed state.
func (s *Service) finish(ctx context.Context, p Proposal, to Status, msg string, actor *Actor) (Proposal, error) {
	ctx = context.WithoutCancel(ctx)
	a := System
	if actor != nil {
		a = *actor
	}
	err := s.st.Tx(ctx, "proposal."+string(to), func(tx *sqlitedb.Tx) error { return s.finishTx(ctx, tx, p, to, msg, "", a) })
	if err != nil {
		return p, err
	}
	return s.Get(ctx, p.ID)
}

// finishTx is finish in tx. It refuses when the proposal is in another state
// than p. reason, when set, is the audit entry's reason code.
func (s *Service) finishTx(ctx context.Context, tx *sqlitedb.Tx, p Proposal, to Status, msg, reason string, a Actor) error {
	cur, err := s.get(ctx, tx, p.ID)
	if err != nil {
		return err
	}
	if cur.Status != p.Status {
		return apperr.New(apperr.CodeConflict, "proposal #%d is %s, not %s", cur.Number, cur.Status, p.Status)
	}
	if err := s.transition(ctx, tx, cur, to, `last_error = ?`, msg); err != nil {
		return err
	}
	if err := s.history(ctx, tx, p.ID, string(to), a, map[string]any{"reason": msg}); err != nil {
		return err
	}
	ev := auditEvent("proposal."+string(to), cur)
	ev.Reason = reason
	if err := s.st.Audit.RecordTx(ctx, tx, ev); err != nil {
		return err
	}
	errMsg := ""
	if to == Failed {
		errMsg = msg
	}
	return s.emit(ctx, tx, cur, string(to), to, msg, errMsg, cur.DecidedBy)
}

// reconcile finishes proposals left applying: after a crash, a timeout or
// a lost answer. It asks the provider what the state is before trying
// anything again.
func (s *Service) reconcile(ctx context.Context) {
	list, err := s.List(ctx, Filter{Statuses: []Status{Applying, Approved}, Limit: 50})
	if err != nil {
		s.log.Warn("listing unfinished proposals", "error", err)
		return
	}
	for _, p := range list {
		if p.Status == Approved {
			// Approved but never started (a crash between the two).
			if time.Since(p.UpdatedAt) > time.Minute {
				if _, err := s.Execute(ctx, p.ID); err != nil {
					s.log.Warn("applying a proposal", "proposal", p.ID, "error", err)
				}
			}
			continue
		}
		if time.Since(p.UpdatedAt) < 30*time.Second {
			continue // probably still running
		}
		if err := s.reconcileOne(ctx, p); err != nil {
			s.log.Warn("reconciling a proposal", "proposal", p.ID, "error", err)
		}
	}
}

func (s *Service) reconcileOne(ctx context.Context, p Proposal) error {
	again, found, err := s.findOut(ctx, p)
	if err != nil || !again {
		return err
	}
	// Execute locks the calendars itself, and stops what is not to be written.
	return s.retryApply(ctx, p, found)
}

// findOut asks the provider what became of an applying proposal and records
// it. again: the change is not complete, and can safely run again; found then
// says what is there of a move.
func (s *Service) findOut(ctx context.Context, p Proposal) (again bool, found moveCopy, err error) {
	defer s.lock(p)()
	// Re-read under the lock: the call that was writing it may have finished.
	if p, err = s.Get(ctx, p.ID); err != nil || p.Status != Applying {
		return false, copyUnknown, err
	}
	cal, err := s.cat.Calendar(ctx, p.CalendarID)
	if err != nil {
		reason := "the calendar no longer exists"
		if p.Operation == OpMove && p.Target != "" {
			reason += fmt.Sprintf("; check %s for a copy", p.Target)
		}
		_, err = s.finish(ctx, p, Failed, reason, nil)
		return false, copyUnknown, err
	}
	prov, err := s.provider(ctx, cal)
	if err != nil {
		return false, copyUnknown, err
	}
	ctx, cancel := context.WithTimeout(ctx, applyTimeout)
	defer cancel()
	newID := NewID(p.ID)
	switch p.Operation {
	case OpCreate:
		obj, err := prov.Find(ctx, cal.ProviderID, newID)
		if err != nil {
			return false, copyUnknown, err
		}
		if obj != nil {
			return false, copyUnknown, s.resolved(ctx, p, cal, *obj)
		}
		return true, copyUnknown, nil
	case OpMove:
		return s.findMove(ctx, p, cal)
	default:
		// The change was conditional on the ETag: if the stored state no
		// longer matches, the provider has something new, which the next
		// sync brings. Whether it was our change is told by the content.
		pl, err := s.plan(ctx, p.Request, p.Proposed)
		if err == nil && pl.before != nil && calendar.ContentHash(pl.before) == p.baseHash {
			obj, gerr := prov.Get(ctx, cal.ProviderID, pl.object.Ref)
			switch {
			case provider.KindOf(gerr) == provider.KindNotFound && p.Operation == OpDelete && pl.scope == "":
				return false, copyUnknown, s.resolvedDelete(ctx, p, cal, pl.object.Ref)
			case gerr != nil:
				return false, copyUnknown, gerr
			case obj.ETag == pl.object.ETag:
				return true, copyUnknown, nil
			default:
				return false, copyUnknown, s.resolved(ctx, p, cal, *obj)
			}
		}
		_, err = s.finish(ctx, p, Stale, "the outcome could not be confirmed and the event has changed since; check it at the provider", nil)
		return false, copyUnknown, err
	}
}

// findMove is findOut for a move. With the copy made and the original gone, the
// move is complete. With the event in neither calendar there is nothing to
// write: someone deleted it.
func (s *Service) findMove(ctx context.Context, p Proposal, cal catalog.Calendar) (again bool, found moveCopy, err error) {
	target, err := s.cat.Calendar(ctx, p.TargetID)
	if err != nil {
		_, err = s.finish(ctx, p, Failed, fmt.Sprintf("the target calendar no longer exists; check %s for the event", cal.Alias), nil)
		return false, copyUnknown, err
	}
	var ref string
	if err := s.st.Read().QueryRowContext(ctx, `SELECT provider_ref FROM change_executions WHERE proposal_id = ? ORDER BY started_at DESC LIMIT 1`,
		p.ID).Scan(&ref); err != nil {
		return false, copyUnknown, err
	}
	original, copied, err := s.look(ctx, p, cal, target, ref)
	switch {
	case err != nil:
		return false, copyUnknown, err
	case copied == nil && original:
		return true, copyNone, nil
	case copied == nil:
		_, err = s.finish(ctx, p, Stale, inNeither(cal.Alias, target.Alias), nil)
		return false, copyUnknown, err
	case !original:
		return false, copyUnknown, s.moved(ctx, p, cal, target, ref, *copied)
	}
	// Both exist: store the copy and retry the (conditional) delete.
	err = s.storeCopy(ctx, p, target, *copied)
	return err == nil, copyBoth, err
}

// deleted tells whether obj, read from cal, stands for an event that is not
// there: Google keeps a deleted event readable as cancelled.
func (s *Service) deleted(ctx context.Context, cal catalog.Calendar, obj *provider.Object) (bool, error) {
	acc, err := s.cat.Account(ctx, cal.AccountID)
	if err != nil {
		return false, err
	}
	return acc.Provider == provider.Google && len(obj.Events) > 0 && obj.Events[0].Status == calendar.StatusCancelled, nil
}

// resolved stores the object the provider has and marks the proposal
// applied. also stores what else the change did.
func (s *Service) resolved(ctx context.Context, p Proposal, cal catalog.Calendar, obj provider.Object,
	also ...func(*sqlitedb.Tx, eventstore.Options) error) error {
	return s.st.Tx(ctx, "proposal.reconciled", func(tx *sqlitedb.Tx) error {
		opts := eventstore.Options{Emit: true, Origin: eventstore.Origin{ClientID: p.ClientID, ProposalID: p.ID}, Window: s.Window()}
		if _, err := s.events.Put(ctx, tx, cal, obj, opts); err != nil {
			return err
		}
		for _, f := range also {
			if err := f(tx, opts); err != nil {
				return err
			}
		}
		eventID := p.EventID
		if len(obj.Events) > 0 {
			_ = tx.QueryRowContext(ctx, `SELECT id FROM calendar_events WHERE calendar_id = ? AND uid = ? AND recurrence_id = ''`, cal.ID,
				obj.Events[0].UID).Scan(&eventID)
		}
		if _, err := tx.ExecContext(ctx, `UPDATE change_executions SET state = 'succeeded', finished_at = ? WHERE proposal_id = ? AND state IN ('uncertain', 'running')`,
			tx.NowMillis(), p.ID); err != nil {
			return err
		}
		return s.applied(ctx, tx, p, eventID)
	})
}

func (s *Service) resolvedDelete(ctx context.Context, p Proposal, cal catalog.Calendar, ref string) error {
	return s.st.Tx(ctx, "proposal.reconciled", func(tx *sqlitedb.Tx) error {
		opts := eventstore.Options{Emit: true, Origin: eventstore.Origin{ClientID: p.ClientID, ProposalID: p.ID}, Window: s.Window()}
		if _, err := s.events.Remove(ctx, tx, cal, ref, opts); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE change_executions SET state = 'succeeded', finished_at = ? WHERE proposal_id = ? AND state IN ('uncertain', 'running')`,
			tx.NowMillis(), p.ID); err != nil {
			return err
		}
		return s.applied(ctx, tx, p, p.EventID)
	})
}

// retryApply puts an applying proposal back to approved and runs it again.
func (s *Service) retryApply(ctx context.Context, p Proposal, found moveCopy) error {
	why := "the provider has no trace of the change"
	if p.Operation == OpMove {
		why = "the target calendar has no copy"
		if found == copyBoth {
			why = "the copy is made and the original is still there"
		}
	}
	err := s.st.Tx(ctx, "proposal.retry", func(tx *sqlitedb.Tx) error {
		cur, err := s.get(ctx, tx, p.ID)
		if err != nil {
			return err
		}
		if cur.Status != Applying {
			return apperr.New(apperr.CodeConflict, "proposal #%d is %s, not applying", cur.Number, cur.Status)
		}
		if _, err := tx.ExecContext(ctx, `UPDATE change_executions SET state = 'failed', error = 'not applied; retried', finished_at = ?
			WHERE proposal_id = ? AND state IN ('uncertain', 'running')`, tx.NowMillis(), p.ID); err != nil {
			return err
		}
		if err := s.transition(ctx, tx, cur, Approved, ""); err != nil {
			return err
		}
		return s.history(ctx, tx, p.ID, "retrying", System, map[string]any{"reason": why})
	})
	if err != nil {
		return err
	}
	_, err = s.execute(ctx, p.ID, found)
	return err
}

// Run applies approved proposals left behind, reconciles uncertain ones,
// expires undecided ones and marks pending ones stale when their event
// changes. It returns when ctx ends.
func (s *Service) Run(ctx context.Context) error {
	t := time.NewTicker(30 * time.Second)
	defer t.Stop()
	for {
		s.reconcile(ctx)
		s.expire(ctx)
		s.checkStale(ctx)
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
		case <-s.wake:
		}
	}
}
