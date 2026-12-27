package store

import (
	"context"
	"errors"

	"github.com/aurimasniekis/go-x/apperr"
	"github.com/aurimasniekis/go-x/audit"
	"github.com/aurimasniekis/go-x/auth/rbac"
	"github.com/aurimasniekis/go-x/sqlitedb"
)

type writerKey struct{}

// writer says whose the writes of a context are.
type writer struct {
	// caller is false for the server's own work.
	caller bool
	need   []rbac.Permission
	// tool and confirm are set for an MCP client.
	tool    string
	confirm func(ctx context.Context, tx *sqlitedb.Tx) error
}

// ForCaller marks the writes made with ctx as those of the person or API token
// of the request, who must hold every permission in need. Tx confirms that
// inside the transaction. A later ForCaller, ForClient or OwnWork replaces the
// mark.
func ForCaller(ctx context.Context, need ...rbac.Permission) context.Context {
	return context.WithValue(ctx, writerKey{}, writer{caller: true, need: need})
}

// ForClient marks the writes made with ctx as those of the MCP client of the
// request, which called tool. Tx runs confirm inside the transaction, instead
// of Authorize; it reads through tx alone and returns a *Refused when the
// client may not write.
func ForClient(ctx context.Context, tool string, confirm func(ctx context.Context, tx *sqlitedb.Tx) error) context.Context {
	return context.WithValue(ctx, writerKey{}, writer{caller: true, tool: tool, confirm: confirm})
}

// OwnWork marks the writes made with ctx as the server's own: what follows
// from a change that is stored, and goes on whoever asked for it. The actor
// recorded in the audit log stays.
func OwnWork(ctx context.Context) context.Context {
	return context.WithValue(ctx, writerKey{}, writer{})
}

// Refused is the error of a write whose caller may not make it. It unwraps to
// the answer for the caller, and nothing is stored.
type Refused struct {
	// Reason is the audit entry's, such as "session_ended".
	Reason string
	Answer *apperr.Error
}

func (r *Refused) Error() string { return r.Answer.Error() }

// Unwrap returns the answer.
func (r *Refused) Unwrap() error { return r.Answer }

// IsRefused reports whether err is a Refused.
func IsRefused(err error) bool { return errors.As(err, new(*Refused)) }

var errNoAuthorize = errors.New("store: a caller's write cannot be confirmed: Authorize is not set")

// Tx runs fn in one write transaction, as sqlitedb.DB.Tx does. For a write
// marked with ForCaller or ForClient it first confirms the caller, in the same
// transaction. A refusal, also one fn returns, rolls back and is recorded in
// the audit log.
func (s *Store) Tx(ctx context.Context, name string, fn func(*sqlitedb.Tx) error) error {
	w, _ := ctx.Value(writerKey{}).(writer)
	if !w.caller {
		return s.DB.Tx(ctx, name, fn)
	}
	err := s.DB.Tx(ctx, name, func(tx *sqlitedb.Tx) error {
		if err := s.confirm(ctx, tx, w); err != nil {
			return err
		}
		return fn(tx)
	})
	var refused *Refused
	if errors.As(err, &refused) {
		details := map[string]any{"change": name}
		if w.confirm != nil {
			details["tool"] = w.tool
		} else {
			need := make([]string, 0, len(w.need))
			for _, p := range w.need {
				need = append(need, p.String())
			}
			details["permissions"] = need
		}
		// After the rollback: the audit log has a transaction of its own.
		s.Audit.Emit(ctx, audit.Event{Action: "change.refused", Outcome: audit.OutcomeDenied, Reason: refused.Reason,
			Details: details})
	}
	return err
}

func (s *Store) confirm(ctx context.Context, tx *sqlitedb.Tx, w writer) error {
	switch {
	case w.confirm != nil:
		return w.confirm(ctx, tx)
	case s.Authorize == nil:
		return errNoAuthorize
	}
	return s.Authorize(ctx, tx, w.need)
}
