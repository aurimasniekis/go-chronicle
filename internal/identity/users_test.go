package identity_test

import (
	"context"
	"testing"

	"github.com/aurimasniekis/go-x/auditchain"
	"github.com/aurimasniekis/go-x/auth/rbac"
	"github.com/aurimasniekis/go-x/auth/session"
	"github.com/aurimasniekis/go-x/sqlitedb"

	"github.com/aurimasniekis/go-chronicle/internal/identity"
)

// createWithTwoFactor makes an account with a second factor and one signed-in session.
func createWithTwoFactor(t *testing.T, f fixture) identity.User {
	t.Helper()
	ctx := t.Context()
	u, err := f.users.Create(ctx, identity.UserInput{Username: "alice", Password: goodPassword, Roles: []rbac.Role{identity.RoleViewer}})
	if err != nil {
		t.Fatal(err)
	}
	err = f.db.Tx(ctx, "test.totp", func(tx *sqlitedb.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE users SET totp_enabled = 1, totp_secret = ? WHERE id = ?`, []byte("test-secret"), u.ID)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.sessions.Create(ctx, session.CreateInput{UserID: u.ID, Method: "password", Scope: "web"}); err != nil {
		t.Fatal(err)
	}
	return u
}

// A two-factor reset turns the second factor off, ends the user's sessions and
// is audited.
func TestTwoFactorResetEndsSessions(t *testing.T) {
	f, ctx := newFixture(t), t.Context()
	u := createWithTwoFactor(t, f)
	if live, err := f.sessions.List(ctx, u.ID); err != nil || len(live) != 1 {
		t.Fatalf("before the reset: %d sessions, %v", len(live), err)
	}

	if err := f.users.ResetTwoFactor(ctx, u.ID); err != nil {
		t.Fatal(err)
	}
	if got, err := f.users.Get(ctx, u.ID); err != nil || got.TwoFactorEnabled {
		t.Errorf("two-factor is still on after the reset: %+v, %v", got, err)
	}
	if live, err := f.sessions.List(ctx, u.ID); err != nil || len(live) != 0 {
		t.Errorf("%d sessions still live after the reset: %v", len(live), err)
	}
	events, err := f.log.Query(ctx, auditchain.Filter{TargetID: u.ID, Newest: true})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, e := range events {
		found = found || e.Event.Action == "user.reset_two_factor"
	}
	if !found {
		t.Errorf("the reset is not audited: %+v", events)
	}
}

// The reset and its audit entry are one change: when the entry cannot be
// written, the second factor and the sessions stay as they were.
func TestTwoFactorResetNeedsItsAuditEntry(t *testing.T) {
	f, ctx := newFixture(t), t.Context()
	u := createWithTwoFactor(t, f)
	err := f.db.Tx(ctx, "test.audit_down", func(tx *sqlitedb.Tx) error {
		_, err := tx.ExecContext(ctx, `CREATE TRIGGER audit_down BEFORE INSERT ON audit_events BEGIN SELECT RAISE(ABORT, 'audit is unavailable'); END`)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}

	if err := f.users.ResetTwoFactor(ctx, u.ID); err == nil {
		t.Fatal("the reset succeeded without its audit entry")
	}
	if got, err := f.users.Get(ctx, u.ID); err != nil || !got.TwoFactorEnabled {
		t.Errorf("a failed reset turned two-factor off: %+v, %v", got, err)
	}
	if live, err := f.sessions.List(ctx, u.ID); err != nil || len(live) != 1 {
		t.Errorf("a failed reset ended sessions: %d live, %v", len(live), err)
	}
}

// leavingCaller ends the caller's context when the grants are first loaded,
// as a request does when its client disconnects right after a change.
type leavingCaller struct {
	rbac.GrantLoader
	leave func()
}

func (l *leavingCaller) LoadGrants(ctx context.Context) ([]rbac.Grant, error) {
	if leave := l.leave; leave != nil {
		l.leave = nil
		leave()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return l.GrantLoader.LoadGrants(ctx)
}

// Changes to accounts reload the grants even when their caller has gone, so
// the permissions follow the stored change.
func TestGrantsReloadWhenCallerIsGone(t *testing.T) {
	var loader *leavingCaller
	f := newFixtureWithLoader(t, func(l rbac.GrantLoader) rbac.GrantLoader {
		loader = &leavingCaller{GrantLoader: l}
		return loader
	})
	// armed returns a caller context that ends at the next grant load.
	armed := func() context.Context {
		ctx, leave := context.WithCancel(t.Context())
		loader.leave = leave
		return ctx
	}
	if _, err := f.users.Create(t.Context(), identity.UserInput{Username: "root", Password: goodPassword, Roles: []rbac.Role{identity.RoleAdmin}}); err != nil {
		t.Fatal(err)
	}

	bob, err := f.users.Create(armed(), identity.UserInput{Username: "bob", Password: goodPassword, Roles: []rbac.Role{identity.RoleAdmin}})
	if err != nil {
		t.Fatalf("create with the caller gone: %v", err)
	}
	if !f.engine.Allowed(bob.ID, identity.Domain, identity.UsersManage) {
		t.Error("a created administrator does not have the grants of its role")
	}

	if _, err := f.users.Update(armed(), bob.ID, identity.UserInput{Username: "bob", Roles: []rbac.Role{identity.RoleViewer}}, anyVersion); err != nil {
		t.Fatalf("update with the caller gone: %v", err)
	}
	if f.engine.Allowed(bob.ID, identity.Domain, identity.UsersManage) {
		t.Error("a demoted administrator keeps its grants")
	}

	carol, err := f.users.Create(t.Context(), identity.UserInput{Username: "carol", Password: goodPassword, Roles: []rbac.Role{identity.RoleAdmin}})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.users.Delete(armed(), carol.ID); err != nil {
		t.Fatalf("delete with the caller gone: %v", err)
	}
	if f.engine.Allowed(carol.ID, identity.Domain, identity.UsersManage) {
		t.Error("a deleted administrator keeps its grants")
	}
}
