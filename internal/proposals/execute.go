package proposals

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/aurimasniekis/go-x/apperr"
	"github.com/aurimasniekis/go-x/sqlitedb"
	"github.com/aurimasniekis/go-x/ulid"

	"github.com/aurimasniekis/go-chronicle/internal/agenda"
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

// giveUp is how long the reconciler asks what became of a change when the
// providers cannot tell. After it the change ends as failed.
const giveUp = time.Hour

// Execute applies an approved proposal and returns it in its new state:
// applied, stale, failed, or applying when the provider's answer was lost
// (then the reconciler finishes it). The stored approval is what allows it, so
// it is the server's own work, whoever approved. An approval by the policy
// alone is checked again and may end withdrawn; see stopped.
//
// While another change of the same event is applying, it stays approved and
// waits; see wait.
func (s *Service) Execute(ctx context.Context, id string) (Proposal, error) {
	ctx = store.OwnWork(ctx)
	p, err := s.Get(ctx, id)
	if err != nil {
		return p, err
	}
	if p.Status != Approved {
		return p, apperr.New(apperr.CodeConflict, "proposal #%d is %s, not approved", p.Number, p.Status)
	}
	defer s.lock(p)()
	return s.executeLocked(ctx, id, held{})
}

// presence is what is known of an event at a provider.
type presence int

const (
	// unknown: not asked, or the provider cannot tell.
	unknown presence = iota
	there
	// gone is known only with proof: see provider.Provider.Locate.
	gone
)

// held is what the providers were last seen to hold of a change with two steps.
// Of a move, that is the original in the source calendar and the copy in the
// target calendar; of a split, the old series and its new part. The zero value
// knows nothing, so an earlier attempt may have made a step.
type held struct {
	original, copied presence
	// copy is the copy when it is there.
	copy *provider.Object
	// series is the old series of a split when it is there. ended: it has
	// nothing from the split on. marked: the first step was made, as the series
	// itself says. asLeft: it ends where the first step ends it. untouched: all of
	// it is as the first step leaves it.
	series                           *provider.Object
	ended, marked, asLeft, untouched bool
	// err tells why one of them is unknown.
	err error
}

func (h held) known() bool { return h.original != unknown && h.copied != unknown }

// moved: the move is complete.
func (h held) moved() bool { return h.original == gone && h.copied == there }

