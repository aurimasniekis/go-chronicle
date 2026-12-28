package httpapi

import (
	"context"
	"errors"
	"log/slog"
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
// to the calendars page. When it does not connect, google_error holds a code
// of a fixed list, never text of the request; the web app has the sentences.
func GoogleCallback(conn *connector.Connector, log *slog.Logger) http.Handler {
	rule := Can(identity.AccountsManage)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		back := func(key, value string) {
			http.Redirect(w, r, "/calendars?"+key+"="+url.QueryEscape(value), http.StatusSeeOther)
		}
		fail := func(err error) {
			reason := googleErrorCode(err)
			log.Warn("connecting a Google account failed", "reason", reason, "error", err)
			back("google_error", reason)
		}
		if err := rule.Check(r.Context()); err != nil {
			if apperr.CodeOf(err) == apperr.CodeForbidden {
				back("google_error", "permission_missing")
				return
			}
			back("google_error", "signed_out")
			return
		}
		ctx := rule.caller(r.Context())
		uid, sid := sessionOf(ctx)
		if e := q.Get("error"); e != "" {
			if err := conn.CancelGoogle(ctx, uid, sid, q.Get("state")); err != nil {
				fail(err)
				return
			}
			back("google_error", googleAnswerCode(e))
			return
		}
		acc, err := conn.FinishGoogle(ctx, uid, sid, q.Get("state"), q.Get("code"))
		if err != nil {
			fail(err)
			return
		}
		back("connected", acc.Slug)
	})
}

// googleAnswerCode is the code for the error Google's consent page returned.
func googleAnswerCode(e string) string {
	switch e {
	case "access_denied":
		return "denied"
	case "admin_policy_enforced", "org_internal":
		return "blocked"
	case "server_error", "temporarily_unavailable":
		return "unavailable"
	}
	return "failed"
}

// googleErrorCode is the code for a failure of Chronicle's own.
func googleErrorCode(err error) string {
	var refused *store.Refused
	var failure *connector.GoogleError
	switch {
	case errors.As(err, &refused):
		switch refused.Reason {
		case "session_ended", "account_disabled", "permission_missing":
			return refused.Reason
		}
	case errors.As(err, &failure):
		return failure.Code
	}
	return "failed"
}
