// Package app wires the server together.
package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"github.com/aurimasniekis/go-x/sqlitedb"
	"log/slog"
	"net/http"
	"net/netip"
	"os"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/aurimasniekis/go-x/apperr"
	"github.com/aurimasniekis/go-x/audit"
	"github.com/aurimasniekis/go-x/auth/oidc"
	"github.com/aurimasniekis/go-x/auth/password"
	"github.com/aurimasniekis/go-x/auth/rbac"
	"github.com/aurimasniekis/go-x/auth/session"
	"github.com/aurimasniekis/go-x/auth/sqlstore"
	"github.com/aurimasniekis/go-x/auth/token"
	"github.com/aurimasniekis/go-x/auth/webapi"
	"github.com/aurimasniekis/go-x/buildinfo"
	"github.com/aurimasniekis/go-x/changefeed"
	"github.com/aurimasniekis/go-x/health"
	"github.com/aurimasniekis/go-x/httpmw"
	"github.com/aurimasniekis/go-x/httpserver"
	"github.com/aurimasniekis/go-x/jobs"
	"github.com/aurimasniekis/go-x/keyring"
	"github.com/aurimasniekis/go-x/metrics"
	"github.com/aurimasniekis/go-x/outbox"
	"github.com/aurimasniekis/go-x/ratelimit"
	"github.com/aurimasniekis/go-x/sse"

	"github.com/aurimasniekis/go-chronicle/internal/agenda"
	"github.com/aurimasniekis/go-chronicle/internal/catalog"
	"github.com/aurimasniekis/go-chronicle/internal/clients"
	"github.com/aurimasniekis/go-chronicle/internal/config"
	"github.com/aurimasniekis/go-chronicle/internal/connector"
	"github.com/aurimasniekis/go-chronicle/internal/eventstore"
	"github.com/aurimasniekis/go-chronicle/internal/httpapi"
	"github.com/aurimasniekis/go-chronicle/internal/identity"
	"github.com/aurimasniekis/go-chronicle/internal/proposals"
	"github.com/aurimasniekis/go-chronicle/internal/publish"
	"github.com/aurimasniekis/go-chronicle/internal/push"
	"github.com/aurimasniekis/go-chronicle/internal/settings"
	"github.com/aurimasniekis/go-chronicle/internal/store"
	"github.com/aurimasniekis/go-chronicle/internal/syncer"
	"github.com/aurimasniekis/go-chronicle/internal/terralink"
	"github.com/aurimasniekis/go-chronicle/internal/webui"
)

const (
	maxBody         = 4 << 20
	minFreeBytes    = 512 << 20
	housekeeping    = time.Hour
	sweepEvery      = 10 * time.Second
	changesKept     = 50_000
	sessionLifetime = 30 * 24 * time.Hour
	sessionIdle     = 7 * 24 * time.Hour
)

// App is the wired server.
type App struct {
	Store     *store.Store
	Users     *identity.Users
	Catalog   *catalog.Catalog
	Connector *connector.Connector
	Events    *eventstore.Store
	Agenda    *agenda.Agenda
	Publisher *publish.Publisher
	Pulse     *publish.Pulse
	Relay     *outbox.Relay
	Webhooks  *publish.Webhooks
	Notifier  *publish.Notifier
	Syncer    *syncer.Syncer
	// Push keeps Google watch channels open (push notifications).
	Push      *push.Service
	Proposals *proposals.Service
	Clients   *clients.Service
	// API gives the OpenAPI document; AgentAPI the agent API's.
	API      huma.API
	AgentAPI huma.API

	cfg        config.Config
	log        *slog.Logger
	sessions   *session.Manager
	auth       *webapi.API
	health     *health.Checker
	metrics    *metrics.Metrics
	handler    http.Handler
	management http.Handler
}

// Options tune New for tests.
type Options struct {
	Info buildinfo.Info
	Log  *slog.Logger
	// PasswordParams replaces the cost of password hashing.
	PasswordParams *password.Params
	// OIDC adds options to the single sign-on client, after Chronicle's own;
	// tests give the network policy of a local identity provider here.
	OIDC []oidc.Option
	// Connector changes the connector before any service uses it; tests
	// point it at a fake Google here.
	Connector func(*connector.Connector)
}

