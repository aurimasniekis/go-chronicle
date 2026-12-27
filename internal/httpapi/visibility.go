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
	"github.com/aurimasniekis/go-chronicle/internal/store"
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
// to the calendars page.
func GoogleCallback(conn *connector.Connector) http.Handler {
	return Can(identity.AccountsManage).Guard(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		dest := "/calendars"
		if e := q.Get("error"); e != "" {
			http.Redirect(w, r, dest+"?google_error="+url.QueryEscape(e), http.StatusSeeOther)
			return
		}
		uid, sid := sessionOf(r.Context())
		acc, err := conn.FinishGoogle(r.Context(), uid, sid, q.Get("state"), q.Get("code"))
		if store.IsRefused(err) {
			_ = apperr.WriteProblem(w, r, err)
			return
		}
		if err != nil {
			http.Redirect(w, r, dest+"?google_error="+url.QueryEscape(err.Error()), http.StatusSeeOther)
			return
		}
		http.Redirect(w, r, dest+"?connected="+url.QueryEscape(acc.Slug), http.StatusSeeOther)
	}))
}
