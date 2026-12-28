package proposals

import (
	"context"
	"fmt"
	"strings"

	"github.com/aurimasniekis/go-x/sqlitedb"
)

// waits starts LastError of an approved change that waits for another one.
const waits = "waits until "

func waiting(p Proposal) bool {
	return p.Status == Approved && strings.HasPrefix(p.LastError, waits)
}

// unfinished is the oldest other change of p's event that is applying, nil when
// there is none. What it has left is not known until it is finished, so p could
// take it for its own work, or undo it. The caller holds the calendars of p, so no
// other change of the event starts meanwhile.
func (s *Service) unfinished(ctx context.Context, p Proposal) (*Proposal, error) {
	list, err := s.List(ctx, Filter{Statuses: []Status{Applying}, Limit: 500})
	if err != nil {
		return nil, err
	}
	var first *Proposal
	for i, q := range list { // newest first
		if q.ID != p.ID && sameEvent(p, q) {
			first = &list[i]
		}
	}
	return first, nil
}

// sameEvent tells whether two changes are about the same event, one of its
// occurrences or what one of the changes makes of it: the copy of a move, the new
// part of a series.
func sameEvent(p, q Proposal) bool {
	shares := func(id string) bool { return id != "" && (id == q.CalendarID || id == q.TargetID) }
	if !shares(p.CalendarID) && !shares(p.TargetID) {
		return false
	}
	if p.EventID != "" && p.EventID == q.EventID {
		return true
	}
	a, b := uidOf(p), uidOf(q)
	return a != "" && (a == b || madeBy(q, a)) || b != "" && madeBy(p, b)
}

func uidOf(p Proposal) string {
	if p.Original == nil {
		return ""
	}
	return p.Original.UID
}

// madeBy tells whether p created the event with this UID.
func madeBy(p Proposal, uid string) bool { return strings.HasPrefix(uid, NewID(p.ID)+"@") }

// wait leaves p approved while first is applying. The reconciler executes it once
// first is finished; p is then checked against what is stored, like any change.
// first is finished within giveUp of its last attempt. A change that has waited
// for it that long ends all the same, unwritten.
func (s *Service) wait(ctx context.Context, p, first Proposal) (Proposal, error) {
	return s.waitFor(ctx, p, fmt.Sprintf("change #%d of the same event is finished", first.Number),
		fmt.Sprintf("change #%d of the same event was not finished in time", first.Number))
}

// waitFor leaves p approved until what until says is so. The reconciler executes
// it again and again; a change that has waited for the same thing for giveUp
// ends as failed, with late as the reason and what an earlier attempt may have
// left.
func (s *Service) waitFor(ctx context.Context, p Proposal, until, late string) (Proposal, error) {
	reason := waits + until
	if p.LastError == reason {
		if s.Now().Sub(p.UpdatedAt) < giveUp {
			return p, nil
		}
		kept, err := s.mayBeLeft(ctx, s.st.Read(), p, held{})
		if err != nil {
			return p, err
		}
		if kept == "" {
			return s.finish(ctx, p, Failed, "not written: "+late, nil)
		}
		// An earlier attempt may have reached the calendar.
		if p.Operation == OpCreate {
			return s.abandonCreate(ctx, p, Failed, late+"; "+kept)
		}
		return s.finish(ctx, p, Failed, late+"; "+kept, nil)
	}
	err := s.st.Tx(ctx, "proposal.waiting", func(tx *sqlitedb.Tx) error {
		if err := s.transition(ctx, tx, p, Approved, `last_error = ?`, reason); err != nil {
			return err
		}
		return s.history(ctx, tx, p.ID, "waiting", System, map[string]any{"reason": reason})
	})
	if err != nil {
		return p, err
	}
	return s.Get(ctx, p.ID)
}
