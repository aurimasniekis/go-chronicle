package httpapi

import (
	"context"
	"net/http"
	"net/url"

	"github.com/aurimasniekis/go-x/apperr"
	"github.com/aurimasniekis/go-x/auth/rbac"
	"github.com/aurimasniekis/go-x/auth/session"
	"github.com/aurimasniekis/go-x/auth/webapi"

	"github.com/aurimasniekis/go-chronicle/internal/connector"
	"github.com/aurimasniekis/go-chronicle/internal/identity"
)

// visibility says which permission shows that a resource of a kind changed.
//
//nolint:gochecknoglobals // read-only definitions
var visibility = map[string]rbac.Permission{
	"user":            identity.UsersManage,
	"settings":        identity.SettingsRead,
	"google_client":   identity.SettingsRead,
	"account":         identity.CalendarsRead,
	"calendar":        identity.CalendarsRead,
	"event":           identity.CalendarsRead,
	"proposal":        identity.ProposalsRead,
	"mcp_client":      identity.ClientsRead,
	"webhook":         identity.PublishingRead,
	"published_event": identity.PublishingRead,
}

// MaySee reports whether a caller who holds have may learn that a resource of
// this kind changed. An unknown kind is visible to nobody.
func MaySee(have []rbac.Permission, kind string) bool {
	perm, ok := visibility[kind]
	return ok && rbac.Covers(have, []rbac.Permission{perm})
}

// sessionOf returns the user and browser session of the caller ("" for API
// tokens).
func sessionOf(ctx context.Context) (userID, sessionID string) {
	p, ok := webapi.PrincipalFrom(ctx)
	if !ok {
		return "", ""
	}
	if s, ok := session.FromContext(ctx); ok {
		return p.UserID, s.ID
	}
	return p.UserID, ""
}

// GoogleCallback finishes connecting a Google account and sends the browser
// to the calendars page, with google_error when it does not connect.
func GoogleCallback(conn *connector.Connector) http.Handler {
	rule := Can(identity.AccountsManage)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		back := func(key, value string) {
			http.Redirect(w, r, "/calendars?"+key+"="+url.QueryEscape(value), http.StatusSeeOther)
		}
		if err := rule.Check(r.Context()); err != nil {
			msg := err.Error()
			if apperr.CodeOf(err) == apperr.CodeUnauthenticated {
				// Shown after signing in, so it speaks of what happened.
				msg = "you were signed out; connect the account again"
			}
			back("google_error", msg)
			return
		}
		if e := q.Get("error"); e != "" {
			back("google_error", e)
			return
		}
		ctx := rule.caller(r.Context())
		uid, sid := sessionOf(ctx)
		acc, err := conn.FinishGoogle(ctx, uid, sid, q.Get("state"), q.Get("code"))
		if err != nil {
			back("google_error", err.Error())
			return
		}
		back("connected", acc.Slug)
	})
}