// New opens the database and wires every service. Close releases it.
func New(ctx context.Context, cfg config.Config, o Options) (*App, error) {
	kek, err := masterKey(cfg, o.Log)
	if err != nil {
		return nil, err
	}
	st, err := store.Open(ctx, cfg.DatabasePath(), kek, o.Log)
	if err != nil {
		return nil, err
	}
	pulseCreds, pulseCA, err := cfg.Pulse.Resolve()
	if err != nil {
		return nil, err
	}
	pulseOv, err := settings.NewPulseOverrides(cfg.Pulse.URL, pulseCreds, pulseCA, cfg.Pulse.Prefix)
	if err != nil {
		return nil, err
	}
	googleClients := make([]settings.GoogleClientOverride, 0, len(cfg.Google.Clients))
	for _, c := range cfg.Google.Clients {
		googleClients = append(googleClients, settings.GoogleClientOverride{Name: c.Name, Label: strings.TrimSpace(c.Label),
			ClientID: strings.TrimSpace(c.ClientID), ClientSecret: strings.TrimSpace(c.ClientSecret.Value())})
	}
	settings.SetOverrides(st, settings.Overrides{
		Google:        settings.GoogleOverrides{ClientID: strings.TrimSpace(cfg.Google.ClientID), ClientSecret: strings.TrimSpace(cfg.Google.ClientSecret.Value())},
		GoogleClients: googleClients,
		Pulse:         pulseOv,
	})
	for _, c := range cfg.Google.Clients {
		o.Log.Info("google client from the configuration", "client", c.Name)
	}
	warnGoogleClients(ctx, st, o.Log)
	a := &App{Store: st, cfg: cfg, log: o.Log}
	a.Catalog = catalog.New(st)
	a.Connector = connector.New(st, a.Catalog, cfg.PublicURL(), o.Log)
	if o.Connector != nil {
		o.Connector(a.Connector)
	}
	a.Publisher = publish.NewPublisher(st, o.Log)
	a.Events = eventstore.New(st, a.Publisher, o.Log)
	a.Agenda = agenda.New(st)
	a.Pulse = publish.NewPulse(st, o.Log)
	if a.Relay, err = outbox.NewRelay(st.Write(), a.Pulse, outbox.WithLogger(o.Log), outbox.WithMaxAge(7*24*time.Hour)); err != nil {
		return nil, errors.Join(err, st.Close())
	}
	a.Publisher.SetRelay(a.Relay)
	a.Pulse.SetRelay(a.Relay)
	a.Webhooks = publish.NewWebhooks(st, a.Publisher)
	a.Notifier = publish.NewNotifier(st, a.Catalog, a.Publisher, o.Log)
	a.Syncer = syncer.New(st, a.Catalog, a.Connector, a.Events, a.Publisher, o.Log)
	a.Push = push.New(st, a.Catalog, cfg.PublicURL(), o.Log)
	a.Push.Provider, a.Push.Synced = a.Connector.Provider, a.Syncer.Wake
	a.Catalog.Changed = func(accountID string) { a.Connector.Invalidate(accountID); a.Syncer.Wake(); a.Push.Wake() }
	if a.Clients, err = clients.New(st, a.Catalog); err != nil {
		return nil, errors.Join(err, st.Close())
	}
	a.Proposals = proposals.New(st, a.Catalog, a.Clients, a.Connector, a.Events, a.Agenda, a.Publisher, o.Log)
	a.Proposals.Window = func() eventstore.Window {
		cfg, _ := settings.Get[settings.Sync](context.Background(), st.Read())
		return syncer.Window(cfg, time.Now())
	}
	public := strings.TrimSuffix(cfg.PublicURL(), "/")
	a.Proposals.URL = func(id string) string { return public + "/?proposal=" + id }
	if err := a.wire(ctx, o); err != nil {
		return nil, errors.Join(err, st.Close())
	}
	return a, nil
}

