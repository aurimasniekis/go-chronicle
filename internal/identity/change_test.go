package identity_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/aurimasniekis/go-x/audit"
	"github.com/aurimasniekis/go-x/auditchain"
	"github.com/aurimasniekis/go-x/auth/oidc"
	"github.com/aurimasniekis/go-x/auth/oidc/oidctest"
	"github.com/aurimasniekis/go-x/auth/otp"
	"github.com/aurimasniekis/go-x/auth/rbac"
	"github.com/aurimasniekis/go-x/auth/token"
	"github.com/aurimasniekis/go-x/auth/webapi"
	"github.com/aurimasniekis/go-x/sqlitedb"

	"github.com/aurimasniekis/go-chronicle/internal/identity"
)

// changedBeforeWrite runs change once, right before an account write reaches
// the store.
type changedBeforeWrite struct {
	*identity.Store
	change func()
	// linked is what LinkIdentity returned last.
	linked error
}

func (s *changedBeforeWrite) fire() {
	if change := s.change; change != nil {
		s.change = nil
		change()
	}
}

func (s *changedBeforeWrite) ReplacePasswordHash(ctx context.Context, userID, oldHash, newHash string) (bool, error) {
	s.fire()
	return s.Store.ReplacePasswordHash(ctx, userID, oldHash, newHash)
}

func (s *changedBeforeWrite) BeginTOTP(ctx context.Context, userID string, secret []byte) error {
	s.fire()
	return s.Store.BeginTOTP(ctx, userID, secret)
}

func (s *changedBeforeWrite) EnableTOTP(ctx context.Context, userID string, secret []byte, step int64, recovery [][]byte) (bool, error) {
	s.fire()
	return s.Store.EnableTOTP(ctx, userID, secret, step, recovery)
}

func (s *changedBeforeWrite) DisableTOTP(ctx context.Context, userID string) error {
	s.fire()
	return s.Store.DisableTOTP(ctx, userID)
}

func (s *changedBeforeWrite) ReplaceRecoveryCodes(ctx context.Context, userID string, digests [][]byte) error {
	s.fire()
	return s.Store.ReplaceRecoveryCodes(ctx, userID, digests)
}

func (s *changedBeforeWrite) LinkIdentity(ctx context.Context, userID, issuer, subject string) error {
	s.fire()
	s.linked = s.Store.LinkIdentity(ctx, userID, issuer, subject)
	return s.linked
}

func (s *changedBeforeWrite) UnlinkIdentity(ctx context.Context, userID, issuer, subject string) error {
	s.fire()
	return s.Store.UnlinkIdentity(ctx, userID, issuer, subject)
}

// tokensChangedBeforeWrite does the same for writes of API tokens.
type tokensChangedBeforeWrite struct {
	identity.TokenStore
	users *changedBeforeWrite
}

func (s tokensChangedBeforeWrite) Insert(ctx context.Context, r token.Record[webapi.TokenScope], digest []byte) error {
	s.users.fire()
	return s.TokenStore.Insert(ctx, r, digest)
}

func (s tokensChangedBeforeWrite) Revoke(ctx context.Context, id string, at time.Time) error {
	s.users.fire()
	return s.TokenStore.Revoke(ctx, id, at)
}

const origin = "https://chronicle.test"

// browser is one user's browser on the sign-in API.
type browser struct {
	t       *testing.T
	handler http.Handler
	jar     http.CookieJar
	csrf    string
}

func (b *browser) do(method, path, body string) *httptest.ResponseRecorder {
	b.t.Helper()
	r := httptest.NewRequestWithContext(b.t.Context(), method, origin+path, strings.NewReader(body))
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	r.Header.Set("Origin", origin)
	if b.csrf != "" {
		r.Header.Set("X-CSRF-Token", b.csrf)
	}
	for _, c := range b.jar.Cookies(r.URL) {
		r.AddCookie(c)
	}
	w := httptest.NewRecorder()
	b.handler.ServeHTTP(w, r)
	b.jar.SetCookies(r.URL, w.Result().Cookies())
	return w
}

// want makes a request that must succeed and decodes its answer into out.
func (b *browser) want(status int, method, path, body string, out any) {
	b.t.Helper()
	w := b.do(method, path, body)
	if w.Code != status {
		b.t.Fatalf("%s %s: got %d, want %d: %s", method, path, w.Code, status, w.Body)
	}
	if out != nil {
		if err := json.NewDecoder(w.Body).Decode(out); err != nil {
			b.t.Fatal(err)
		}
	}
}

// account is everything an account change can write.
type account struct {
	user       webapi.User
	codes      []webapi.RecoveryCode
	identities []webapi.Identity
	tokens     []token.Record[webapi.TokenScope]
}

