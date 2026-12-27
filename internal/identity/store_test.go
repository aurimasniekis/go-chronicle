package identity_test

import (
	"context"
	"errors"
	"net/netip"
	"testing"
	"time"

	"github.com/aurimasniekis/go-x/apperr"
	"github.com/aurimasniekis/go-x/auditchain"
	"github.com/aurimasniekis/go-x/auth/password"
	"github.com/aurimasniekis/go-x/auth/rbac"
	"github.com/aurimasniekis/go-x/auth/session"
	"github.com/aurimasniekis/go-x/auth/sqlstore"
	"github.com/aurimasniekis/go-x/auth/token"
	"github.com/aurimasniekis/go-x/auth/webapi"
	"github.com/aurimasniekis/go-x/auth/webapi/webapitest"
	"github.com/aurimasniekis/go-x/sqlitedb"
	"github.com/aurimasniekis/go-x/sqlitedb/sqlitetest"

	"github.com/aurimasniekis/go-chronicle/internal/identity"
	"github.com/aurimasniekis/go-chronicle/internal/store"
	"github.com/aurimasniekis/go-chronicle/internal/storetest"
)

type seeder struct {
	*identity.Store
	db *store.Store
	t  *testing.T
}

func (s seeder) Add(u webapi.User) {
	err := s.db.Tx(store.OwnWork(context.Background()), "seed", func(tx *sqlitedb.Tx) error {
		_, err := tx.ExecContext(store.OwnWork(context.Background()), `INSERT INTO users
			(id, username, display_name, password_hash, totp_secret, totp_enabled, totp_last_step, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, 1, 1)`,
			u.ID, u.Username, u.DisplayName, u.PasswordHash, u.TOTPSecret, u.TOTPEnabled, u.TOTPLastStep)
		return err
	})
	if err != nil {
		s.t.Error(err)
	}
}

// The store must keep every promise go-x's sign-in API relies on.
func TestUserStoreContract(t *testing.T) {
	webapitest.Run(t, func(t *testing.T) webapitest.Seeder {
		// Seeding is one short insert, which a loaded machine can hold up.
		db := storetest.Open(t, sqlitetest.Exempt("seed"))
		return seeder{identity.NewStore(db), db, t}
	})
}

// Every account write runs the change check it is given inside its transaction,
// and a refusal stores nothing.
func TestUserStoreChangeCheck(t *testing.T) {
	webapitest.RunChangeCheck(t, func(t *testing.T) webapitest.Seeder {
		// The suite holds the write lock from inside the check on purpose.
		db := storetest.Open(t, sqlitetest.TxMax(time.Second))
		return seeder{identity.NewStore(db), db, t}
	})
}

// Linking and unlinking SSO identities keeps the webapi.IdentityLinker
// contract, including the last way to sign in.
func TestIdentityLinkerContract(t *testing.T) {
	webapitest.RunIdentities(t, func(t *testing.T) webapitest.IdentitySeeder {
		db := storetest.Open(t)
		return seeder{identity.NewStore(db), db, t}
	})
}

type fixture struct {
	users    *identity.Users
	store    *identity.Store
	db       *store.Store
	engine   *rbac.Engine
	tokens   *token.Manager[webapi.TokenScope]
	log      *auditchain.Store
	sessions *session.Manager
	hasher   *password.Hasher
}

func newFixture(t *testing.T) fixture {
	t.Helper()
	return newFixtureWithLoader(t, nil)
}

// newFixtureWithLoader is newFixture with the grants loaded through wrap(store).
func newFixtureWithLoader(t *testing.T, wrap func(rbac.GrantLoader) rbac.GrantLoader) fixture {
	t.Helper()
	db := storetest.Open(t)
	st := identity.NewStore(db)
	var loader rbac.GrantLoader = st
	if wrap != nil {
		loader = wrap(st)
	}
	engine, err := rbac.New(own(t), identity.Policy(), loader)
	if err != nil {
		t.Fatal(err)
	}
	hasher, err := password.New(password.WithParams(password.OWASPMinimumParams()))
	if err != nil {
		t.Fatal(err)
	}
	sessions, err := session.NewManager(sqlstore.Sessions(db.DB))
	if err != nil {
		t.Fatal(err)
	}
	tokens, err := token.NewManager[webapi.TokenScope](token.MustFormat("chronicle", "at"), st.Tokens())
	if err != nil {
		t.Fatal(err)
	}
	return fixture{identity.NewUsers(st, hasher, sessions, tokens, engine), st, db, engine, tokens, db.Chain, sessions, hasher}
}

const goodPassword = "a long enough password"

func anyVersion(identity.User) error { return nil }