func masterKey(cfg config.Config, log *slog.Logger) (keyring.KeyWrapper, error) {
	var key []byte
	var err error
	if cfg.Secrets.MasterKey.IsSet() {
		key, err = keyring.ParseKEK(cfg.Secrets.MasterKey.Value())
	} else {
		path := cfg.MasterKeyPath()
		_, missing := os.Stat(path)
		if key, err = keyring.DevKEKFile(path); err == nil {
			msg := "the master key is kept next to the data it protects; set secrets.master_key to keep it elsewhere"
			if missing != nil {
				msg = "created a master key; back it up, stored secrets cannot be read without it"
			}
			log.Warn(msg, "path", path)
		}
	}
	if err != nil {
		return nil, fmt.Errorf("master key: %w", err)
	}
	return keyring.NewLocalWrapper(key)
}

func (a *App) wire(ctx context.Context, o Options) error {
	var opts []password.Option
	if o.PasswordParams != nil {
		opts = append(opts, password.WithParams(*o.PasswordParams))
	}
	hasher, err := password.New(opts...)
	if err != nil {
		return err
	}
	a.sessions, err = session.NewManager(sqlstore.Sessions(a.Store.DB),
		session.WithNamespace("chronicle"), session.WithHasher(a.Store.Keys.Hasher(store.KeySession)),
		session.WithAbsolute(sessionLifetime), session.WithIdle(sessionIdle),
		session.WithRevocations(session.NewRevocations()))
	if err != nil {
		return err
	}
	users := identity.NewStore(a.Store)
	users.JITRole = rbac.Role(a.cfg.Auth.OIDC.Role())
	a.Store.Authorize = users.Authorize
	tokens, err := token.NewManager[webapi.TokenScope](token.MustFormat("chronicle", "at"), users.Tokens(),
		token.WithHasher(a.Store.Keys.Hasher(store.KeyAPIToken)))
	if err != nil {
		return err
	}
	engine, err := rbac.New(ctx, identity.Policy(), users, rbac.WithLogger(a.log))
	if err != nil {
		return err
	}
	a.Users = identity.NewUsers(users, hasher, a.sessions, tokens, engine, a.Clients, a.Webhooks)
	if err := a.bootstrap(ctx); err != nil {
		return err
	}
	recovery, err := a.Store.Keys.MAC(store.KeyRecovery, []byte("recovery-codes"))
	if err != nil {
		return err
	}
	authOpts := []webapi.Option{
		webapi.WithPrefix(httpapi.Prefix + "/auth"), webapi.WithIssuer("Chronicle"), webapi.WithLogger(a.log),
		webapi.WithRecorder(a.Store.Audit), webapi.WithSealer(a.Store.Keys.Sealer(store.KeyTOTP)),
		webapi.WithThrottle(ratelimit.NewBackoff(sqlstore.Backoff(a.Store.DB))),
		webapi.WithCookie(session.Cookie{Name: "chronicle_session", Secure: strings.HasPrefix(a.cfg.PublicURL(), "https://"), MaxAge: sessionLifetime}),
		webapi.WithClientIP(func(r *http.Request) netip.Addr { return httpmw.ClientIPFrom(r.Context()) }),
		webapi.WithLoopbackAlias(true),
		webapi.WithSSOPaths("/", "/sign-in"),
	}
	sso, err := a.ssoOptions(o.OIDC)
	if err != nil {
		return err
	}
	a.auth, err = webapi.New(webapi.Config{
		PublicURL: a.cfg.PublicURL(), Users: users, Sessions: a.sessions, RBAC: engine, Domain: identity.Domain,
		RecoveryKey: recovery, Hasher: hasher, Tokens: tokens,
	}, append(authOpts, sso...)...)
	if err != nil {
		return err
	}
	a.health = health.New(health.WithLogger(a.log))
	a.health.MustAdd(
		health.Check{Name: "database", Required: true, Func: a.Store.Read().PingContext},
		health.DirWritable("data", a.cfg.Data.Dir),
		health.DiskSpace("disk", a.cfg.Data.Dir, minFreeBytes, 2),
		// Optional: calendars work without Pulse; events wait in the outbox.
		health.Check{Name: "pulse", Func: func(ctx context.Context) error {
			if st := a.Pulse.Status(ctx); st.State == publish.PulseError {
				return errors.New(st.State + ": " + st.Error)
			}
			return nil
		}},
	)
	a.metrics, err = metrics.New("chronicle", metrics.WithLogger(a.log),
		// Without this the gauge reads the toolchain's build info, which has no -ldflags version and, in a
		// container build without .git, no revision: version="dev", revision="unknown".
		metrics.WithBuildInfo(metrics.BuildInfo{Version: o.Info.Version, Revision: o.Info.Commit}))
	if err != nil {
		return err
	}
	if err := a.metrics.RegisterStoreSizes(a.Store.Sizes); err != nil {
		return err
	}
	if err := a.metrics.Register(store.NewCollector(a.Store, a.metrics.Namespace(), a.log)); err != nil {
		return err
	}
	return a.routes(o.Info)
}

