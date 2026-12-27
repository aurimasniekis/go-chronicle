package identity

import (
	"context"
	"errors"
	"time"

	"github.com/aurimasniekis/go-x/auth/sqlstore"
	"github.com/aurimasniekis/go-x/auth/token"
	"github.com/aurimasniekis/go-x/auth/webapi"
	"github.com/aurimasniekis/go-x/sqlitedb"

	"github.com/aurimasniekis/go-chronicle/internal/store"
)

// TokenStore keeps people's API tokens. A token a signed-in user creates or
// revokes for themselves is written in one transaction with webapi's check
// that the session is live and the account as the request relied on. Every
// other write goes to the embedded store as it is.
type TokenStore struct {
	sqlstore.TokenStore[webapi.TokenScope]
	users *Store
}

var (
	_ token.TxStore[webapi.TokenScope]   = TokenStore{}
	_ token.TxUpdater[webapi.TokenScope] = TokenStore{}
)

// Tokens returns the store of people's API tokens.
func (st *Store) Tokens() TokenStore {
	return TokenStore{TokenStore: sqlstore.Tokens[webapi.TokenScope](st.db.DB), users: st}
}

// Insert implements token.Store.
func (s TokenStore) Insert(ctx context.Context, r token.Record[webapi.TokenScope], digest []byte) error {
	if _, ok := webapi.ChangeCheckFrom(ctx); !ok {
		return s.TokenStore.Insert(ctx, r, digest)
	}
	return s.users.accountTx(ctx, "token.issue", r.OwnerID, func(tx *sqlitedb.Tx) error { return s.InsertTx(ctx, tx, r, digest) })
}

// Revoke implements token.Store.
func (s TokenStore) Revoke(ctx context.Context, id string, at time.Time) error {
	check, ok := webapi.ChangeCheckFrom(ctx)
	if !ok {
		return s.TokenStore.Revoke(ctx, id, at)
	}
	return s.users.db.Tx(store.ForSignIn(ctx), "token.revoke", func(tx *sqlitedb.Tx) error {
		r, err := s.GetTx(ctx, tx, id)
		if err != nil {
			return err
		}
		if err := runChangeCheck(ctx, tx, check, r.OwnerID); err != nil {
			return err
		}
		return s.RevokeTx(ctx, tx, id, at)
	})
}

// runChangeCheck runs check in tx with the account of userID as stored now.
func runChangeCheck(ctx context.Context, tx *sqlitedb.Tx, check webapi.ChangeCheck, userID string) error {
	// The zero User stands for a missing or disabled account.
	now, err := signIn(ctx, tx, "id = ?", userID)
	if err != nil && !errors.Is(err, webapi.ErrNotFound) {
		return err
	}
	return check(ctx, tx, now)
}
