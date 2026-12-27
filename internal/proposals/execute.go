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
	ctx = store.OwnWork(ctx)
	p, err := s.Get(ctx, id)
	if err != nil {
		return p, err
	}
	if p.Status != Approved {
		return p, apperr.New(apperr.CodeConflict, "proposal #%d is %s, not approved", p.Number, p.Status)
	}
	cal, err := s.cat.Calendar(ctx, p.CalendarID)
	if err != nil {
		return p, err
	}
	// A move holds both calendars, always locked in the same order so two
	// opposite moves cannot wait on each other.
	locks := []string{cal.ID}
	if p.Operation == OpMove && p.TargetID != cal.ID {
		locks = append(locks, p.TargetID)
		slices.Sort(locks)
	}
	for _, id := range locks {
		unlock := s.events.Lock(id)
		defer unlock()
	}
	// Re-read under the lock: the syncer may have changed the event.
	if p, err = s.Get(ctx, id); err != nil || p.Status != Approved {
		return p, err
	}
	pl, err := s.plan(ctx, p.Request, p.Proposed)
	if err != nil {
		if apperr.CodeOf(err) == apperr.CodeNotFound {
			return s.finish(ctx, p, Stale, "the event no longer exists", nil)
		}
		return s.finish(ctx, p, Failed, err.Error(), nil)
	}
	if pl.before != nil && calendar.ContentHash(pl.before) != p.baseHash {
		return s.finish(ctx, p, Stale, "the event changed after the proposal was made", nil)
	}
	if !pl.cal.Writable() || p.Operation == OpMove && !pl.target.Writable() {
		return s.finish(ctx, p, Failed, "Chronicle cannot write to this calendar", nil)
	}
	execID, err := s.begin(ctx, p, pl)
	if err != nil {
		return p, err
	}
	if p, err = s.Get(ctx, id); err != nil || p.Status != Applying {
		return p, err // stopped
	}
	res, err := s.call(ctx, p, pl)
	return s.complete(ctx, p, pl, execID, res, err)
}