// executeLocked is Execute with the calendars locked. found is what the providers
// were just seen to hold of the change.
func (s *Service) executeLocked(ctx context.Context, id string, found held) (Proposal, error) {
	// From here on the change ends by what is found, not because the caller left or
	// Chronicle stops. Before, it stays approved.
	if err := ctx.Err(); err != nil {
		return Proposal{}, err
	}
	ctx = context.WithoutCancel(ctx)
	// Read under the lock: the syncer may have changed the event.
	p, err := s.Get(ctx, id)
	if err != nil || p.Status != Approved {
		return p, err
	}
	if first, err := s.unfinished(ctx, p); err != nil {
		return p, err
	} else if first != nil {
		return s.wait(ctx, p, *first)
	}
	cal, err := s.cat.Calendar(ctx, p.CalendarID)
	if err != nil {
		return p, err
	}
	pl, ended, err := s.goOn(ctx, &p, cal, &found)
	if err != nil || ended {
		return p, err
	}
	if pl == nil {
		pl, err = s.plan(ctx, p.Request, p.Proposed)
	}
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
	if reason := s.outdated(ctx, p, pl); reason != "" {
		return s.abandon(ctx, p, Stale, reason, found)
	}
	if err := s.keepsOccurrences(ctx, p.Operation, pl); err != nil {
		if apperr.CodeOf(err) != apperr.CodeInvalid {
			return p, err
		}
		return s.abandon(ctx, p, Failed, err.Error(), found)
	}
	if dividesByResponse(p.Operation, pl) {
		// Stored before such a response was refused.
		return s.abandon(ctx, p, Failed, errRespondFuture.Message, found)
	}
	if splits(p.Operation, pl.scope) && pl.split == nil {
		if pl.split, err = newSplit(pl.before, pl.after, pl.recurrenceID, s.loc(pl.cal)); err != nil {
			return s.abandon(ctx, p, Failed, err.Error(), found)
		}
	}
	if !pl.cal.Writable() || p.Operation == OpMove && !pl.target.Writable() {
		return s.abandon(ctx, p, Failed, "Chronicle cannot write to this calendar", found)
	}
	if ended, err := s.readOccurrence(ctx, &p, pl); err != nil || ended {
		return p, err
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

// goOn finds out what an earlier attempt to change an event has made of it, and
// ends the proposal when that is all there is to do. pl is set when an attempt
// ended the old series of a split and only its new part is to be written. Otherwise
// the change is written from the start, conditionally on the event's ETag.
func (s *Service) goOn(ctx context.Context, p *Proposal, cal catalog.Calendar, found *held) (pl *plan, ended bool, err error) {
	at, err := s.lastAttempt(ctx, p.ID)
	if err != nil || at == nil {
		return nil, false, err
	}
	end := func(status Status, msg string) (*plan, bool, error) {
		*p, err = s.finish(ctx, *p, status, msg, nil)
		return nil, true, err
	}
	if changesInPlace(p.Operation, at.scope) {
		_, obj, made, _ := s.lookChange(ctx, *p, cal, at)
		if !made {
			return nil, false, nil
		}
		if err := s.changeMade(ctx, *p, cal, at.ref, obj); err != nil {
			return nil, false, err
		}
		*p, err = s.Get(ctx, p.ID)
		return nil, true, err
	}
	if !splits(p.Operation, at.scope) {
		return nil, false, nil
	}
	if !found.known() {
		*found = s.lookSplit(ctx, *p, cal, at)
		s.keepEnded(ctx, *p, cal, *found)
	}
	switch lost := lostSplit(*p, *found); {
	case !found.known():
		return end(Failed, fmt.Sprintf("the outcome of the last attempt could not be confirmed: %v; %s", found.err, mayBeHalfSplit(*p)))
	case found.divided():
		if err := s.splitMade(ctx, *p, cal, at.ref, *found); err != nil {
			return nil, false, err
		}
		*p, err = s.Get(ctx, p.ID)
		return nil, true, err
	case lost != "":
		return end(Stale, lost)
	case found.half():
		if pl, err = s.resume(ctx, *p, cal, at, *found); err != nil {
			return end(Failed, err.Error()+"; "+halfSplit(*p))
		}
	}
	return pl, false, nil
}

// abandon ends a change that is not going to be written, saying what an earlier
// attempt with two steps left behind. A create that an earlier attempt made is
// applied instead.
func (s *Service) abandon(ctx context.Context, p Proposal, to Status, reason string, found held) (Proposal, error) {
	if p.Operation == OpCreate {
		return s.abandonCreate(ctx, p, to, reason)
	}
	left, err := s.left(ctx, s.st.Read(), p, found)
	if err != nil {
		return p, err
	}
	if left != "" {
		reason += "; " + left
	}
	return s.finish(ctx, p, to, reason, nil)
}

// abandonCreate is abandon for a create.
func (s *Service) abandonCreate(ctx context.Context, p Proposal, to Status, reason string) (Proposal, error) {
	tried, err := attempted(ctx, s.st.Read(), p, "")
	if err != nil {
		return p, err
	}
	if tried {
		cal, err := s.cat.Calendar(ctx, p.CalendarID)
		if err != nil {
			return p, err
		}
		switch at, obj, _ := s.lookCreate(ctx, p, cal); at {
		case there:
			// Only an applying proposal becomes applied.
			err := s.st.Tx(ctx, "proposal.applying", func(tx *sqlitedb.Tx) error { return s.transition(ctx, tx, p, Applying, "") })
			if err != nil {
				return p, err
			}
			if p, err = s.Get(ctx, p.ID); err != nil {
				return p, err
			}
			if err := s.resolved(ctx, p, cal, *obj); err != nil {
				return p, err
			}
			return s.Get(ctx, p.ID)
		case unknown:
			if may := "the event may be in " + cal.Alias; !strings.Contains(reason, may) {
				reason += "; " + may
			}
		}
	}
	return s.finish(ctx, p, to, reason, nil)
}

// mayBeLeft tells what is known after earlier attempts of a change that is ended
// without another one: the warning that the last of them ended with, and what
// may be there. "" when none was made.
func (s *Service) mayBeLeft(ctx context.Context, q querier, p Proposal, found held) (string, error) {
	if tried, err := attempted(ctx, q, p, ""); err != nil || !tried {
		return "", err
	}
	warned, err := lastWarning(ctx, q, p)
	if err != nil {
		return "", err
	}
	there, err := s.left(ctx, q, p, found)
	if err != nil {
		return "", err
	}
	switch {
	case there != "":
	case splits(p.Operation, p.Scope):
		there = mayBeHalfSplit(p)
	case p.Operation == OpMove:
		there = mayBeInBoth(p.Calendar, p.Target)
	case p.Operation == OpCreate:
		there = "the event may be in " + p.Calendar
	default:
		there = "the change may have been made: check the event in " + p.Calendar
	}
	if warned == "" {
		return there, nil
	}
	kept := "an earlier attempt: " + warned
	// A split that the warning already speaks of is not told of twice.
	check := "check the event in " + p.Calendar
	if strings.Contains(warned, there) || strings.HasSuffix(there, check) && strings.Contains(warned, check) || splits(p.Operation, p.Scope) && (strings.Contains(warned, halfSplit(p)) || strings.Contains(warned, mayBeHalfSplit(p))) {
		return kept, nil
	}
	return kept + "; " + there, nil
}

// lastWarning is the reason that the last attempt of p ended as failed with, ""
// when it has not. What was recorded after that ending, such as a withdrawal of
// a retry, is not the attempt's.
func lastWarning(ctx context.Context, q querier, p Proposal) (string, error) {
	var warned string
	err := q.QueryRowContext(ctx, `SELECT COALESCE(json_extract(details, '$.reason'), '') FROM proposal_history
		WHERE proposal_id = ? AND action = 'failed'
		AND id > (SELECT MAX(id) FROM proposal_history WHERE proposal_id = ? AND action = 'applying')
		ORDER BY id LIMIT 1`, p.ID, p.ID).Scan(&warned)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return strings.TrimSuffix(warned, "; "+retryMakesPart), err
}

// querier is the store's reader or a transaction.
type querier interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

// left tells what an earlier attempt with two steps has left: the old series of a
// split without its new part, or where the event of an unfinished move is, when an
// attempt has or may have made the copy; else "".
func (s *Service) left(ctx context.Context, q querier, p Proposal, found held) (string, error) {
	if found.half() {
		return halfSplit(p), nil
	}
	if !found.known() && splits(p.Operation, p.Scope) {
		if tried, err := attempted(ctx, q, p, ""); err != nil || !tried {
			return "", err
		}
		return mayBeHalfSplit(p), nil
	}
	if p.Operation != OpMove || found.copied == gone {
		return "", nil
	}
	if found.original == there && found.copied == there {
		return inBoth(p.Calendar, p.Target), nil
	}
	if tried, err := attempted(ctx, q, p, ""); err != nil || !tried {
		return "", err
	}
	return mayBeInBoth(p.Calendar, p.Target), nil
}

// attempted tells whether an attempt other than the execution except has been
// made to write p.
func attempted(ctx context.Context, q querier, p Proposal, except string) (tried bool, err error) {
	err = q.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM change_executions WHERE proposal_id = ? AND id <> ?)`, p.ID, except).Scan(&tried)
	return tried, err
}

// inBoth, mayBeInBoth and inNeither say where the event of a move is. Only what
// the providers were seen to hold suggests deleting anything, and only after
// another look: a delete whose answer was lost can still finish.
func inBoth(from, to string) string {
	return fmt.Sprintf("the event is in both calendars: the original in %s and an extra copy in %s; before you delete the copy, check that the original is still there", from, to)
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

// readOccurrence makes the occurrence the target of a change of one, where the
// provider keeps it as an object of its own. The change is then conditional on
// the occurrence's ETag: the one an earlier attempt was conditional on, else the
// one stored, else the one just read. Without one of the first two, what was read
// has to be what the change was planned from. ended: the change is not written
// now, as the proposal is finished or waits until the occurrence can be read.
func (s *Service) readOccurrence(ctx context.Context, p *Proposal, pl *plan) (ended bool, err error) {
	if pl.scope != calendar.ScopeThisOccurrence || !changesInPlace(p.Operation, pl.scope) {
		return false, nil
	}
	end := func(status Status, msg string) (bool, error) {
		*p, err = s.finish(ctx, *p, status, msg, nil)
		return true, err
	}
	// unread: the occurrence cannot be read for now.
	unread := func(cause error) (bool, error) {
		late := "the occurrence could not be read: " + cause.Error()
		s.log.Warn("reading an occurrence", "proposal", p.ID, "error", cause)
		*p, err = s.waitFor(ctx, *p, "the occurrence can be read in "+pl.cal.Alias, late)
		return true, err
	}
	asked, cancel := context.WithTimeout(ctx, applyTimeout)
	defer cancel()
	prov, err := s.provider(asked, pl.cal)
	if err != nil {
		return unread(err)
	}
	ref := prov.OccurrenceRef(pl.object.Ref, pl.recurrenceID)
	if ref == "" {
		return false, nil
	}
	obj, err := prov.Get(asked, pl.cal.ProviderID, ref)
	if provider.KindOf(err) == provider.KindNotFound {
		// Also the answer for a calendar that cannot be read.
		if _, lerr := prov.Locate(asked, pl.cal.ProviderID, ref); lerr != nil {
			return unread(lerr)
		}
		return end(Stale, "the event changed at the provider: "+err.Error())
	}
	if err != nil {
		return unread(err)
	}
	cancelled := obj.Events[0].Status == calendar.StatusCancelled
	if p.Operation != OpDelete && cancelled {
		return end(Stale, "the occurrence is no longer in "+pl.cal.Alias)
	}
	var tried, stored string
	err = s.st.Read().QueryRowContext(ctx, `SELECT
		COALESCE((SELECT request ->> '$.occurrence_etag' FROM change_executions WHERE proposal_id = ? AND request ->> '$.occurrence_etag' IS NOT NULL
			ORDER BY started_at DESC, rowid DESC LIMIT 1), ''),
		COALESCE((SELECT etag FROM calendar_objects WHERE calendar_id = ? AND provider_ref = ?), '')`, p.ID, pl.cal.ID, ref).Scan(&tried, &stored)
	if err != nil {
		return false, err
	}
	// Cancelling what is cancelled replaces nothing.
	if tried == "" && stored == "" && !cancelled && overwrites(p.Operation, pl, &obj.Events[0]) {
		return end(Stale, "the event changed at the provider: the occurrence is not as it was when the change was proposed; propose it again")
	}
	obj.ETag = cmp.Or(tried, stored, obj.ETag)
	pl.object, pl.occurrence = obj, true
	return false, nil
}

// overwrites tells whether a change of an occurrence, planned from pl.before,
// would replace something that differs in now: a delete replaces all of it, an
// update the fields it writes, and a response only the owner's answer. An update
// also does not go to an occurrence whose visibility differs.
func overwrites(op string, pl *plan, now *calendar.Event) bool {
	if op == OpRespond {
		return false
	}
	differs := calendar.FieldNames(calendar.Diff(pl.before, now))
	// Diff keeps one guest of an address, so a removed or added guest who shares
	// one is counted here.
	if calendar.Lacks(pl.before.Attendees, now.Attendees) || calendar.Lacks(now.Attendees, pl.before.Attendees) {
		differs = append(differs, calendar.FieldAttendees)
	}
	if op == OpDelete {
		return len(differs) > 0
	}
	writes := calendar.FieldNames(calendar.Diff(pl.before, pl.after))
	// The times are written together.
	if slices.Contains(writes, calendar.FieldStart) || slices.Contains(writes, calendar.FieldEnd) {
		writes = append(writes, calendar.FieldStart, calendar.FieldEnd)
	}
	return slices.ContainsFunc(differs, func(f string) bool { return f == calendar.FieldVisibility || slices.Contains(writes, f) })
}

// begin marks the proposal applying and writes the execution row before the
// provider is called, so a crash leaves a trace to reconcile. A change that is
// to be stopped becomes withdrawn instead, or failed after an earlier attempt.
func (s *Service) begin(ctx context.Context, p Proposal, pl *plan, found held) (string, error) {
	execID, err := ulid.NewPrefixed("exe")
	if err != nil {
		return "", err
	}
	request := map[string]any{"operation": p.Operation, "scope": pl.scope, "recurrence_id": pl.recurrenceID,
		"base_etag": p.baseETag, "new_id": NewID(p.ID)}
	if pl.split != nil {
		request["split"] = pl.split
	}
	ref := ""
	if pl.object != nil {
		ref = pl.object.Ref
		request["etag"] = pl.object.ETag
		if pl.occurrence {
			request["occurrence_etag"] = pl.object.ETag
		}
	}
	var clientID any
	if p.ClientID != "" {
		clientID = p.ClientID
	}
	return execID, s.st.Tx(ctx, "proposal.applying", func(tx *sqlitedb.Tx) error {
		if ended, tried, err := s.stopped(ctx, tx, p, pl, found); err != nil {
			return err
		} else if ended != nil {
			to := Withdrawn
			if tried {
				// A person can retry it, which looks for what is there.
				to = Failed
			}
			return s.finishTx(ctx, tx, p, to, ended.Message, ended.Reason, System)
		}
		set := `last_error = ''`
		if p.Operation == OpMove {
			// An earlier version stored what a move asked for. None of its
			// writes notify anyone.
			set += `, send_updates = 'none'`
		}
		if err := s.transition(ctx, tx, p, Applying, set); err != nil {
			return err
		}
		if p.Operation == OpMove || splits(p.Operation, p.Scope) {
			// Noted now, as a sync can remove the original before the change is
			// finished.
			if request["owner"], err = s.ownerOfResult(ctx, tx, p); err != nil {
				return err
			}
		}
		reqJSON, _ := json.Marshal(request)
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
// it is written. tried: an earlier attempt may have reached the calendar, and
// the reason says what may be there.
func (s *Service) stopped(ctx context.Context, tx *sqlitedb.Tx, p Proposal, pl *plan, found held) (*clients.Ended, bool, error) {
	if p.ClientID == "" || p.DecidedBy != policyApproval {
		return nil, false, nil
	}
	ended, err := s.clients.EndedTx(ctx, tx, p.ClientID, p.tokenID, toolFor[p.Operation])
	if err != nil {
		return nil, false, err
	}
	if ended == nil {
		d, _, err := s.decideTx(ctx, tx, p.Request, pl, p.ClientID, len(p.Conflicts) > 0)
		if err != nil || d.Outcome == policy.Apply {
			return nil, false, err
		}
		ended = &clients.Ended{Reason: "calendar_access", Message: "the calendar's policy does not approve it: " + d.Reason}
	}
	kept, err := s.mayBeLeft(ctx, tx, p, found)
	if err != nil {
		return nil, false, err
	}
	tried := kept != ""
	if !tried {
		kept = "nothing changed"
	}
	return &clients.Ended{Reason: ended.Reason, Message: ended.Message + "; " + kept}, tried, nil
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
		return provider.Result{}, notSent(err)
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
	if pl.split != nil {
		return s.split(ctx, prov, p, pl, m)
	}
	res, err := prov.Apply(ctx, m)
	if err == nil && res.Missing {
		// Also the answer for a calendar that cannot be read.
		if err := deletedNotFound(ctx, prov, pl.cal, res.Deleted[0]); err != nil {
			return provider.Result{}, err
		}
	}
	return res, err
}

// deletedNotFound tells what became of a delete that the provider answered with
// not found. nil: the event is gone. While the provider cannot tell, the outcome
// is unknown and the reconciler asks again.
func deletedNotFound(ctx context.Context, prov provider.Provider, cal catalog.Calendar, ref string) error {
	switch at, _, err := locate(ctx, prov, cal, ref); at {
	case gone:
		return nil
	case there:
		return provider.Errorf(provider.KindPermanent, "the provider did not find the event to delete; the event is still in %s", cal.Alias)
	default:
		return &provider.Error{Kind: provider.KindTransient, Uncertain: true,
			Msg: "the provider did not find the event and cannot tell whether it is gone", Err: err}
	}
}

// move copies the event to the target calendar, then deletes the original.
// Both steps are idempotent: the copy has a stable ID, the delete is
// conditional on the original's ETag.
func (s *Service) move(ctx context.Context, src provider.Provider, p Proposal, pl *plan, m provider.Mutation) (provider.Result, error) {
	dst := src
	if pl.target.AccountID != pl.cal.AccountID {
		var err error
		if dst, err = s.provider(ctx, pl.target); err != nil {
			return provider.Result{}, notSent(err)
		}
	}
	copied := pl.after.Clone()
	copied.ProviderID, copied.URL = "", ""
	created, err := dst.Apply(ctx, provider.Mutation{Op: "create", CalendarID: pl.target.ProviderID, After: copied, NewID: m.NewID,
		SendUpdates: "none", Zone: s.loc(pl.target)})
	if err != nil {
		return provider.Result{}, err
	}
	// Removing the original notifies nobody, as the copy does.
	m.Op, m.SendUpdates, m.Moved = "delete", "none", true
	m.After = nil
	removed, err := src.Apply(ctx, m)
	if err == nil && removed.Missing {
		// Also the answer for a calendar that cannot be read.
		err = provider.FromStatus(http.StatusNotFound, "the original was not found", nil)
	}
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
	switch {
	case callErr == nil:
	case provider.IsUncertain(callErr):
		// A first step that was made is kept.
		if len(res.Objects) > 0 {
			if err := s.store(ctx, p, pl, res, nil); err != nil {
				s.log.Warn("storing the result of a failed change", "proposal", p.ID, "error", err)
			}
		}
		return s.unanswered(ctx, p, execID, callErr.Error(), callErr)
	case p.Operation == OpMove:
		return s.failedMove(ctx, p, pl, execID, res, callErr)
	case pl.split != nil:
		return s.failedSplit(ctx, p, pl, execID, res, callErr)
	case changesInPlace(p.Operation, pl.scope):
		return s.failedChange(ctx, p, pl, execID, callErr)
	case p.Operation == OpCreate:
		return s.failedCreate(ctx, p, pl, execID, callErr)
	default:
		status := Failed
		switch {
		case provider.KindOf(callErr) == provider.KindConflict || provider.KindOf(callErr) == provider.KindNotFound:
			status = Stale
		}
		msg := callErr.Error()
		if status == Stale {
			msg = "the event changed at the provider: " + msg
		}
		if err := s.endExecution(ctx, execID, "failed", msg); err != nil {
			return p, err
		}
		return s.finish(ctx, p, status, msg, nil)
	}
	if p.Operation == OpRespond {
		missing := res.GuestsMissing
		// An earlier attempt may have written already, before the list that
		// this one read.
		again, err := attempted(ctx, s.st.Read(), p, execID)
		if err != nil {
			return p, err
		}
		if again && len(res.Objects) > 0 {
			missing = missing || lacksGuests(p, &res.Objects[0])
		}
		if missing {
			s.warnOfGuests(&p)
		}
	}
	var eventID string
	err := s.st.Tx(ctx, "proposal.applied", func(tx *sqlitedb.Tx) error {
		owner, err := s.ownerOfResult(ctx, tx, p)
		if err != nil {
			return err
		}
		if eventID, err = s.storeTx(ctx, tx, p, pl, res); err != nil {
			return err
		}
		result, _ := json.Marshal(map[string]any{"uid": res.UID, "recurrence_id": res.RecurrenceID, "event_id": eventID, "deleted": res.Deleted})
		if _, err := tx.ExecContext(ctx, `UPDATE change_executions SET state = 'succeeded', result = ?, finished_at = ? WHERE id = ?`,
			string(result), tx.NowMillis(), execID); err != nil {
			return err
		}
		return s.applied(ctx, tx, p, eventID, owner)
	})
	if err != nil {
		return p, err
	}
	return s.Get(ctx, p.ID)
}

// unanswered leaves a change applying whose outcome is not known, or that is half
// made: the reconciler goes on with it.
func (s *Service) unanswered(ctx context.Context, p Proposal, execID, msg string, cause error) (Proposal, error) {
	if err := s.endExecution(ctx, execID, "uncertain", msg); err != nil {
		return p, err
	}
	s.log.Warn("the outcome of a change is not known; it will be reconciled", "proposal", p.ID, "error", cause)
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
func (s *Service) failedMove(ctx context.Context, p Proposal, pl *plan, execID string, res provider.Result, callErr error) (Proposal, error) {
	from, to := pl.cal.Alias, pl.target.Alias
	end := func(status Status, msg string) (Proposal, error) {
		if err := s.endExecution(ctx, execID, "failed", msg); err != nil {
			return p, err
		}
		return s.finish(ctx, p, status, msg, nil)
	}
	deleting := len(res.Objects) > 0
	if !deleting && provider.KindOf(callErr) == provider.KindAuth {
		// The sign-in was refused before anything was written.
		tried, err := attempted(ctx, s.st.Read(), p, execID)
		if err != nil {
			return p, err
		}
		if !tried {
			return end(Failed, callErr.Error())
		}
	}
	h := s.look(ctx, p, pl.cal, pl.target, pl.object.Ref)
	if h.moved() {
		if err := s.moved(ctx, p, pl.cal, pl.target, pl.object.Ref, *h.copy); err != nil {
			return p, err
		}
		return s.Get(ctx, p.ID)
	}
	if h.copied == unknown && deleting {
		h.copy = &res.Objects[0]
	}
	if h.copy != nil {
		if err := s.storeObject(ctx, p, pl.target, *h.copy); err != nil {
			s.log.Warn("storing the copy of a failed move", "proposal", p.ID, "error", err)
		}
	}
	status, msg := Failed, callErr.Error()
	if h.known() && provider.KindOf(callErr) == provider.KindConflict {
		status, msg = Stale, "the event changed at the provider: "+msg
	}
	switch {
	case !h.known():
		s.log.Warn("finding out where the event of a failed move is", "proposal", p.ID, "error", h.err)
		msg += "; " + mayBeInBoth(from, to)
	case h.original == gone:
		status, msg = Stale, msg+"; "+inNeither(from, to)
	case deleting && !refused(callErr):
		// The delete can still finish.
		msg += "; " + mayBeInBoth(from, to)
	case h.copied == there:
		msg += "; " + inBoth(from, to)
	default:
		msg += "; the event is still in " + from
	}
	return end(status, msg)
}

// refused tells whether err is a provider's answer that it did not and will not
// make the change, or the request was never sent. After any other error the
// change can still be made.
func refused(err error) bool {
	var e *provider.Error
	return unsent(err) || errors.As(err, &e) && e.Status >= 400 && e.Status < 500 && e.Status != http.StatusRequestTimeout
}

// unsent tells whether err was raised before the request to change something was
// sent. An error without an answer after that is uncertain.
func unsent(err error) bool {
	var e *provider.Error
	return errors.As(err, &e) && e.Status == 0 && !e.Uncertain
}

// notSent is err as a provider error that unsent recognizes.
func notSent(err error) error {
	var e *provider.Error
	if errors.As(err, &e) {
		return err
	}
	return &provider.Error{Kind: provider.KindOf(err), Msg: err.Error(), Err: err}
}

func inNeither(from, to string) string {
	return fmt.Sprintf("the event is in neither calendar: not in %s and not in %s", from, to)
}

// look asks the providers what a move has left of the event. It asks them about
// both, as a sync may have stored either of them or not.
func (s *Service) look(ctx context.Context, p Proposal, cal, target catalog.Calendar, ref string) (h held) {
	ctx, cancel := context.WithTimeout(ctx, applyTimeout)
	defer cancel()
	dst, err := s.provider(ctx, target)
	if err != nil {
		return held{err: err}
	}
	if h.copied, h.copy, h.err = locate(ctx, dst, target, dst.NewRef(target.ProviderID, NewID(p.ID))); h.err != nil {
		return h
	}
	src, err := s.provider(ctx, cal)
	if err != nil {
		h.err = err
		return h
	}
	h.original, _, h.err = locate(ctx, src, cal, ref)
	return h
}

// locate asks a provider about one event.
func locate(ctx context.Context, prov provider.Provider, cal catalog.Calendar, ref string) (presence, *provider.Object, error) {
	obj, err := prov.Locate(ctx, cal.ProviderID, ref)
	switch {
	case err != nil:
		return unknown, nil, err
	case obj == nil:
		return gone, nil, nil
	}
	return there, obj, nil
}

// moved marks a move applied: the copy is there and the original is gone.
func (s *Service) moved(ctx context.Context, p Proposal, cal, target catalog.Calendar, ref string, copied provider.Object) error {
	return s.resolved(ctx, p, target, copied, func(tx *sqlitedb.Tx, opts eventstore.Options) error {
		_, err := s.events.Remove(ctx, tx, cal, ref, opts)
		return err
	})
}

// storeObject stores an object that an unfinished change has left at a provider.
func (s *Service) storeObject(ctx context.Context, p Proposal, cal catalog.Calendar, obj provider.Object) error {
	return s.st.Tx(ctx, "proposal.object", func(tx *sqlitedb.Tx) error {
		_, err := s.events.Put(ctx, tx, cal, obj, eventstore.Options{Emit: true,
			Origin: eventstore.Origin{ClientID: p.ClientID, ProposalID: p.ID}, Window: s.Window()})
		return err
	})
}

// lacksGuests reports whether the event changed, as obj has it, lacks a guest
// who was on it when the change was asked for.
func lacksGuests(p Proposal, obj *provider.Object) bool {
	rid := ""
	if p.Scope == calendar.ScopeThisOccurrence {
		_, rid = agenda.ParseRef(p.Ref)
	}
	ev := component(obj, rid)
	return ev != nil && p.Original != nil && calendar.Lacks(p.Original.Attendees, ev.Attendees)
}

// guestsGone starts the warning of warnOfGuests.
const guestsGone = "the event no longer lists every guest it listed before the response"

// warnOfGuests makes an applied response say that the guest list needs a look.
// Nothing is written back, as that could send invitations.
func (s *Service) warnOfGuests(p *Proposal) {
	p.warning = fmt.Sprintf("%s: check the guest list of event %s in %s", guestsGone, p.Ref, p.Calendar)
	s.log.Warn("guests are missing after a response", "proposal", p.ID, "event", p.Ref)
}

// ownerOfResult is the MCP client that the event p makes belongs to: of a create,
// the one that asked for it; of the copy of a move and the new part of a split, the
// owner of the original, whoever asked. "" when it is nobody's, or p makes no event.
// It is read before the original is removed.
func (s *Service) ownerOfResult(ctx context.Context, tx *sqlitedb.Tx, p Proposal) (owner string, err error) {
	switch {
	case p.Operation == OpCreate:
		return p.ClientID, nil
	case p.Operation != OpMove && !splits(p.Operation, p.Scope):
		return "", nil
	}
	err = tx.QueryRowContext(ctx, `SELECT request ->> '$.owner' FROM change_executions WHERE proposal_id = ? AND request ->> '$.owner' IS NOT NULL
		ORDER BY started_at, rowid LIMIT 1`, p.ID).Scan(&owner)
	if errors.Is(err, sql.ErrNoRows) {
		return s.events.Owner(ctx, tx, p.EventID)
	}
	return owner, err
}

// applied moves an applying proposal to applied. eventID is the event it made or
// changed; owner, when set, is who the event it made belongs to.
func (s *Service) applied(ctx context.Context, tx *sqlitedb.Tx, p Proposal, eventID, owner string) error {
	if owner != "" {
		if err := s.events.SetOwner(ctx, tx, eventID, owner); err != nil {
			return err
		}
	}
	cur, err := s.get(ctx, tx, p.ID)
	if err != nil {
		return err
	}
	if err := s.transition(ctx, tx, cur, Applied, `result_event_id = ?, last_error = ?`, eventID, p.warning); err != nil {
		return err
	}
	if err := s.history(ctx, tx, p.ID, "applied", System, map[string]any{"event_id": eventID, "warning": p.warning}); err != nil {
		return err
	}
	if err := s.st.Audit.RecordTx(ctx, tx, auditEvent("proposal.applied", cur)); err != nil {
		return err
	}
	return s.emit(ctx, tx, cur, "applied", Applied, p.warning, "", cur.DecidedBy)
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
	// An occurrence that came without a UID got its series' as it was stored.
	if len(res.Objects) == 1 && res.Objects[0].Series != "" {
		res.UID = res.Objects[0].Events[0].UID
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
	// Only a failed change can be retried.
	if to == Failed && (strings.Contains(msg, halfSplit(cur)) || strings.Contains(msg, mayBeHalfSplit(cur))) {
		msg += "; " + retryMakesPart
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
	oldest := func(status Status) []Proposal {
		list, err := s.List(ctx, Filter{Statuses: []Status{status}, Limit: 500})
		if err != nil {
			s.log.Warn("listing unfinished proposals", "error", err)
		}
		slices.Reverse(list)
		return list
	}
	for _, p := range oldest(Applying) {
		if ctx.Err() != nil {
			return
		}
		if time.Since(p.UpdatedAt) < 30*time.Second {
			continue // probably still running
		}
		if err := s.reconcileOne(ctx, p); err != nil {
			s.log.Warn("reconciling a proposal", "proposal", p.ID, "error", err)
		}
	}
	// What waited for one of those goes on in the order it was asked for.
	for _, p := range oldest(Approved) {
		if ctx.Err() != nil {
			return
		}
		if !waiting(p) && time.Since(p.UpdatedAt) < time.Minute {
			continue // probably about to start; later, a crash came between
		}
		if _, err := s.Execute(ctx, p.ID); err != nil {
			s.log.Warn("applying a proposal", "proposal", p.ID, "error", err)
		}
	}
}

// reconcileOne holds the calendars until the change is written again, so that no
// other change of the event comes between.
func (s *Service) reconcileOne(ctx context.Context, p Proposal) error {
	defer s.lock(p)()
	again, found, err := s.findOut(ctx, p)
	if err != nil || !again {
		return err
	}
	return s.retryApply(ctx, p, found)
}

// findOut asks the provider what became of an applying proposal, whose calendars
// are locked, and records it. again: the change is not complete, and can safely run again; found then
// says what is there of a move.
func (s *Service) findOut(ctx context.Context, p Proposal) (again bool, found held, err error) {
	// Read under the lock: the call that was writing it may have finished.
	if p, err = s.Get(ctx, p.ID); err != nil || p.Status != Applying {
		return false, held{}, err
	}
	if p.Operation == OpMove {
		return s.findMove(ctx, p)
	}
	cal, err := s.cat.Calendar(ctx, p.CalendarID)
	if err != nil {
		reason := "the calendar no longer exists"
		if p.Operation == OpCreate {
			reason += "; the event may be in " + p.Calendar
		}
		_, err = s.finish(ctx, p, Failed, reason, nil)
		return false, held{}, err
	}
	at, err := s.lastAttempt(ctx, p.ID)
	if err != nil {
		return false, held{}, err
	}
	if at == nil {
		return false, held{}, fmt.Errorf("proposal %s is applying without an attempt", p.ID)
	}
	switch {
	case splits(p.Operation, at.scope):
		return s.findSplit(ctx, p, cal, at)
	case changesInPlace(p.Operation, at.scope):
		again, err = s.findChange(ctx, p, cal, at)
	case p.Operation == OpDelete:
		again, err = s.findDelete(ctx, p, cal, at)
	default:
		again, err = s.findCreate(ctx, p, cal, at)
	}
	return again, held{}, err
}

// findCreate is findOut for a create. An event that is there makes it applied,
// and one that is gone is created again, with the same ID. While the provider
// cannot tell, it asks again, until giveUp has passed since the last attempt.
func (s *Service) findCreate(ctx context.Context, p Proposal, cal catalog.Calendar, last *attempt) (again bool, err error) {
	at, obj, err := s.lookCreate(ctx, p, cal)
	switch at {
	case there:
		return false, s.resolved(ctx, p, cal, *obj)
	case gone:
		return true, nil
	}
	if s.mayAskAgain(ctx, last) {
		return false, err
	}
	return false, s.endUnfinished(ctx, p, Failed, fmt.Sprintf("the outcome could not be confirmed: %v; the event may be in %s", err, cal.Alias))
}

// lookCreate asks the provider about the event a create makes.
func (s *Service) lookCreate(ctx context.Context, p Proposal, cal catalog.Calendar) (presence, *provider.Object, error) {
	ctx, cancel := context.WithTimeout(ctx, applyTimeout)
	defer cancel()
	prov, err := s.provider(ctx, cal)
	if err != nil {
		return unknown, nil, err
	}
	return locate(ctx, prov, cal, prov.NewRef(cal.ProviderID, NewID(p.ID)))
}

// failedCreate finishes a create that a provider answered with an error. It
// ends as failed or stale only with a refusal of the one request made for it, or
// when the provider shows that the event is not there. Else it is applied with
// the event that is there, or goes on while the provider cannot tell.
func (s *Service) failedCreate(ctx context.Context, p Proposal, pl *plan, execID string, callErr error) (Proposal, error) {
	status, msg := Failed, callErr.Error()
	if provider.KindOf(callErr) == provider.KindConflict {
		status, msg = Stale, "the event changed at the provider: "+msg
	}
	tried, err := attempted(ctx, s.st.Read(), p, execID)
	if err != nil {
		return p, err
	}
	// An earlier attempt may have made the event, and after anything but a refusal
	// this one may have. A conflict says that something is there.
	if tried || status == Stale || !refused(callErr) {
		switch at, obj, err := s.lookCreate(ctx, p, pl.cal); at {
		case there:
			if err := s.resolved(ctx, p, pl.cal, *obj); err != nil {
				return p, err
			}
			return s.Get(ctx, p.ID)
		case unknown:
			return s.unanswered(ctx, p, execID, callErr.Error(), err)
		}
		if !refused(callErr) {
			msg += "; the event may still appear: check " + pl.cal.Alias
		}
	}
	if err := s.endExecution(ctx, execID, "failed", msg); err != nil {
		return p, err
	}
	return s.finish(ctx, p, status, msg, nil)
}

// findDelete is findOut for the delete of an event or a whole series. An event
// that is gone makes it applied. While the provider cannot tell, it asks again,
// until giveUp has passed since the last attempt.
func (s *Service) findDelete(ctx context.Context, p Proposal, cal catalog.Calendar, last *attempt) (again bool, err error) {
	asked, cancel := context.WithTimeout(ctx, applyTimeout)
	defer cancel()
	var at presence
	var obj *provider.Object
	prov, err := s.provider(asked, cal)
	if err == nil {
		at, obj, err = locate(asked, prov, cal, last.ref)
	}
	switch at {
	case gone:
		return false, s.resolvedDelete(ctx, p, cal, last.ref)
	case there:
		// The delete is conditional on the ETag: it is written again only
		// when the event is as it was.
		if same, err := s.unchanged(ctx, p, last, obj); err != nil || same {
			return same, err
		}
		return false, s.endUnfinished(ctx, p, Stale, "the event changed and is still in "+cal.Alias)
	default:
		if s.mayAskAgain(ctx, last) {
			return false, err
		}
		return false, s.endUnfinished(ctx, p, Failed, fmt.Sprintf("the outcome could not be confirmed: %v; the event may still be in %s", err, cal.Alias))
	}
}

// findMove is findOut for a move. With the copy made and the original gone, the
// move is complete. With the event in neither calendar there is nothing to
// write: someone deleted it. While the providers cannot tell, it asks again,
// until giveUp has passed since the last attempt.
func (s *Service) findMove(ctx context.Context, p Proposal) (again bool, found held, err error) {
	cal, err := s.cat.Calendar(ctx, p.CalendarID)
	if apperr.CodeOf(err) == apperr.CodeNotFound {
		reason := "the calendar no longer exists"
		if p.Target != "" {
			reason += fmt.Sprintf("; check %s for a copy", p.Target)
		}
		return false, held{}, s.endUnfinished(ctx, p, Failed, reason)
	}
	if err != nil {
		return false, held{}, err
	}
	target, err := s.cat.Calendar(ctx, p.TargetID)
	if apperr.CodeOf(err) == apperr.CodeNotFound {
		return false, held{}, s.endUnfinished(ctx, p, Failed, fmt.Sprintf("the target calendar no longer exists; check %s for the event", cal.Alias))
	}
	if err != nil {
		return false, held{}, err
	}
	at, err := s.lastAttempt(ctx, p.ID)
	if err != nil {
		return false, held{}, err
	}
	if at == nil {
		return false, held{}, fmt.Errorf("proposal %s is applying without an attempt", p.ID)
	}
	h := s.look(ctx, p, cal, target, at.ref)
	switch {
	case !h.known():
		if s.mayAskAgain(ctx, at) {
			return false, held{}, h.err
		}
		return false, held{}, s.endUnfinished(ctx, p, Failed, fmt.Sprintf("the outcome could not be confirmed: %v; %s", h.err, mayBeInBoth(cal.Alias, target.Alias)))
	case h.moved():
		return false, held{}, s.moved(ctx, p, cal, target, at.ref, *h.copy)
	case h.original == gone:
		return false, held{}, s.endUnfinished(ctx, p, Stale, inNeither(cal.Alias, target.Alias))
	case h.copied == there:
		// Both exist: store the copy and retry the (conditional) delete.
		if err := s.storeObject(ctx, p, target, *h.copy); err != nil {
			return false, held{}, err
		}
	}
	return true, h, nil
}

// endUnfinished finishes an applying change together with its open executions.
func (s *Service) endUnfinished(ctx context.Context, p Proposal, to Status, msg string) error {
	ctx = context.WithoutCancel(ctx)
	return s.st.Tx(ctx, "proposal."+string(to), func(tx *sqlitedb.Tx) error {
		if _, err := tx.ExecContext(ctx, `UPDATE change_executions SET state = 'failed', error = ?, finished_at = ?
			WHERE proposal_id = ? AND state IN ('uncertain', 'running')`, msg, tx.NowMillis(), p.ID); err != nil {
			return err
		}
		return s.finishTx(ctx, tx, p, to, msg, "", System)
	})
}

// resolved stores the object the provider has and marks the proposal
// applied. also stores what else the change did.
func (s *Service) resolved(ctx context.Context, p Proposal, cal catalog.Calendar, obj provider.Object,
	also ...func(*sqlitedb.Tx, eventstore.Options) error) error {
	return s.st.Tx(ctx, "proposal.reconciled", func(tx *sqlitedb.Tx) error {
		opts := eventstore.Options{Emit: true, Origin: eventstore.Origin{ClientID: p.ClientID, ProposalID: p.ID}, Window: s.Window()}
		owner, err := s.ownerOfResult(ctx, tx, p)
		if err != nil {
			return err
		}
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
		return s.applied(ctx, tx, p, eventID, owner)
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
		return s.applied(ctx, tx, p, p.EventID, "")
	})
}

// retryApply puts an applying proposal back to approved and runs it again.
func (s *Service) retryApply(ctx context.Context, p Proposal, found held) error {
	why := "the provider has no trace of the change"
	if found.half() {
		why = "the old series has ended and its new part is missing"
	}
	if p.Operation == OpMove {
		why = "the target calendar has no copy"
		if found.copied == there {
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
	_, err = s.executeLocked(ctx, p.ID, found)
	return err
}

// Run applies approved proposals left behind, reconciles uncertain ones,
// expires undecided ones and marks pending ones stale when their event
// changes. It returns when ctx ends.
func (s *Service) Run(ctx context.Context) error {
	ctx = store.OwnWork(ctx)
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
