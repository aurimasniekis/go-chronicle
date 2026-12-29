package proposals

import (
	"context"

	"github.com/aurimasniekis/go-x/apperr"
	"github.com/aurimasniekis/go-x/audit"
	"github.com/aurimasniekis/go-x/sqlitedb"

	"github.com/aurimasniekis/go-chronicle/internal/calendar"
	"github.com/aurimasniekis/go-chronicle/internal/settings"
	"github.com/aurimasniekis/go-chronicle/internal/store"
)

func auditEvent(action string, p Proposal) audit.Event {
	return audit.Event{Action: action, Target: audit.Target{Kind: "proposal", ID: p.ID, Name: describe(p)},
		Details: map[string]any{"number": p.Number, "operation": p.Operation, "calendar": p.Calendar, "client": p.Requester.Name}}
}

// Reviewer is the person deciding.
type Reviewer struct {
	UserID, Name string
}

func (r Reviewer) actor() Actor { return Actor{Kind: "user", ID: r.UserID, Name: r.Name} }

// pendingFor reads a proposal that can still be decided, at the version the
// reviewer saw when one is given.
func (s *Service) pendingFor(ctx context.Context, ref string, version int64) (Proposal, error) {
	p, err := s.Get(ctx, ref)
	if err != nil {
		return p, err
	}
	if version > 0 && p.Version != version {
		return p, apperr.New(apperr.CodePrecondition, "proposal #%d changed since you loaded it", p.Number)
	}
	if p.Status != Pending {
		return p, apperr.New(apperr.CodeConflict, "proposal #%d is %s and can no longer be decided", p.Number, p.Status)
	}
	return p, nil
}

// Approve approves a pending proposal and applies it. version, when not
// zero, must be the version the reviewer saw.
func (s *Service) Approve(ctx context.Context, ref string, version int64, r Reviewer, note string) (Proposal, error) {
	p, err := s.pendingFor(ctx, ref, version)
	if err != nil {
		return p, err
	}
	if err := s.decide(ctx, p, r, note, nil); err != nil {
		return p, err
	}
	return s.Execute(ctx, p.ID)
}

// decide records the approval (with the reviewer's edit, if any).
func (s *Service) decide(ctx context.Context, p Proposal, r Reviewer, note string, edited *calendar.Event) error {
	by := "user:" + r.Name
	return s.st.Tx(ctx, "proposal.approve", func(tx *sqlitedb.Tx) error {
		set := `decided_by = ?, decided_at = ?, decision_reason = ?, expires_at = 0`
		args := []any{by, tx.NowMillis(), note}
		if edited != nil {
			// Keep what the client asked for beside the edit.
			if err := s.storeEdit(ctx, tx, p, edited); err != nil {
				return err
			}
			if p, _ = s.get(ctx, tx, p.ID); p.Status != Pending {
				return apperr.New(apperr.CodeConflict, "proposal #%d is no longer pending", p.Number)
			}
		}
		if p.Operation == OpMove {
			// As in begin, for one that fails before it is written.
			set += `, send_updates = 'none'`
		}
		if err := s.transition(ctx, tx, p, Approved, set, args...); err != nil {
			return err
		}
		if err := s.history(ctx, tx, p.ID, "approved", r.actor(), map[string]any{"note": note, "edited": edited != nil}); err != nil {
			return err
		}
		if err := s.st.Audit.RecordTx(ctx, tx, auditEvent("proposal.approve", p)); err != nil {
			return err
		}
		p.Edited = p.Edited || edited != nil
		return s.emit(ctx, tx, p, "approved", Approved, note, "", by)
	})
}

