// Package apptest runs the whole server for tests and talks to it like a
// browser or an API client.
package apptest

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	gxconfig "github.com/aurimasniekis/go-x/config"

	"github.com/aurimasniekis/go-x/auth/password"
	"github.com/aurimasniekis/go-x/buildinfo"

	"github.com/aurimasniekis/go-chronicle/internal/app"
	"github.com/aurimasniekis/go-chronicle/internal/config"
)

// Admin credentials of every test server.
const (
	AdminName     = "admin"
	AdminPassword = "correct horse battery staple"
)

// Server is a running server.
type Server struct {
	*app.App
	URL string
	tb  testing.TB

	cfg     config.Config
	options func(*app.Options)
	handler atomic.Pointer[http.Handler]
}

// New starts a server on an empty data directory. It stops with the test. A
// write that names no caller fails the test.
// configure functions change the configuration before the server starts.
func New(tb testing.TB, configure ...func(*config.Config)) *Server {
	tb.Helper()
	return NewWith(tb, nil, configure...)
}

// NewWith is New with options for the app, such as the network policy of a
// local identity provider.
func NewWith(tb testing.TB, options func(*app.Options), configure ...func(*config.Config)) *Server {
	tb.Helper()
	s := &Server{tb: tb, options: options, cfg: config.Config{
		Data:      config.Data{Dir: tb.TempDir()},
		Bootstrap: config.Bootstrap{Username: AdminName, Password: gxconfig.NewSecret(AdminPassword)},
	}}
	for _, c := range configure {
		c(&s.cfg)
	}
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if h := s.handler.Load(); h != nil {
			(*h).ServeHTTP(w, r)
			return
		}
		http.Error(w, "the server is restarting", http.StatusServiceUnavailable)
	}))
	s.cfg.HTTP.ExternalURL = "http://" + srv.Listener.Addr().String()
	if err := s.open(); err != nil {
		srv.Close()
		tb.Fatal(err)
	}
	srv.Start()
	s.URL = srv.URL
	tb.Cleanup(func() {
		srv.CloseClientConnections()
		srv.Close()
		if err := s.Close(); err != nil {
			tb.Error(err)
		}
	})
	return s
}

func (s *Server) open() error {
	cheap := password.OWASPMinimumParams()
	o := app.Options{Info: buildinfo.Info{Version: "test", Commit: "0123abc"}, Log: slog.New(slog.DiscardHandler), PasswordParams: &cheap}
	if s.options != nil {
		s.options(&o)
	}
	a, err := app.New(s.tb.Context(), s.cfg, o)
	if err != nil {
		return err
	}
	s.App = a
	a.Store.Unnamed = func(change string) { s.tb.Errorf("the write %q names no caller", change) }
	h := a.Handler()
	s.handler.Store(&h)
	return nil
}

// For has tb report what goes wrong at the server, such as a subtest of the test
// that started it, until tb ends. The server itself stops with that test.
func (s *Server) For(tb testing.TB) {
	started := s.tb
	s.tb = tb
	tb.Cleanup(func() { s.tb = started })
}

// Restart stops the server and starts it again on the same data, at the same
// address, as an upgrade or a crash and restart would. Callers answered
// meanwhile get 503.
func (s *Server) Restart() {
	s.tb.Helper()
	s.handler.Store(nil)
	if err := s.Close(); err != nil {
		s.tb.Fatal(err)
	}
	if err := s.open(); err != nil {
		s.tb.Fatal(err)
	}
}

// Client is a caller with its own cookies.
type Client struct {
	srv   *Server
	http  *http.Client
	csrf  string
	token string
}

// Reconfigure changes the configuration and restarts the server with it, as
// an operator editing the configuration file would.
func (s *Server) Reconfigure(configure ...func(*config.Config)) {
	s.tb.Helper()
	for _, c := range configure {
		c(&s.cfg)
	}
	s.Restart()
}

// Anonymous returns a caller that is not signed in.
func (s *Server) Anonymous() *Client {
	jar, err := cookiejar.New(nil)
	if err != nil {
		s.tb.Fatal(err)
	}
	return &Client{srv: s, http: &http.Client{Jar: jar}}
}

// WithToken returns a caller that sends an API token.
func (s *Server) WithToken(raw string) *Client {
	return &Client{srv: s, http: &http.Client{}, token: raw}
}

// SignIn returns a signed-in browser.
func (s *Server) SignIn(username, pw string) *Client {
	s.tb.Helper()
	c := s.Anonymous()
	var me struct {
		Authenticated bool   `json:"authenticated"`
		CSRF          string `json:"csrf_token"`
	}
	c.Want(http.StatusOK, "POST", "/api/v1/auth/login", map[string]string{"username": username, "password": pw}, &me)
	if !me.Authenticated || me.CSRF == "" {
		s.tb.Fatalf("sign-in as %s gave %+v", username, me)
	}
	c.csrf = me.CSRF
	return c
}

// Admin returns the signed-in administrator.
func (s *Server) Admin() *Client { s.tb.Helper(); return s.SignIn(AdminName, AdminPassword) }

// NoRedirects returns the same browser, with the same cookies, that answers
// redirects instead of following them, as single sign-on needs.
func (c *Client) NoRedirects() *Client {
	cp := *c
	h := *c.http
	h.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	cp.http = &h
	return &cp
}

// WithoutCSRF returns the same browser without the CSRF token.
func (c *Client) WithoutCSRF() *Client { cp := *c; cp.csrf = ""; return &cp }

// Do sends a request; the caller closes the body.
func (c *Client) Do(ctx context.Context, method, path string, body any, header http.Header) *http.Response {
	c.srv.tb.Helper()
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			c.srv.tb.Fatal(err)
		}
		r = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.srv.URL+path, r)
	if err != nil {
		c.srv.tb.Fatal(err)
	}
	for k, v := range header {
		req.Header[k] = v
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	} else {
		req.Header.Set("Origin", c.srv.URL)
		if c.csrf != "" {
			req.Header.Set("X-CSRF-Token", c.csrf)
		}
	}
	res, err := c.http.Do(req)
	if err != nil {
		c.srv.tb.Fatal(err)
	}
	return res
}

// Want sends a request, requires the status, decodes the answer into out
// unless it is nil and returns the headers.
func (c *Client) Want(status int, method, path string, body, out any, header ...http.Header) http.Header {
	c.srv.tb.Helper()
	var h http.Header
	if len(header) > 0 {
		h = header[0]
	}
	res := c.Do(c.srv.tb.Context(), method, path, body, h)
	defer func() { _ = res.Body.Close() }()
	b, err := io.ReadAll(res.Body)
	if err != nil {
		c.srv.tb.Fatal(err)
	}
	if res.StatusCode != status {
		c.srv.tb.Fatalf("%s %s: got %d, want %d: %s", method, path, res.StatusCode, status, b)
	}
	if out != nil {
		if err := json.Unmarshal(b, out); err != nil {
			c.srv.tb.Fatalf("%s %s: %v in %s", method, path, err, b)
		}
	}
	return res.Header
}