// bootstrap creates the first administrator from the configuration.
func (a *App) bootstrap(ctx context.Context) error {
	any, err := a.Users.Any(ctx)
	if err != nil || any {
		return err
	}
	if !a.cfg.Bootstrap.Password.IsSet() {
		a.log.Warn("no user exists; set bootstrap.password or run: chronicle create-admin")
		return nil
	}
	u, err := a.Users.Create(System(ctx, "bootstrap"), identity.UserInput{
		Username: a.cfg.Bootstrap.Username, Roles: []rbac.Role{identity.RoleAdmin}, Password: a.cfg.Bootstrap.Password.Value(),
	})
	if err != nil {
		return fmt.Errorf("create first administrator: %w", err)
	}
	a.log.Info("created the first administrator", "username", u.Username)
	return nil
}

// URL is where browsers reach the server.
func (a *App) URL() string { return a.cfg.PublicURL() }

// Log is the server's logger.
func (a *App) Log() *slog.Logger { return a.log }

// System returns ctx with Chronicle itself as the audit actor, whose writes are
// the server's own work.
func System(ctx context.Context, name string) context.Context {
	return store.OwnWork(store.WithActor(ctx, audit.Actor{Kind: "system", ID: name, Name: name}))
}

func (a *App) routes(info buildinfo.Info) error {
	proxies, err := httpmw.ParsePrefixes(a.cfg.HTTP.TrustedProxies...)
	if err != nil {
		return fmt.Errorf("http.trusted_proxies: %w", err)
	}
	ops := &httpapi.Operations{}
	httpapi.AddUsers(ops, a.Users)
	httpapi.AddSettings(ops, a.Store, httpapi.SettingsHooks{
		Providers: func() { a.Connector.InvalidateAll(); a.Push.Wake() }, Pulse: a.Pulse.Reconfigured, Sync: a.Syncer.Wake,
	})
	httpapi.AddCalendars(ops, httpapi.Calendars{Store: a.Store, Catalog: a.Catalog, Connector: a.Connector, Syncer: a.Syncer,
		Agenda: a.Agenda, Publisher: a.Publisher})
	httpapi.AddPublishing(ops, httpapi.Publishing{Store: a.Store, Pulse: a.Pulse, Webhooks: a.Webhooks})
	httpapi.AddProposals(ops, httpapi.Proposals{Proposals: a.Proposals, Clients: a.Clients})
	httpapi.AddClients(ops, httpapi.Proposals{Proposals: a.Proposals, Clients: a.Clients})
	httpapi.AddSystem(ops, info, a.health, a.Store.Chain)
	httpapi.AddSSODocs(ops)

	api := http.NewServeMux()
	a.API = ops.Mount(api, info.Version)
	api.Handle("GET "+httpapi.Prefix+"/changes", httpapi.SignedIn().Guard(changefeed.Handler(a.Store.Read(), a.Store.Changes,
		changefeed.WithFilter(func(ctx context.Context, c changefeed.Change) bool { return httpapi.MaySee(ctx, c.Type) }),
		changefeed.WithGuard(a.streamGuard))))
	api.Handle("GET "+connector.CallbackPath, httpapi.GoogleCallback(a.Connector))

	authed := a.authenticate(api)

	link, err := terralink.New(terralink.Services{
		Store: a.Store, Catalog: a.Catalog, Clients: a.Clients, Webhooks: a.Webhooks, Publisher: a.Publisher, Log: a.log,
		Hooks: terralink.Hooks{Calendars: func() { a.Syncer.Wake(); a.Push.Wake() }, Providers: func() { a.Connector.InvalidateAll(); a.Push.Wake() },
			Pulse: a.Pulse.Reconfigured, Sync: a.Syncer.Wake},
	})
	if err != nil {
		return err
	}
	linkH, err := terralink.Handler(link, a.log)
	if err != nil {
		return err
	}
	// Terraform sends a token and no cookies: without one the Link answers
	// in its own protocol, not with the browser's sign-in checks.
	bearer := a.auth.Bearer()(withActor(linkH))
	linkOpen := linkH
	linkH = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "" {
			linkOpen.ServeHTTP(w, r)
			return
		}
		bearer.ServeHTTP(w, r)
	})

	ui, err := webui.Handler("/api", terralink.Prefix, "/.well-known", "/mcp", "/agent", "/hooks")
	if err != nil {
		return err
	}
	mux := http.NewServeMux()
	mux.Handle(a.auth.Prefix()+"/", a.auth.Handler())
	mux.Handle(httpapi.Prefix+"/", authed)
	mux.Handle(terralink.Prefix+"/", linkH)
	mux.Handle("GET "+terralink.Discovery, linkH)
	// Google's notifications carry no session: the channel token is checked.
	mux.Handle(push.Path, a.Push.Handler())
	mux.Handle("GET /healthz", a.health.Liveness())
	mux.Handle("GET /readyz", a.health.Readiness())
	mux.Handle("GET /metrics", a.authenticate(httpapi.Can(identity.SettingsRead).Guard(a.metrics.Handler())))
	if err := a.mountAgents(mux, info.Version); err != nil {
		return err
	}
	mux.Handle("/", ui)

	a.management = a.managementHandler(proxies)

	a.handler = httpmw.Chain(
		httpmw.RequestID(httpmw.RequestIDConfig{}),
		httpmw.Resolver{Trusted: proxies}.Middleware,
		httpmw.AccessLog(httpmw.AccessLogConfig{Logger: a.log}),
		a.metrics.HTTPMiddleware,
		httpmw.Recover(a.log, nil),
		httpmw.SecurityHeaders(httpmw.SecurityConfig{CSP: func(*http.Request, string) string { return "" }}), // the UI sends its own
		httpmw.NoStore("/api"),
		httpmw.WriteProgress(),
		limitBody,
		a.auditMeta,
	)(mux)
	return nil
}