// storeEdit replaces the proposed event with a reviewer's version.
func (s *Service) storeEdit(ctx context.Context, tx *sqlitedb.Tx, p Proposal, edited *calendar.Event) error {
	pl, err := s.plan(ctx, p.Request, edited)
	if err != nil {
		return err
	}
	if err := validateEvent(pl.after, pl.shown, pl.before); err != nil {
		return err
	}
	if err := s.keepsOccurrences(ctx, p.Operation, pl); err != nil {
		return err
	}
	conflicts, err := s.conflicts(ctx, pl)
	if err != nil {
		return err
	}
	client := p.ClientProposed
	if client == nil {
		client = p.Proposed
	}
	// The changes are those to the event as the proposal holds it, as at submit.
	changes := calendar.Diff(p.Original, pl.after)
	private, err := s.private(ctx, pl)
	if err != nil {
		return err
	}
	proposed, _ := marshal(stored{Event: pl.after, Client: client, Private: p.Private || private, Unveils: new(p.unveils || pl.unveils())})
	ok, err := store.Changed(ctx, tx, `UPDATE proposals SET proposed = ?, changes = ?, conflicts = ?, title = ?, start_at = ?, end_at = ?, edited = 1,
		updated_at = ?, version = version + 1 WHERE id = ? AND version = ?`, proposed, mustJSON(changes), mustJSON(conflicts), pl.after.Title,
		pl.start.UnixMilli(), pl.end.UnixMilli(), tx.NowMillis(), p.ID, p.Version)
	if err != nil {
		return err
	}
	if !ok {
		return apperr.New(apperr.CodeConflict, "proposal #%d changed meanwhile; reload it", p.Number)
	}
	return s.history(ctx, tx, p.ID, "edited", System, map[string]any{"fields": calendar.FieldNames(calendar.Diff(client, pl.after))})
}

// EditAndApprove approves a pending update or create with the reviewer's
// changes. Only the event's content can change, not what is changed.
func (s *Service) EditAndApprove(ctx context.Context, ref string, version int64, r Reviewer, patch Patch, note string) (Proposal, error) {
	p, err := s.pendingFor(ctx, ref, version)
	if err != nil {
		return p, err
	}
	if p.Operation != OpCreate && p.Operation != OpUpdate {
		return p, apperr.New(apperr.CodeInvalid, "only creates and updates can be edited")
	}
	if patch.Empty() {
		return s.Approve(ctx, ref, version, r, note)
	}
	cal, err := s.cat.Calendar(ctx, p.CalendarID)
	if err != nil {
		return p, err
	}
	edited, err := patch.apply(p.Proposed, s.loc(cal))
	if err != nil {
		return p, apperr.New(apperr.CodeInvalid, "%v", err)
	}
	if err := s.decide(ctx, p, r, note, edited); err != nil {
		return p, err
	}
	return s.Execute(ctx, p.ID)
}

// Reject rejects a pending proposal.
func (s *Service) Reject(ctx context.Context, ref string, version int64, r Reviewer, reason string) (Proposal, error) {
	p, err := s.pendingFor(ctx, ref, version)
	if err != nil {
		return p, err
	}
	err = s.st.Tx(ctx, "proposal.reject", func(tx *sqlitedb.Tx) error {
		by := "user:" + r.Name
		if err := s.transition(ctx, tx, p, Rejected, `decided_by = ?, decided_at = ?, decision_reason = ?`, by, tx.NowMillis(), reason); err != nil {
			return err
		}
		if err := s.history(ctx, tx, p.ID, "rejected", r.actor(), map[string]any{"reason": reason}); err != nil {
			return err
		}
		if err := s.st.Audit.RecordTx(ctx, tx, auditEvent("proposal.reject", p)); err != nil {
			return err
		}
		return s.emit(ctx, tx, p, "rejected", Rejected, reason, "", by)
	})
	if err != nil {
		return p, err
	}
	return s.Get(ctx, p.ID)
}

// Withdraw withdraws a pending proposal of a client; only the client that
// made it may.
func (s *Service) Withdraw(ctx context.Context, ref, clientID string) (Proposal, error) {
	p, err := s.Get(ctx, ref)
	if err != nil || p.ClientID != clientID {
		return Proposal{}, ErrNotFound
	}
	if p.Status != Pending {
		return p, apperr.New(apperr.CodeConflict, "proposal #%d is %s and can no longer be withdrawn", p.Number, p.Status)
	}
	return s.finish(ctx, p, Withdrawn, "withdrawn by the client", &p.Requester)
}