func (f fixture) account(t *testing.T, userID string) account {
	t.Helper()
	// Read the row itself: the store's lookups do not show a disabled account.
	var a account
	err := f.db.Read().QueryRowContext(t.Context(), `SELECT password_hash, totp_secret, totp_enabled FROM users WHERE id = ?`, userID).
		Scan(&a.user.PasswordHash, &a.user.TOTPSecret, &a.user.TOTPEnabled)
	if err != nil {
		t.Fatal(err)
	}
	if a.codes, err = f.store.UnusedRecoveryCodes(t.Context(), userID); err != nil {
		t.Fatal(err)
	}
	if a.identities, err = f.store.Identities(t.Context(), userID); err != nil {
		t.Fatal(err)
	}
	if a.tokens, err = f.tokens.List(t.Context(), token.Filter{OwnerID: userID, IncludeRevoked: true}); err != nil {
		t.Fatal(err)
	}
	return a
}

// A change of one's own account is stored while the session that asks for
// it is live and the account enabled. A refusal is in the audit log.
func TestAccountChangeAfterAccessEnded(t *testing.T) {
	// code is the authenticator's code for the pending enrollment.
	code := func(t *testing.T, b *browser) string {
		t.Helper()
		var e struct {
			Secret string `json:"secret"`
		}
		b.want(http.StatusOK, http.MethodPost, "/auth/2fa/enroll", "", &e)
		secret, err := otp.DecodeSecret(e.Secret)
		if err != nil {
			t.Fatal(err)
		}
		var totp otp.TOTP
		return totp.Code(secret, totp.Step(time.Now()))
	}
	confirm := func(t *testing.T, b *browser) {
		t.Helper()
		var me struct {
			Me struct {
				CSRF string `json:"csrf_token"`
			} `json:"me"`
		}
		b.want(http.StatusOK, http.MethodPost, "/auth/2fa/confirm", `{"code":"`+code(t, b)+`"}`, &me)
		b.csrf = me.Me.CSRF
	}
	// link starts a link and returns the callback the provider sends the
	// browser to.
	link := func(t *testing.T, b *browser, idp *oidctest.IDP) string {
		t.Helper()
		var start struct {
			URL string `json:"url"`
		}
		b.want(http.StatusOK, http.MethodPost, "/auth/sso/porch/link", "", &start)
		return idp.Authorize(t.Context(), start.URL).RequestURI()
	}

	for _, write := range []struct {
		name string
		// action is the audit entry's.
		action string
		// prepare brings the account to where the change can be asked for and
		// returns the request that asks for it.
		prepare func(t *testing.T, b *browser, idp *oidctest.IDP) (method, path, body string)
	}{
		{"password", "password.change", func(*testing.T, *browser, *oidctest.IDP) (string, string, string) {
			return http.MethodPost, "/auth/password", `{"current_password":"` + goodPassword + `","new_password":"another long password"}`
		}},
		{"two-factor start", "mfa.enroll_begin", func(*testing.T, *browser, *oidctest.IDP) (string, string, string) {
			return http.MethodPost, "/auth/2fa/enroll", ""
		}},
		{"two-factor enable", "mfa.enroll_confirm", func(t *testing.T, b *browser, _ *oidctest.IDP) (string, string, string) {
			return http.MethodPost, "/auth/2fa/confirm", `{"code":"` + code(t, b) + `"}`
		}},
		{"two-factor disable", "mfa.disable", func(t *testing.T, b *browser, _ *oidctest.IDP) (string, string, string) {
			confirm(t, b)
			return http.MethodPost, "/auth/2fa/disable", ""
		}},
		{"recovery codes", "mfa.recovery_codes_regenerate", func(t *testing.T, b *browser, _ *oidctest.IDP) (string, string, string) {
			confirm(t, b)
			return http.MethodPost, "/auth/2fa/recovery-codes", ""
		}},
		{"link", "identity.link", func(t *testing.T, b *browser, idp *oidctest.IDP) (string, string, string) {
			return http.MethodGet, link(t, b, idp), ""
		}},
		{"unlink", "identity.unlink", func(t *testing.T, b *browser, idp *oidctest.IDP) (string, string, string) {
			b.do(http.MethodGet, link(t, b, idp), "")
			var list struct {
				Identities []struct {
					ID string `json:"id"`
				} `json:"identities"`
			}
			b.want(http.StatusOK, http.MethodGet, "/auth/identities", "", &list)
			if len(list.Identities) != 1 {
				t.Fatalf("identities: %+v", list)
			}
			return http.MethodDelete, "/auth/identities/" + list.Identities[0].ID, ""
		}},
		{"API token create", "token.issue", func(*testing.T, *browser, *oidctest.IDP) (string, string, string) {
			return http.MethodPost, "/auth/tokens", `{"name":"script"}`
		}},
		{"API token revoke", "token.revoke", func(_ *testing.T, b *browser, _ *oidctest.IDP) (string, string, string) {
			var made struct {
				ID string `json:"id"`
			}
			b.want(http.StatusCreated, http.MethodPost, "/auth/tokens", `{"name":"script"}`, &made)
			return http.MethodDelete, "/auth/tokens/" + made.ID, ""
		}},
	} {
		for _, lost := range []struct {
			name   string
			change func(t *testing.T, f fixture, userID string)
		}{
			{"no change", nil},
			{"session ended", func(t *testing.T, f fixture, userID string) {
				if _, err := f.sessions.RevokeUser(t.Context(), userID, "", "test"); err != nil {
					t.Error(err)
				}
			}},
			// The flag alone, so the session is still there to be asked about.
			{"account disabled", func(t *testing.T, f fixture, userID string) {
				err := f.db.Tx(t.Context(), "test.disable", func(tx *sqlitedb.Tx) error {
					_, err := tx.ExecContext(t.Context(), `UPDATE users SET disabled = 1 WHERE id = ?`, userID)
					return err
				})
				if err != nil {
					t.Error(err)
				}
			}},
		} {
			t.Run(write.name+"/"+lost.name, func(t *testing.T) {
				f := newFixture(t)
				u, err := f.users.Create(t.Context(), identity.UserInput{Username: "alice", Password: goodPassword, Roles: []rbac.Role{identity.RoleAdmin}})
				if err != nil {
					t.Fatal(err)
				}
				idp := oidctest.New(t)
				users := &changedBeforeWrite{Store: f.store}
				tokens, err := token.NewManager[webapi.TokenScope](token.MustFormat("chronicle", "at"), tokensChangedBeforeWrite{f.store.Tokens(), users})
				if err != nil {
					t.Fatal(err)
				}
				api, err := webapi.New(webapi.Config{
					PublicURL: origin, Users: users, Sessions: f.sessions, RBAC: f.engine,
					Domain: identity.Domain, RecoveryKey: make([]byte, 32), Hasher: f.hasher, Tokens: tokens,
				}, webapi.WithRecorder(f.db.Audit), webapi.WithOIDC(oidc.NewClient(oidc.NewMemoryStore(), oidc.WithNetPolicy(idp.NetPolicy())),
					webapi.SSOProvider{Provider: idp.Provider("porch"), Label: "Porch"}))
				if err != nil {
					t.Fatal(err)
				}
				jar, err := cookiejar.New(nil)
				if err != nil {
					t.Fatal(err)
				}
				b := &browser{t: t, handler: api.Handler(), jar: jar}
				var me struct {
					CSRF string `json:"csrf_token"`
				}
				b.want(http.StatusOK, http.MethodPost, "/auth/login", `{"username":"alice","password":"`+goodPassword+`"}`, &me)
				b.csrf = me.CSRF

				method, path, body := write.prepare(t, b, idp)
				var before account
				users.change = func() {
					before = f.account(t, u.ID)
					if lost.change != nil {
						lost.change(t, f, u.ID)
					}
				}
				w := b.do(method, path, body)

				if users.change != nil {
					t.Fatalf("the write was not reached: %d: %s", w.Code, w.Body)
				}
				after := f.account(t, u.ID)
				if lost.change == nil {
					if w.Code >= http.StatusBadRequest || reflect.DeepEqual(after, before) {
						t.Errorf("the change was not stored: %d: %s", w.Code, w.Body)
					}
					return
				}
				if write.name == "link" {
					// A browser navigation: the refusal is a redirect to the sign-in page.
					loc, err := url.Parse(w.Header().Get("Location"))
					if err != nil || w.Code != http.StatusSeeOther || loc.Query().Get("sso_error") != "failed" {
						t.Errorf("got %d to %v, want the link to fail", w.Code, loc)
					}
					if !errors.Is(users.linked, webapi.ErrAccountChanged) {
						t.Errorf("the store answered %v, want ErrAccountChanged", users.linked)
					}
				} else if w.Code != http.StatusUnauthorized {
					answer, _ := io.ReadAll(w.Body)
					t.Errorf("got %d, want 401: %s", w.Code, answer)
				}
				if !reflect.DeepEqual(after, before) {
					t.Errorf("a refused change was stored:\n%+v\nwas\n%+v", after, before)
				}
				entries, err := f.log.Query(t.Context(), auditchain.Filter{Action: write.action, Outcome: audit.OutcomeFailure})
				if err != nil {
					t.Fatal(err)
				}
				if len(entries) != 1 || entries[0].Event.Reason != "account_changed" || entries[0].Event.Actor.ID != u.ID {
					t.Errorf("audit entries of the refusal: %+v", entries)
				}
			})
		}
	}
}
