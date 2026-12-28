package identity

import (
	"context"
	"errors"

	"github.com/aurimasniekis/go-x/apperr"
	"github.com/aurimasniekis/go-x/auth/rbac"
	"github.com/aurimasniekis/go-x/auth/webapi"
	"github.com/aurimasniekis/go-x/sqlitedb"

	"github.com/aurimasniekis/go-chronicle/internal/store"
)

func refused(reason string, code apperr.Code, format string, args ...any) error {
	return &store.Refused{Reason: reason, Answer: apperr.New(code, format, args...)}
}

// Authorize is store.Store.Authorize for people and their API tokens. It
// confirms, as stored in tx, that the caller of the request holds every
// permission in need (see Held).
func (st *Store) Authorize(ctx context.Context, tx *sqlitedb.Tx, need []rbac.Permission) error {
	have, err := st.Held(ctx, tx)
	if err != nil {
		return err
	}
	for _, perm := range need {
		if !rbac.Covers(have, []rbac.Permission{perm}) {
			return refused("permission_missing", apperr.CodeForbidden, "this needs the permission %s", perm)
		}
	}
	return nil
}

// Held returns the permissions of the caller of the request, as stored in tx:
// those of the account's roles, capped by the scope of an API token. It returns
// a *store.Refused when the session or token does not work or the account is
// disabled.
func (st *Store) Held(ctx context.Context, tx *sqlitedb.Tx) ([]rbac.Permission, error) {
	p, signedIn := webapi.PrincipalFrom(ctx)
	check, checked := webapi.CallerCheckFrom(ctx)
	if !signedIn || !checked || p.Limited {
		return nil, refused("not_signed_in", apperr.CodeUnauthenticated, "sign in or send an API token")
	}
	switch err := check(ctx, tx); {
	case errors.Is(err, webapi.ErrSessionEnded) && p.FromToken():
		return nil, refused("token_ended", apperr.CodeUnauthenticated, "the API token is not valid")
	case errors.Is(err, webapi.ErrSessionEnded):
		return nil, refused("session_ended", apperr.CodeUnauthenticated, "the session was renewed or ended; send the request again, and sign in first if asked")
	case err != nil:
		return nil, err
	}
	u, err := getUser(ctx, tx, p.UserID)
	if apperr.CodeOf(err) == apperr.CodeNotFound || err == nil && u.Disabled {
		return nil, refused("account_disabled", apperr.CodeUnauthenticated, "the account is disabled")
	}
	if err != nil {
		return nil, err
	}
	var have []rbac.Permission
	roles := Policy().Roles
	for _, r := range u.Roles {
		have = append(have, roles[r]...)
	}
	if p.FromToken() {
		rec, err := st.Tokens().GetTx(ctx, tx, p.TokenID)
		if err != nil {
			return nil, err
		}
		have = rbac.Cap(have, rec.Scope.Permissions)
	}
	return have, nil
}