// begin marks the proposal applying and writes the execution row before the
// provider is called, so a crash leaves a trace to reconcile. A change that is
// to be stopped becomes withdrawn instead.
func (s *Service) begin(ctx context.Context, p Proposal, pl *plan) (string, error) {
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
		if ended, err := s.stopped(ctx, tx, p, pl); err != nil {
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
// the policy approved it, and it would not do so for this client. nil: it is
// written.
func (s *Service) stopped(ctx context.Context, tx *sqlitedb.Tx, p Proposal, pl *plan) (*clients.Ended, error) {
	if p.ClientID == "" || p.DecidedBy != policyApproval {
		return nil, nil
	}
	ended, err := s.clients.EndedTx(ctx, tx, p.ClientID, p.tokenID)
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
	kept := "nothing changed"
	if p.Operation == OpMove {
		var copied bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM calendar_events WHERE calendar_id = ? AND origin ->> 'proposal_id' = ?)`,
			pl.target.ID, p.ID).Scan(&copied); err != nil {
			return nil, err
		}
		if copied {
			kept = fmt.Sprintf("the event is in both calendars: the original stays in %s, and the extra copy in %s can be deleted", pl.cal.Alias, pl.target.Alias)
		}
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
		return created, fmt.Errorf("the event was copied to %s, but the original could not be deleted: %w", pl.target.Alias, err)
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
		// A move whose copy succeeded keeps the copy.
		if len(res.Objects) > 0 {
			if err := s.store(ctx, p, pl, res, nil); err != nil {
				s.log.Warn("storing the result of a failed change", "proposal", p.ID, "error", err)
			}
		}
		err := s.st.Tx(ctx, "proposal.execution", func(tx *sqlitedb.Tx) error {
			_, err := tx.ExecContext(ctx, `UPDATE change_executions SET state = ?, error = ?, finished_at = ? WHERE id = ?`, state, msg,
				tx.NowMillis(), execID)
			return err
		})
		if err != nil {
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
	again, err := s.findOut(ctx, p)
	if err != nil || !again {
		return err
	}
	// Execute locks the calendars itself, and stops what is not to be written.
	return s.retryApply(ctx, p)
}

// findOut asks the provider what became of an applying proposal and records
// it. again: nothing did, and the change can safely run again.
func (s *Service) findOut(ctx context.Context, p Proposal) (again bool, err error) {
	cal, err := s.cat.Calendar(ctx, p.CalendarID)
	if err != nil {
		_, err = s.finish(ctx, p, Failed, "the calendar no longer exists", nil)
		return false, err
	}
	unlock := s.events.Lock(cal.ID)
	defer unlock()
	prov, err := s.provider(ctx, cal)
	if err != nil {
		return false, err
	}
	ctx, cancel := context.WithTimeout(ctx, applyTimeout)
	defer cancel()
	newID := NewID(p.ID)
	switch p.Operation {
	case OpCreate:
		obj, err := prov.Find(ctx, cal.ProviderID, newID)
		if err != nil {
			return false, err
		}
		if obj != nil {
			return false, s.resolved(ctx, p, cal, *obj)
		}
	case OpMove:
		target, err := s.cat.Calendar(ctx, p.TargetID)
		if err != nil {
			_, err = s.finish(ctx, p, Failed, "the target calendar no longer exists", nil)
			return false, err
		}
		dst := prov
		if target.AccountID != cal.AccountID {
			if dst, err = s.provider(ctx, target); err != nil {
				return false, err
			}
		}
		if obj, err := dst.Find(ctx, target.ProviderID, newID); err != nil {
			return false, err
		} else if obj != nil {
			// The copy exists: store it and retry the (conditional) delete.
			if err := s.st.Tx(ctx, "proposal.reconcile", func(tx *sqlitedb.Tx) error {
				_, err := s.events.Put(ctx, tx, target, *obj, eventstore.Options{Emit: true, Origin: eventstore.Origin{ClientID: p.ClientID, ProposalID: p.ID}, Window: s.Window()})
				return err
			}); err != nil {
				return false, err
			}
		}
	default:
		// The change was conditional on the ETag: if the stored state no
		// longer matches, the provider has something new, which the next
		// sync brings. Whether it was our change is told by the content.
		pl, err := s.plan(ctx, p.Request, p.Proposed)
		if err == nil && pl.before != nil && calendar.ContentHash(pl.before) == p.baseHash {
			obj, gerr := prov.Get(ctx, cal.ProviderID, pl.object.Ref)
			switch {
			case provider.KindOf(gerr) == provider.KindNotFound && p.Operation == OpDelete && pl.scope == "":
				return false, s.resolvedDelete(ctx, p, cal, pl.object.Ref)
			case gerr != nil:
				return false, gerr
			case obj.ETag == pl.object.ETag:
				return true, nil
			default:
				return false, s.resolved(ctx, p, cal, *obj)
			}
		}
		_, err = s.finish(ctx, p, Stale, "the outcome could not be confirmed and the event has changed since; check it at the provider", nil)
		return false, err
	}
	return true, nil
}

// resolved stores the object the provider has and marks the proposal
// applied.
func (s *Service) resolved(ctx context.Context, p Proposal, cal catalog.Calendar, obj provider.Object) error {
	return s.st.Tx(ctx, "proposal.reconciled", func(tx *sqlitedb.Tx) error {
		opts := eventstore.Options{Emit: true, Origin: eventstore.Origin{ClientID: p.ClientID, ProposalID: p.ID}, Window: s.Window()}
		if _, err := s.events.Put(ctx, tx, cal, obj, opts); err != nil {
			return err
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
func (s *Service) retryApply(ctx context.Context, p Proposal) error {
	err := s.st.Tx(ctx, "proposal.retry", func(tx *sqlitedb.Tx) error {
		cur, err := s.get(ctx, tx, p.ID)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE change_executions SET state = 'failed', error = 'not applied; retried', finished_at = ?
			WHERE proposal_id = ? AND state IN ('uncertain', 'running')`, tx.NowMillis(), p.ID); err != nil {
			return err
		}
		if err := s.transition(ctx, tx, cur, Approved, ""); err != nil {
			return err
		}
		return s.history(ctx, tx, p.ID, "retrying", System, map[string]any{"reason": "the provider has no trace of the change"})
	})
	if err != nil {
		return err
	}
	_, err = s.Execute(ctx, p.ID)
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
