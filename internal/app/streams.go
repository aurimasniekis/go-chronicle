package app

import (
	"context"
	"database/sql"
	"net/http"
	"time"

	"github.com/aurimasniekis/go-x/apperr"
	"github.com/aurimasniekis/go-x/auth/rbac"
	"github.com/aurimasniekis/go-x/auth/session"
	"github.com/aurimasniekis/go-x/changefeed"
	"github.com/aurimasniekis/go-x/sqlitedb"
	"github.com/aurimasniekis/go-x/sse"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/aurimasniekis/go-chronicle/internal/agentapi"
	"github.com/aurimasniekis/go-chronicle/internal/clients"
	"github.com/aurimasniekis/go-chronicle/internal/httpapi"
	"github.com/aurimasniekis/go-chronicle/internal/store"
)

// Requests that stay open decide who still has access as writes do: identity's
// Held for people and API tokens, clients' Live for MCP clients.

const (
	// streamRecheck is how often the access of an open stream is read again
	// when nothing else asks for it: it bounds how long an idle stream stays
	// open after its token is revoked or expires.
	streamRecheck = 30 * time.Second
	// accessFresh bounds how long one reading of the access serves the changes
	// of one batch, which a slow client may take long to receive.
	accessFresh = time.Second
)

// listener is one change stream. changefeed calls it from one goroutine.
type listener struct {
	// log is the reader of the change log, which marks what was read as not
	// covered by the last reading of the access.
	changefeed.Querier
	// held returns what the caller holds as it is stored now.
	held func(context.Context) ([]rbac.Permission, error)
	// end ends the stream because of an error of held.
	end func(error)

	have  []rbac.Permission
	read  time.Time // when have was read; zero: read it again
	ended bool
}

// QueryContext reads changes. They are committed by now, so access read after
// this is at least as new as each of them.
func (l *listener) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	l.read = time.Time{}
	return l.Querier.QueryContext(ctx, query, args...)
}

// maySee reports whether the caller may be told of c. When the access cannot be
// read, or has ended, it ends the stream and says no to everything after: a
// later change that was sent would make the client resume behind this one.
func (l *listener) maySee(ctx context.Context, c changefeed.Change) bool {
	// The stream reads changes in batches: once it has ended, the rest is not
	// sent.
	if l.ended || ctx.Err() != nil {
		return false
	}
	if time.Since(l.read) > accessFresh {
		now := time.Now()
		have, err := l.held(ctx)
		if err != nil {
			l.ended = true
			l.end(err)
			return false
		}
		l.have, l.read = have, now
	}
	return httpapi.MaySee(l.have, c.Type)
}

// held returns what the caller of the request of ctx holds, as stored now.
func (a *App) held(ctx context.Context) (have []rbac.Permission, err error) {
	err = a.Store.ReadTx(ctx, "stream.access", func(tx *sqlitedb.Tx) error {
		have, err = a.access.Held(ctx, tx)
		return err
	})
	return have, err
}

// changes serves the change stream: each change the caller may see at the time
// it is sent. A client whose stream ended reconnects and resumes after the last
// change it was sent.
func (a *App) changes() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Nothing starts for a caller whose access cannot be read.
		if _, err := a.held(r.Context()); err != nil {
			_ = apperr.WriteProblem(w, r, err)
			return
		}
		ctx, cancel := context.WithCancel(r.Context())
		defer cancel()
		l := &listener{Querier: a.Store.Read(), held: a.held, end: func(err error) {
			if ctx.Err() == nil && !store.IsRefused(err) {
				a.log.ErrorContext(ctx, "cannot read the access of a change stream's caller: the stream ends", "error", err)
			}
			cancel()
		}}
		changefeed.Handler(l, a.Store.Changes, changefeed.WithFilter(l.maySee), changefeed.WithGuard(a.streamGuard)).
			ServeHTTP(w, r.WithContext(ctx))
	})
}

// streamGuard ends a stream when the access of its caller does, also while no
// change is sent: at once when a session is revoked, else at the next check.
func (a *App) streamGuard(r *http.Request) sse.Guard {
	var revoked <-chan struct{}
	if s, ok := session.FromContext(r.Context()); ok {
		w := a.sessions.Watch(s)
		context.AfterFunc(r.Context(), w.Close)
		revoked = w.C
	}
	return sse.Guard{Signal: revoked, Every: a.recheck, Check: func(ctx context.Context) error {
		_, err := a.held(ctx)
		if store.IsRefused(err) {
			return sse.ErrUnauthenticated
		}
		return err
	}}
}

// endListens ends the listen request of an MCP client, which stays open for
// notifications, once the client or its token stops working.
func (a *App) endListens(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		if method != "subscriptions/listen" {
			return next(ctx, method, req)
		}
		c, ok := agentapi.ClientFrom(ctx)
		if !ok {
			return nil, clients.ErrUnauthenticated
		}
		ctx, cancel := context.WithCancel(ctx)
		defer cancel()
		// Subscribed before the first check, so no change is missed.
		sub := a.Store.Changes.Subscribe(64, changefeed.Topic)
		if !a.live(ctx, c) {
			sub.Close()
			return nil, clients.ErrUnauthenticated
		}
		done := make(chan struct{})
		go func() {
			defer close(done)
			defer sub.Close()
			defer cancel()
			a.watchClient(ctx, c, sub.C())
		}()
		defer func() {
			cancel()
			<-done
		}()
		return next(ctx, method, req)
	}
}

// watchClient returns when ctx ends or c no longer works.
func (a *App) watchClient(ctx context.Context, c clients.Client, changes <-chan changefeed.Change) {
	tick := time.NewTicker(a.recheck)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case change, open := <-changes:
			if !open {
				changes = nil
				continue
			}
			if change.Type != "mcp_client" {
				continue
			}
		case <-tick.C:
		}
		if !a.live(ctx, c) {
			return
		}
	}
}

// live reports whether c and its token work, as stored now. A client whose
// state cannot be read counts as not: it connects again.
func (a *App) live(ctx context.Context, c clients.Client) bool {
	ended, err := a.Clients.Live(ctx, c)
	if err != nil && ctx.Err() == nil {
		a.log.ErrorContext(ctx, "cannot read the access of a listening MCP client: the request ends", "error", err)
	}
	return err == nil && ended == nil
}