// managementHandler serves /metrics (without authentication), /healthz and
// /readyz on the management listener. Its requests are logged at debug level,
// so probes and scrapes do not fill the log.
func (a *App) managementHandler(proxies []netip.Prefix) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("GET /healthz", a.health.Liveness())
	mux.Handle("GET /readyz", a.health.Readiness())
	mux.Handle("GET /metrics", a.metrics.Handler())
	return httpmw.Chain(
		httpmw.RequestID(httpmw.RequestIDConfig{}),
		httpmw.Resolver{Trusted: proxies}.Middleware,
		httpmw.AccessLog(httpmw.AccessLogConfig{Logger: a.log, Level: func(rec *httpmw.Record) slog.Level {
			if l := httpmw.DefaultLevel(rec); l != slog.LevelInfo {
				return l
			}
			return slog.LevelDebug
		}}),
		httpmw.Recover(a.log, nil),
	)(mux)
}

// limitBody caps request bodies.
func limitBody(next http.Handler) http.Handler { return httpmw.LimitBody(maxBody, nil)(next) }

// authenticate uses the API token when one is sent and the session otherwise,
// and makes the caller the audit actor.
func (a *App) authenticate(next http.Handler) http.Handler {
	next = withActor(next)
	browser, bearer := a.auth.Browser()(next), a.auth.Bearer()(next)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			bearer.ServeHTTP(w, r)
			return
		}
		browser.ServeHTTP(w, r)
	})
}

func withActor(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if p, ok := webapi.PrincipalFrom(r.Context()); ok {
			actor := audit.Actor{Kind: audit.KindUser, ID: p.UserID, Name: p.Username}
			if p.FromToken() {
				actor.Via = "token " + p.TokenID
			}
			r = r.WithContext(store.WithActor(r.Context(), actor))
		}
		next.ServeHTTP(w, r)
	})
}

func (a *App) auditMeta(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(w, r.WithContext(audit.WithMeta(r.Context(), audit.Meta{
			RequestID: httpmw.RequestIDFrom(r.Context()), IP: httpmw.ClientIPFrom(r.Context()), UserAgent: r.UserAgent(), Via: "http",
		})))
	})
}

