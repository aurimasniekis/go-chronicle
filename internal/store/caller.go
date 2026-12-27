package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/aurimasniekis/go-x/apperr"
	"github.com/aurimasniekis/go-x/audit"
	"github.com/aurimasniekis/go-x/auth/rbac"
	"github.com/aurimasniekis/go-x/sqlitedb"
)

type writerKey struct{}

// writer says whose the writes of a context are.
type writer struct {
	// named is true for every mark; the zero writer names no one.
	named bool
	// caller is true for a write that Tx confirms first.
	caller bool
	need   []rbac.Permission
	// tool and confirm are set for an MCP client.
	tool    string
	confirm func(ctx context.Context, tx *sqlitedb.Tx) error
}

// ForCaller marks the writes made with ctx as those of the person or API token
// of the request, who must hold every permission in need. Tx confirms that
// inside the transaction. Every write is marked, with ForCaller, ForClient,
// ForSignIn or OwnWork; a later mark replaces an earlier one.
func ForCaller(ctx context.Context, need ...rbac.Permission) context.Context {
	return context.WithValue(ctx, writerKey{}, writer{named: true, caller: true, need: need})
}

// ForClient marks the writes made with ctx as those of the MCP client of the
// request, which called tool. Tx runs confirm inside the transaction, instead
// of Authorize; it reads through tx alone and returns a *Refused when the
// client may not write.
func ForClient(ctx context.Context, tool string, confirm func(ctx context.Context, tx *sqlitedb.Tx) error) context.Context {
	return context.WithValue(ctx, writerKey{}, writer{named: true, caller: true, tool: tool, confirm: confirm})
}

// ForSignIn marks the writes made with ctx as those of the sign-in and account
// routes (go-x auth/webapi). A visitor may not be signed in yet, so those
// routes check who asks themselves, and their account changes carry webapi's
// check into the transaction. It keeps a mark ctx already has.
func ForSignIn(ctx context.Context) context.Context {
	if w, _ := ctx.Value(writerKey{}).(writer); w.named {
		return ctx
	}
	return context.WithValue(ctx, writerKey{}, writer{named: true})
}

// OwnWork marks the writes made with ctx as the server's own: background jobs,
// start-up and commands of the binary, and what follows from a change that is
// stored and goes on whoever asked for it. The actor recorded in the audit log
// stays.
func OwnWork(ctx context.Context) context.Context {
	return context.WithValue(ctx, writerKey{}, writer{named: true})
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

// ErrUnnamed is the error of a write whose context carries no mark. It is a
// mistake in Chronicle, not of a caller, and nothing is stored.
var ErrUnnamed = errors.New("the write names no caller")

var errNoAuthorize = errors.New("store: a caller's write cannot be confirmed: Authorize is not set")

// Exec runs one statement in a Tx of its own.
func (s *Store) Exec(ctx context.Context, name, query string, args ...any) error {
	return s.Tx(ctx, name, func(tx *sqlitedb.Tx) error {
		_, err := tx.ExecContext(ctx, query, args...)
		return err
	})
}

// Tx runs fn in one write transaction, as sqlitedb.DB.Tx does. A write without
// a mark is logged as an error and refused (ErrUnnamed). For a write marked
// with ForCaller or ForClient it first confirms the caller, in the same
// transaction. A refusal, also one fn returns, rolls back and is recorded in
// the audit log.
func (s *Store) Tx(ctx context.Context, name string, fn func(*sqlitedb.Tx) error) error {
	w, _ := ctx.Value(writerKey{}).(writer)
	if !w.named {
		if s.log != nil {
			s.log.Error("write names no caller", "change", name)
		}
		if s.Unnamed != nil {
			s.Unnamed(name)
		}
		return fmt.Errorf("store: %s: %w", name, ErrUnnamed)
	}
	if !w.caller {
		return s.DB.Tx(ctx, name, fn)
	}
	err := s.DB.Tx(ctx, name, func(tx *sqlitedb.Tx) error {
		if err := s.confirm(ctx, tx, w); err != nil {
			return err
		}
		return fn(tx)
	})
	// After the rollback: the audit log has a transaction of its own.
	s.RecordRefusal(ctx, name, err)
	return err
}

// RecordRefusal records err in the audit log when it refuses the change name
// to the caller ctx marks with ForCaller or ForClient. Tx does so itself; this
// is for a caller refused before the change reaches Tx.
func (s *Store) RecordRefusal(ctx context.Context, name string, err error) {
	w, _ := ctx.Value(writerKey{}).(writer)
	var refused *Refused
	if !w.caller || !errors.As(err, &refused) {
		return
	}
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
	s.Audit.Emit(ctx, audit.Event{Action: "change.refused", Outcome: audit.OutcomeDenied, Reason: refused.Reason,
		Details: details})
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
