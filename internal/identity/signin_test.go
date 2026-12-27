package identity_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/aurimasniekis/go-x/auth/rbac"
	"github.com/aurimasniekis/go-x/auth/webapi"

	"github.com/aurimasniekis/go-chronicle/internal/identity"
)

// changedAfterLookup runs change once, right after a sign-in has read the
// account and before it creates its session.
type changedAfterLookup struct {
	*identity.Store
	change func()
}

func (s *changedAfterLookup) UserByUsername(ctx context.Context, username string) (webapi.User, error) {
	u, err := s.Store.UserByUsername(ctx, username)
	if change := s.change; change != nil {
		s.change = nil
		change()
	}
	return u, err
}

// A sign-in that overlaps a password reset or a disable is refused and leaves
// no session behind.
func TestSignInOverlappingAccountChange(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change *identity.UserInput
		status int
	}{
		{"no change", nil, http.StatusOK},
		{"password reset", &identity.UserInput{Password: "another long password"}, http.StatusUnauthorized},
		{"disable", &identity.UserInput{Disabled: true}, http.StatusUnauthorized},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			// Another administrator, so alice may be disabled.
			if _, err := f.users.Create(t.Context(), identity.UserInput{Username: "admin", Password: goodPassword, Roles: []rbac.Role{identity.RoleAdmin}}); err != nil {
				t.Fatal(err)
			}
			u, err := f.users.Create(t.Context(), identity.UserInput{Username: "alice", Password: goodPassword, Roles: []rbac.Role{identity.RoleViewer}})
			if err != nil {
				t.Fatal(err)
			}
			users := &changedAfterLookup{Store: f.store}
			if tc.change != nil {
				users.change = func() {
					in := *tc.change
					in.Username, in.Roles = u.Username, u.Roles
					if _, err := f.users.Update(t.Context(), u.ID, in, anyVersion); err != nil {
						t.Error(err)
					}
				}
			}
			api, err := webapi.New(webapi.Config{
				PublicURL: "http://chronicle.test", Users: users, Sessions: f.sessions, RBAC: f.engine,
				Domain: identity.Domain, RecoveryKey: make([]byte, 32), Hasher: f.hasher,
			})
			if err != nil {
				t.Fatal(err)
			}

			r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "http://chronicle.test/auth/login",
				strings.NewReader(`{"username":"alice","password":"`+goodPassword+`"}`))
			r.Header.Set("Content-Type", "application/json")
			r.Header.Set("Origin", "http://chronicle.test")
			w := httptest.NewRecorder()
			api.Handler().ServeHTTP(w, r)

			if w.Code != tc.status {
				t.Fatalf("sign-in: got %d, want %d: %s", w.Code, tc.status, w.Body)
			}
			live, err := f.sessions.List(t.Context(), u.ID)
			if err != nil {
				t.Fatal(err)
			}
			want := 0
			if tc.status == http.StatusOK {
				want = 1
			}
			if len(live) != want || len(w.Result().Cookies()) != want {
				t.Errorf("%d sessions and %d cookies, want %d", len(live), len(w.Result().Cookies()), want)
			}
		})
	}
}