// streamGuard ends a stream when its session does or the server stops.
func (a *App) streamGuard(r *http.Request) sse.Guard {
	s, ok := session.FromContext(r.Context())
	if !ok { // an API token: checked again when the client reconnects
		return sse.Guard{}
	}
	w := a.sessions.Watch(s)
	context.AfterFunc(r.Context(), w.Close)
	return sse.Guard{Signal: w.C, Every: time.Minute, Check: func(ctx context.Context) error {
		list, err := a.sessions.List(ctx, s.UserID)
		if err != nil {
			return err
		}
		for _, cur := range list {
			if cur.ID == s.ID {
				return nil
			}
		}
		return sse.ErrUnauthenticated
	}}
}

// Handler is the whole HTTP application.
func (a *App) Handler() http.Handler { return a.handler }

// ManagementHandler serves /metrics, /healthz and /readyz without
// authentication; Run mounts it on http.management_listen.
func (a *App) ManagementHandler() http.Handler { return a.management }

// Run serves until ctx ends, then drains.
func (a *App) Run(ctx context.Context) error {
	cfg := httpserver.Config{Addr: a.cfg.HTTP.Listen, Logger: a.log}
	if a.cfg.HTTP.TLSCert != "" {
		cert, err := httpserver.NewCertReloader(a.cfg.HTTP.TLSCert, a.cfg.HTTP.TLSKey, httpserver.WithCertLogger(a.log))
		if err != nil {
			return err
		}
		cfg.TLS = cert.TLSConfig()
	}
	group := &httpserver.Group{Logger: a.log}
	group.Add("api", httpserver.New(a.handler, cfg))
	if a.cfg.HTTP.ManagementListen != "" {
		group.Add("management", httpserver.New(a.management, httpserver.Config{Addr: a.cfg.HTTP.ManagementListen, Logger: a.log}))
	}
	if err := group.Listen(ctx); err != nil {
		return err
	}
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	go func() {
		_ = jobs.Periodic(ctx, "housekeeping", housekeeping, a.housekeeping, jobs.PeriodicLogger(a.log))
	}()
	go func() { _ = jobs.Periodic(ctx, "retention", 10*time.Minute, a.Retain, jobs.PeriodicLogger(a.log)) }()
	go func() { _ = a.Relay.Run(ctx) }()
	go a.Webhooks.Run(ctx)
	go a.Notifier.Run(ctx)
	go a.Users.Run(ctx, a.log)
	go a.Syncer.Run(ctx)
	go a.Push.Run(ctx)
	go func() { _ = a.Proposals.Run(ctx) }()
	a.health.MarkReady()
	if a.cfg.HTTP.ManagementListen != "" {
		a.log.Info("management listener is ready", "listen", group.Addr("management").String())
	}
	a.log.Info("chronicle is ready", "url", a.cfg.PublicURL(), "listen", group.Addr("api").String())
	context.AfterFunc(ctx, a.health.MarkStopping)
	return group.Run(ctx)
}

func (a *App) housekeeping(ctx context.Context) error {
	_, err := sqlstore.Purge(ctx, a.Store.DB, time.Now(), sqlstore.PurgeOptions{})
	latest, lerr := changefeed.Latest(ctx, a.Store.Read())
	if lerr == nil && latest > changesKept {
		_, lerr = changefeed.Prune(ctx, a.Store.Write(), latest-changesKept)
	}
	return errors.Join(err, lerr)
}