func TestLastAdministratorIsKept(t *testing.T) {
	f, ctx := newFixture(t), own(t)
	admin, err := f.users.Create(ctx, identity.UserInput{Username: " Admin ", Roles: []rbac.Role{identity.RoleAdmin}, Password: goodPassword})
	if err != nil {
		t.Fatal(err)
	}
	if admin.Username != "admin" || !f.engine.Allowed(admin.ID, identity.Domain, identity.UsersManage) {
		t.Fatalf("unexpected administrator: %+v", admin)
	}
	for name, change := range map[string]func() error{
		"delete": func() error { return f.users.Delete(ctx, admin.ID) },
		"disable": func() error {
			_, err := f.users.Update(ctx, admin.ID, identity.UserInput{Username: "admin", Roles: admin.Roles, Disabled: true}, anyVersion)
			return err
		},
		"demote": func() error {
			_, err := f.users.Update(ctx, admin.ID, identity.UserInput{Username: "admin", Roles: []rbac.Role{identity.RoleViewer}}, anyVersion)
			return err
		},
	} {
		if err := change(); !errors.Is(err, apperr.ErrConflict) {
			t.Errorf("%s: got %v, want a conflict", name, err)
		}
	}
	if u, err := f.users.Get(ctx, admin.ID); err != nil || u.Disabled || len(u.Roles) != 1 || u.Roles[0] != identity.RoleAdmin {
		t.Fatalf("a refused change was applied: %+v, %v", u, err)
	}
}

func TestDisabledUserLosesAccess(t *testing.T) {
	f, ctx := newFixture(t), own(t)
	for _, in := range []identity.UserInput{
		{Username: "root", Roles: []rbac.Role{identity.RoleAdmin}, Password: goodPassword},
		{Username: "eve", Roles: []rbac.Role{identity.RoleManager}, Password: goodPassword},
	} {
		if _, err := f.users.Create(ctx, in); err != nil {
			t.Fatal(err)
		}
	}
	eve, err := f.store.UserByUsername(ctx, "eve")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.users.Update(ctx, eve.ID, identity.UserInput{Username: "eve", Roles: []rbac.Role{identity.RoleManager}, Disabled: true}, anyVersion); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.UserByID(ctx, eve.ID); !errors.Is(err, webapi.ErrNotFound) {
		t.Errorf("a disabled user can still sign in: %v", err)
	}
	if f.engine.Allowed(eve.ID, identity.Domain, identity.CalendarsRead) {
		t.Error("a disabled user keeps permissions")
	}
	events, err := f.log.Query(ctx, auditchain.Filter{TargetID: eve.ID, Newest: true})
	if err != nil || len(events) != 2 || events[0].Event.Action != "user.update" {
		t.Errorf("audit log: %+v, %v", events, err)
	}
}

func TestRolesOnlyGrow(t *testing.T) {
	f, ctx := newFixture(t), own(t)
	ids := map[rbac.Role]string{}
	for _, r := range identity.Policy().Order {
		u, err := f.users.Create(ctx, identity.UserInput{Username: string(r), Roles: []rbac.Role{r}})
		if err != nil {
			t.Fatal(err)
		}
		ids[r] = u.ID
	}
	order := identity.Policy().Order
	for i, r := range order[:len(order)-1] {
		for _, p := range f.engine.RolePermissions(r) {
			if !f.engine.Allowed(ids[order[i+1]], identity.Domain, p) {
				t.Errorf("%s may %s but %s may not", r, p, order[i+1])
			}
		}
	}
	if f.engine.Allowed(ids[identity.RoleManager], identity.Domain, identity.UsersManage) {
		t.Error("a manager may manage users")
	}
	if f.engine.Allowed(ids[identity.RoleViewer], identity.Domain, identity.ProposalsReview) {
		t.Error("a viewer may review proposals")
	}
}

func TestDeletedUserLosesTokens(t *testing.T) {
	f, ctx := newFixture(t), own(t)
	var ids []string
	for _, name := range []string{"root", "other"} {
		u, err := f.users.Create(ctx, identity.UserInput{Username: name, Roles: []rbac.Role{identity.RoleAdmin}})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, u.ID)
	}
	raw, _, err := f.tokens.Issue(ctx, token.IssueInput[webapi.TokenScope]{OwnerID: ids[1], Name: "ci"})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.users.Delete(ctx, ids[1]); err != nil {
		t.Fatal(err)
	}
	if _, err := f.tokens.Authenticate(ctx, raw, netip.Addr{}); err == nil {
		t.Error("the token of a deleted user still works")
	}
}

// own is the context of the test's own writes.
func own(t testing.TB) context.Context { return store.OwnWork(t.Context()) }