// WithdrawWaiting takes back an approved change that waits, for a person.
// version is as for Approve. A change that was never attempted is not written.
// One with an earlier attempt, which may have reached the calendar, ends as
// failed with what may be there, so that a person can still retry it.
func (s *Service) WithdrawWaiting(ctx context.Context, ref string, version int64, r Reviewer) (Proposal, error) {
	p, err := s.Get(ctx, ref)
	if err != nil {
		return p, err
	}
	// No execution starts while the calendars are held.
	defer s.lock(p)()
	if p, err = s.Get(ctx, p.ID); err != nil {
		return p, err
	}
	if version > 0 && p.Version != version {
		return p, apperr.New(apperr.CodePrecondition, "proposal #%d changed since you loaded it", p.Number)
	}
	if !p.Waiting {
		return p, apperr.New(apperr.CodeConflict, "proposal #%d is %s and not waiting, so it can no longer be withdrawn", p.Number, p.Status)
	}
	kept, err := s.mayBeLeft(ctx, s.st.Read(), p, held{})
	if err != nil {
		return p, err
	}
	reason, to := "withdrawn by "+r.Name+" while it waited", Withdrawn
	if kept == "" {
		reason += "; not written"
	} else {
		reason, to = reason+"; "+kept, Failed
	}
	actor := r.actor()
	return s.finish(ctx, p, to, reason, &actor)
}

// Retry applies a failed proposal again, if its event has not changed. A change
// the policy approved is approved by the reviewer then. version is that of the
// proposal the caller was checked against.
func (s *Service) Retry(ctx context.Context, ref string, version int64, r Reviewer) (Proposal, error) {
	p, err := s.Get(ctx, ref)
	if err != nil {
		return p, err
	}
	if p.Version != version {
		return p, apperr.New(apperr.CodeConflict, "proposal #%d changed meanwhile; reload it", p.Number)
	}
	if p.Status != Failed {
		return p, apperr.New(apperr.CodeConflict, "only failed proposals can be retried; #%d is %s", p.Number, p.Status)
	}
	err = s.st.Tx(ctx, "proposal.retry", func(tx *sqlitedb.Tx) error {
		set, args := "", []any(nil)
		if p.DecidedBy == policyApproval {
			set, args = `decided_by = ?, decided_at = ?, decision_reason = ?`, []any{"user:" + r.Name, tx.NowMillis(), "retried by a person"}
		}
		if err := s.transition(ctx, tx, p, Approved, set, args...); err != nil {
			return err
		}
		if err := s.history(ctx, tx, p.ID, "retried", r.actor(), nil); err != nil {
			return err
		}
		return s.st.Audit.RecordTx(ctx, tx, auditEvent("proposal.retry", p))
	})
	if err != nil {
		return p, err
	}
	return s.Execute(ctx, p.ID)
}

// expire ends pending proposals that waited too long, or whose event has
// started when the settings say so.
func (s *Service) expire(ctx context.Context) {
	cfg, err := settings.Get[settings.Approvals](ctx, s.st.Read())
	if err != nil {
		return
	}
	list, err := s.List(ctx, Filter{Statuses: []Status{Pending}, Limit: 500})
	if err != nil {
		return
	}
	now := s.Now()
	for _, p := range list {
		reason := ""
		switch {
		case !p.ExpiresAt.IsZero() && now.After(p.ExpiresAt):
			reason = "not decided in time"
		case cfg.ExpirePast && !p.StartAt.IsZero() && now.After(p.StartAt):
			reason = "the event has already started"
		default:
			continue
		}
		if _, err := s.finish(ctx, p, Expired, reason, nil); err != nil {
			s.log.Warn("expiring a proposal", "proposal", p.ID, "error", err)
		}
	}
}

// checkStale marks pending proposals stale when their event changed or
// disappeared, so nobody approves a change made against an old version.
func (s *Service) checkStale(ctx context.Context) {
	list, err := s.List(ctx, Filter{Statuses: []Status{Pending}, Limit: 500})
	if err != nil {
		return
	}
	for _, p := range list {
		if p.Operation == OpCreate || p.baseHash == "" {
			continue
		}
		pl, err := s.plan(ctx, p.Request, p.Proposed)
		reason, outdated := "", ""
		if err == nil {
			outdated = s.outdated(ctx, p, pl)
		}
		switch {
		case apperr.CodeOf(err) == apperr.CodeNotFound:
			reason = "the event no longer exists"
		case err != nil:
			continue
		case calendar.ContentHash(pl.before) != p.baseHash:
			reason = "the event changed after the proposal was made"
		case outdated != "":
			reason = outdated
		default:
			continue
		}
		if _, err := s.finish(ctx, p, Stale, reason, nil); err != nil {
			s.log.Warn("marking a proposal stale", "proposal", p.ID, "error", err)
		}
	}
}