// Retain removes what retention says is due (every 10 minutes), as the server's
// own work.
func (a *App) Retain(ctx context.Context) error {
	ctx = store.OwnWork(ctx)
	keep, err := settings.Get[settings.Retention](ctx, a.Store.Read())
	if err != nil {
		return err
	}
	now := time.Now()
	days := func(n int) int64 { return now.AddDate(0, 0, -n).UnixMilli() }
	var errs []error
	exec := func(cond bool, q string, args ...any) {
		if cond {
			if err := a.Store.Exec(ctx, "retention", q, args...); err != nil {
				errs = append(errs, err)
			}
		}
	}
	exec(keep.ProposalsDays > 0, `DELETE FROM proposals WHERE status NOT IN ('pending', 'approved', 'applying') AND updated_at < ?`, days(keep.ProposalsDays))
	exec(keep.DeliveriesDays > 0, `DELETE FROM webhook_deliveries WHERE status IN ('succeeded', 'dead') AND created_at < ?`, days(keep.DeliveriesDays))
	exec(keep.DeliveriesDays > 0, `DELETE FROM published_events WHERE created_at < ?`, days(keep.DeliveriesDays))
	exec(keep.RequestsDays > 0, `DELETE FROM mcp_requests WHERE at < ?`, days(keep.RequestsDays))
	exec(true, `DELETE FROM notifications WHERE status != 'pending' AND created_at < ?`, days(7))
	exec(true, `DELETE FROM idempotency_records WHERE created_at < ?`, days(7))
	if keep.DeliveriesDays > 0 {
		if _, err := a.Relay.Purge(ctx, time.Duration(keep.DeliveriesDays)*24*time.Hour); err != nil {
			errs = append(errs, err)
		}
	}
	if keep.AuditDays > 0 {
		// A prefix cut of the chain: what remains still verifies.
		if _, err := a.Store.Chain.Prune(ctx, now.AddDate(0, 0, -keep.AuditDays)); err != nil {
			errs = append(errs, err)
		}
	}
	if keep.DeletedDays > 0 {
		// The copy of a calendar that is no longer synchronized goes; turned on
		// again, it starts over with a first synchronization (which publishes nothing).
		err := a.Store.Tx(ctx, "retention.unsynced", func(tx *sqlitedb.Tx) error {
			rows, err := tx.QueryContext(ctx, `SELECT c.id FROM calendars c JOIN calendar_sync_state s ON s.calendar_id = c.id
				WHERE (c.sync_enabled = 0 OR c.removed = 1) AND MAX(s.last_sync_at, s.last_attempt_at) < ?
				AND EXISTS (SELECT 1 FROM calendar_objects o WHERE o.calendar_id = c.id)`, days(keep.DeletedDays))
			ids, err := store.Collect(rows, err, func(r *sql.Rows) (string, error) {
				var id string
				return id, r.Scan(&id)
			})
			if err != nil {
				return err
			}
			for _, id := range ids {
				if _, err := tx.ExecContext(ctx, `DELETE FROM calendar_objects WHERE calendar_id = ?`, id); err != nil {
					return err
				}
				if _, err := tx.ExecContext(ctx, `UPDATE calendar_sync_state SET sync_token = '', ctag = '', initial_done = 0, events_count = 0,
					last_full_sync_at = 0 WHERE calendar_id = ?`, id); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// Close releases the database.
func (a *App) Close() error {
	a.Pulse.Close()
	return a.Store.Close()
}

// ErrNoTerminal is returned when a password is needed but cannot be asked for.
var ErrNoTerminal = apperr.New(apperr.CodeInvalid, "no password given")

// warnGoogleClients logs what the configuration's Google clients do to the
// stored ones and to accounts: stored clients it hides, stored clients with
// the client_id of another client, and accounts of clients that are gone
// (they need a new sign-in). A failed check is logged too, never fatal.
func warnGoogleClients(ctx context.Context, st *store.Store, log *slog.Logger) {
	if shadowed, err := settings.ShadowedGoogleClients(ctx, st); err != nil {
		log.Warn("checking the stored Google clients against the configuration failed", "error", err)
	} else if len(shadowed) > 0 {
		log.Warn("google.clients in the configuration hide clients of the same name stored in the database", "clients", shadowed)
	}
	if clashes, err := settings.GoogleClientIDClashes(ctx, st); err != nil {
		log.Warn("checking the Google client IDs failed", "error", err)
	} else {
		for _, c := range clashes {
			log.Warn("two Google clients have the same client_id; give each Google client one name", "clash", c)
		}
	}
	if gone, err := settings.OrphanedGoogleClients(ctx, st); err != nil {
		log.Warn("checking the accounts' Google clients failed", "error", err)
	} else {
		for name, n := range gone {
			log.Warn("accounts were connected with a Google client that is not configured any more; they need a new sign-in", "client", name, "accounts", n)
		}
	}
}
