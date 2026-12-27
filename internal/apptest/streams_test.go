package apptest_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/aurimasniekis/go-x/sqlitedb"

	"github.com/aurimasniekis/go-chronicle/internal/app"
	"github.com/aurimasniekis/go-chronicle/internal/apptest"
	"github.com/aurimasniekis/go-chronicle/internal/store"
)

// recheckNever leaves a stream only what ends it at once.
const recheckNever = time.Hour

func streamServer(t *testing.T, recheck time.Duration) *desk {
	t.Helper()
	d := &desk{t: t}
	d.Server = apptest.NewWith(t, func(o *app.Options) { o.StreamRecheck = recheck })
	d.admin = d.Admin()
	return d
}

// notify records changes of a kind, one for each id, in one transaction.
func notify(t *testing.T, s *apptest.Server, kind string, ids ...string) {
	t.Helper()
	ctx := app.System(t.Context(), "test")
	err := s.Store.Tx(ctx, "test.changes", func(tx *sqlitedb.Tx) error {
		for _, id := range ids {
			if err := s.Store.Notify(ctx, tx, store.Change{Kind: kind, Action: "update", ID: id}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// open is a request that stays open.
type open struct {
	t *testing.T
	// lines are those of the answer; closed when it ends.
	lines chan string
	// last is the number of the last change received.
	last string
}

func readOpen(t *testing.T, res *http.Response) *open {
	t.Helper()
	o := &open{t: t, lines: make(chan string, 1000)}
	t.Cleanup(func() { _ = res.Body.Close() })
	go func() {
		defer close(o.lines)
		for sc := bufio.NewScanner(res.Body); sc.Scan(); {
			o.lines <- sc.Text()
		}
	}()
	return o
}

// next returns the data of the next event of one of the names, and false when
// the request ends instead.
func (o *open) next(names ...string) (string, bool) {
	o.t.Helper()
	var name, id string
	deadline := time.After(20 * time.Second)
	for {
		select {
		case line, more := <-o.lines:
			if !more {
				return "", false
			}
			field, value, _ := strings.Cut(line, ": ")
			switch field {
			case "event":
				name = value
			case "id":
				id = value
			case "data":
				if name == "change" {
					o.last = id
				}
				if slices.Contains(names, name) {
					return value, true
				}
			}
		case <-deadline:
			o.t.Fatalf("no %v and no end", names)
		}
	}
}

// changes opens the change stream of c, after the change with the number after
// or, when empty, live.
func changes(t *testing.T, c *apptest.Client, after string) *open {
	t.Helper()
	q := "live=1"
	if after != "" {
		q = "after=" + after
	}
	res := c.Do(t.Context(), http.MethodGet, "/api/v1/changes?"+q, nil, nil)
	if res.StatusCode != http.StatusOK {
		_ = res.Body.Close()
		t.Fatalf("change stream: %d", res.StatusCode)
	}
	o := readOpen(t, res)
	if after == "" {
		if _, ok := o.next("position"); !ok {
			t.Fatal("no position")
		}
	}
	return o
}

// sends requires that the next changes of the stream are those with ids, but
// for the changes of accounts and tokens that the test itself makes.
func (o *open) sends(ids ...string) {
	o.t.Helper()
	for _, want := range ids {
		for {
			data, ok := o.next("change")
			if !ok {
				o.t.Fatalf("the stream ended before %q", want)
			}
			var c struct {
				ID string `json:"id"`
			}
			if err := json.Unmarshal([]byte(data), &c); err != nil {
				o.t.Fatal(err)
			}
			if !strings.HasPrefix(c.ID, "probe-") {
				continue
			}
			if c.ID != want {
				o.t.Fatalf("got change %q, want %q", c.ID, want)
			}
			break
		}
	}
}

// ends requires that the stream ends without sending another probe.
func (o *open) ends() {
	o.t.Helper()
	for {
		data, ok := o.next("change")
		if !ok {
			return
		}
		if strings.Contains(data, "probe-") {
			o.t.Fatalf("sent %s", data)
		}
	}
}

// member is an administrator with a session and an API token.
type member struct {
	caller
	name, tokenID, path string
}

func (d *desk) member() member {
	d.t.Helper()
	c := d.caller()
	var list []struct {
		ID string `json:"id"`
	}
	c.browser.Want(http.StatusOK, "GET", "/api/v1/auth/tokens", nil, &list)
	var u struct {
		Username string `json:"username"`
	}
	p := "/api/v1/users/" + c.id
	d.admin.Want(http.StatusOK, "GET", p, nil, &u)
	return member{c, u.Username, list[0].ID, p}
}

// setUser changes the account of m as the administrator does.
func (d *desk) setUser(m member, fields map[string]any) {
	d.t.Helper()
	body := map[string]any{"username": m.name, "roles": []string{"admin"}}
	for k, v := range fields {
		body[k] = v
	}
	d.admin.Want(http.StatusOK, "PUT", m.path, body, nil, d.etag(m.path))
}

func TestChangeStreamEndsWithAccess(t *testing.T) {
	type end struct {
		name string
		// signedIn and token say whose streams end.
		signedIn, token bool
		// idle ends the stream with no change to send, at the next check.
		idle bool
		end  func(*desk, member)
	}
	for _, e := range []end{
		{"signed out", true, false, false, func(_ *desk, m member) {
			m.browser.Want(http.StatusNoContent, "POST", "/api/v1/auth/logout", nil, nil)
		}},
		{"password reset by an administrator", true, true, false, func(d *desk, m member) {
			d.setUser(m, map[string]any{"password": "another long password here"})
		}},
		{"account disabled", true, true, false, func(d *desk, m member) { d.setUser(m, map[string]any{"disabled": true}) }},
		{"account deleted", true, true, false, func(d *desk, m member) {
			d.admin.Want(http.StatusNoContent, "DELETE", m.path, nil, nil, d.etag(m.path))
		}},
		{"token revoked", false, true, true, func(_ *desk, m member) {
			m.browser.Want(http.StatusNoContent, "DELETE", "/api/v1/auth/tokens/"+m.tokenID, nil, nil)
		}},
		{"token expired", false, true, true, func(d *desk, m member) {
			d.sqlDo(`UPDATE auth_api_tokens SET expires_at = 1 WHERE id = ?`, m.tokenID)
		}},
		{"session expired", true, false, true, func(d *desk, m member) {
			d.sqlDo(`UPDATE auth_sessions SET expires_at = 1 WHERE user_id = ?`, m.id)
		}},
	} {
		t.Run(e.name, func(t *testing.T) {
			recheck := recheckNever
			if e.idle {
				recheck = 50 * time.Millisecond
			}
			d := streamServer(t, recheck)
			m := d.member()
			streams := map[bool]*open{}
			for isToken, c := range map[bool]*apptest.Client{false: m.browser, true: m.token} {
				streams[isToken] = changes(t, c, "")
			}
			notify(t, d.Server, "calendar", "probe-before")
			for _, s := range streams {
				s.sends("probe-before")
			}
			e.end(d, m)
			if !e.idle {
				notify(t, d.Server, "calendar", "probe-after")
			}
			for isToken, s := range streams {
				if isToken && e.token || !isToken && e.signedIn {
					s.ends()
					continue
				}
				if e.idle {
					notify(t, d.Server, "calendar", "probe-after")
				}
				s.sends("probe-after")
			}
		})
	}
}

func TestChangeStreamFollowsPermissions(t *testing.T) {
	d := streamServer(t, recheckNever)
	m, other := d.member(), d.member()
	streams := []*open{changes(t, m.browser, ""), changes(t, m.token, "")}
	kept := changes(t, other.browser, "")

	notify(t, d.Server, "user", "probe-user")
	for _, s := range append(streams, kept) {
		s.sends("probe-user")
	}
	d.setUser(m, map[string]any{"roles": []string{"viewer"}})
	notify(t, d.Server, "user", "probe-hidden")
	notify(t, d.Server, "calendar", "probe-calendar")
	for _, s := range streams {
		s.sends("probe-calendar")
	}
	d.setUser(m, map[string]any{"roles": []string{"admin"}})
	notify(t, d.Server, "user", "probe-again")
	for _, s := range streams {
		s.sends("probe-again")
	}
	// Nothing happened to the other caller: it gets each change once.
	kept.sends("probe-hidden", "probe-calendar", "probe-again")

	// A token whose scope is narrower than the roles hears only of its scope.
	var scoped struct {
		Token string `json:"token"`
	}
	other.browser.Want(http.StatusCreated, "POST", "/api/v1/auth/tokens",
		map[string]any{"name": "narrow", "permissions": []map[string]string{{"object": "calendars", "action": "read"}}}, &scoped)
	narrow := changes(t, d.WithToken(scoped.Token), "")
	notify(t, d.Server, "user", "probe-out-of-scope")
	notify(t, d.Server, "calendar", "probe-in-scope")
	narrow.sends("probe-in-scope")
}

// endAfterChange is a client whose stream ends once it was sent a change.
type endAfterChange struct {
	*httptest.ResponseRecorder
	end func()
}

func (w endAfterChange) Write(b []byte) (int, error) {
	n, err := w.ResponseRecorder.Write(b)
	if bytes.Contains(w.Body.Bytes(), []byte("event: change")) {
		w.end()
	}
	return n, err
}

// A stream that has ended sends no more, also of the changes it has read
// already.
func TestEndedStreamSendsNoMore(t *testing.T) {
	d := streamServer(t, recheckNever)
	token := issueToken(d.admin)
	ids := make([]string, 50)
	for i := range ids {
		ids[i] = "probe"
	}
	notify(t, d.Server, "calendar", ids...)
	ctx, end := context.WithCancel(t.Context())
	defer end()
	r := httptest.NewRequestWithContext(ctx, http.MethodGet, "/api/v1/changes?after=0", nil)
	r.Header.Set("Authorization", "Bearer "+token)
	w := endAfterChange{httptest.NewRecorder(), end}

	d.Handler().ServeHTTP(w, r)

	if n := bytes.Count(w.Body.Bytes(), []byte("event: change")); w.Code != http.StatusOK || n != 1 {
		t.Errorf("answered %d with %d changes, want 1", w.Code, n)
	}
}

// slowClient takes a while to receive the first change, during which access
// is taken away.
type slowClient struct {
	*httptest.ResponseRecorder
	first func()
}

func (w *slowClient) Write(b []byte) (int, error) {
	n, err := w.ResponseRecorder.Write(b)
	if w.first != nil && bytes.Contains(w.Body.Bytes(), []byte("event: change")) {
		w.first()
		w.first = nil
	}
	return n, err
}

// One reading of the access serves the changes of a batch for a second only.
func TestSlowChangeStreamReadsAccessAgain(t *testing.T) {
	d := streamServer(t, recheckNever)
	m := d.member()
	ids := make([]string, 50)
	for i := range ids {
		ids[i] = "probe"
	}
	notify(t, d.Server, "calendar", ids...)
	// Ends the request if the stream does not end by itself.
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	r := httptest.NewRequestWithContext(ctx, http.MethodGet, "/api/v1/changes?after=0", nil)
	r.Header.Set("Authorization", "Bearer "+issueToken(m.browser))
	w := &slowClient{httptest.NewRecorder(), func() {
		d.sqlDo(`UPDATE auth_api_tokens SET revoked_at = 1 WHERE owner_id = ?`, m.id)
		// Longer than one reading serves, and no more than the test needs.
		time.Sleep(1200 * time.Millisecond)
	}}

	d.Handler().ServeHTTP(w, r)

	if n := bytes.Count(w.Body.Bytes(), []byte("event: change")); w.Code != http.StatusOK || n != 1 {
		t.Errorf("answered %d with %d changes, want 1", w.Code, n)
	}
}

func TestChangeStreamWithAccessThatCannotBeRead(t *testing.T) {
	d := streamServer(t, recheckNever)
	m := d.member()
	s := changes(t, m.browser, "")
	notify(t, d.Server, "calendar", "probe-read")
	s.sends("probe-read")

	d.sqlDo(`ALTER TABLE user_roles RENAME TO user_roles_away`)
	notify(t, d.Server, "calendar", "probe-held-back")
	s.ends()
	res := m.browser.Do(t.Context(), http.MethodGet, "/api/v1/changes?after="+s.last, nil, nil)
	_ = res.Body.Close()
	if res.StatusCode < http.StatusBadRequest {
		t.Errorf("a stream starts without access to read: %d", res.StatusCode)
	}

	d.sqlDo(`ALTER TABLE user_roles_away RENAME TO user_roles`)
	s = changes(t, m.browser, s.last)
	notify(t, d.Server, "calendar", "probe-next")
	s.sends("probe-held-back", "probe-next")
}

// listen opens the listen request of an MCP client, and waits until the server
// has taken it.
func listen(t *testing.T, s *apptest.Server, token string) *open {
	t.Helper()
	const version = "2026-07-28"
	b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "subscriptions/listen", "params": map[string]any{
		"notifications": map[string]any{"toolsListChanged": true},
		"_meta": map[string]any{"io.modelcontextprotocol/protocolVersion": version,
			"io.modelcontextprotocol/clientInfo":         map[string]any{"name": "test", "version": "1"},
			"io.modelcontextprotocol/clientCapabilities": map[string]any{}}}})
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, s.URL+"/mcp", bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	req.Header = http.Header{"Content-Type": {"application/json"}, "Accept": {"application/json, text/event-stream"},
		"Mcp-Protocol-Version": {version}, "Mcp-Method": {"subscriptions/listen"}, "Authorization": {"Bearer " + token}}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != http.StatusOK || !strings.HasPrefix(res.Header.Get("Content-Type"), "text/event-stream") {
		_ = res.Body.Close()
		t.Fatalf("listen: %d %s", res.StatusCode, res.Header.Get("Content-Type"))
	}
	o := readOpen(t, res)
	select {
	case line := <-o.lines:
		if !strings.HasPrefix(line, "event:") && !strings.HasPrefix(line, "data:") {
			t.Fatalf("listen: %q", line)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("the listen request is not acknowledged")
	}
	return o
}

// over requires that the request ends.
func (o *open) over() {
	o.t.Helper()
	deadline := time.After(20 * time.Second)
	for {
		select {
		case _, more := <-o.lines:
			if !more {
				return
			}
		case <-deadline:
			o.t.Fatal("the request stays open")
		}
	}
}

// stays requires that the request is still open after d.
func (o *open) stays(d time.Duration) {
	o.t.Helper()
	deadline := time.After(d)
	for {
		select {
		case _, more := <-o.lines:
			if !more {
				o.t.Fatal("the request ended")
			}
		case <-deadline:
			return
		}
	}
}

func TestListenEndsWithTheClient(t *testing.T) {
	type agent struct {
		path, token, tokenID string
	}
	create := func(d *desk, by *apptest.Client, name string) agent {
		var made struct {
			Client createdItem `json:"client"`
			Token  string      `json:"token"`
		}
		by.Want(http.StatusCreated, "POST", "/api/v1/mcp-clients", map[string]any{"name": name, "enabled": true}, &made)
		p := "/api/v1/mcp-clients/" + made.Client.ID
		var client struct {
			Tokens []struct {
				ID string `json:"id"`
			} `json:"tokens"`
		}
		d.admin.Want(http.StatusOK, "GET", p, nil, &client)
		return agent{p, made.Token, client.Tokens[0].ID}
	}
	// set changes the fields of a client, which carries name.
	set := func(d *desk, a agent, name string, fields map[string]any) {
		body := map[string]any{"name": name, "enabled": true}
		for k, v := range fields {
			body[k] = v
		}
		d.admin.Want(http.StatusOK, "PUT", a.path, body, nil, d.etag(a.path))
	}
	type end struct {
		name string
		// idle ends it with no change, at the next check.
		idle bool
		end  func(*desk, member, agent)
	}
	for _, e := range []end{
		{"client disabled", false, func(d *desk, _ member, a agent) { set(d, a, "ends", map[string]any{"enabled": false}) }},
		{"client deleted", false, func(d *desk, _ member, a agent) {
			d.admin.Want(http.StatusNoContent, "DELETE", a.path, nil, nil, d.etag(a.path))
		}},
		{"token revoked", false, func(d *desk, _ member, a agent) {
			d.admin.Want(http.StatusNoContent, "DELETE", a.path+"/tokens/"+a.tokenID, nil, nil)
		}},
		{"creator disabled", false, func(d *desk, m member, _ agent) { d.setUser(m, map[string]any{"disabled": true}) }},
		{"client expired", true, func(d *desk, _ member, _ agent) { d.sqlDo(`UPDATE mcp_clients SET expires_at = 1 WHERE name = 'ends'`) }},
		{"token expired", true, func(d *desk, _ member, a agent) {
			d.sqlDo(`UPDATE mcp_auth_tokens SET expires_at = 1 WHERE id = ?`, a.tokenID)
		}},
	} {
		t.Run(e.name, func(t *testing.T) {
			recheck := recheckNever
			if e.idle {
				recheck = 50 * time.Millisecond
			}
			d := streamServer(t, recheck)
			m := d.member()
			ends, kept := create(d, m.browser, "ends"), create(d, d.admin, "kept")
			s, other := listen(t, d.Server, ends.token), listen(t, d.Server, kept.token)
			// A change that leaves the client its access.
			set(d, ends, "ends", map[string]any{"description": "renamed"})
			s.stays(200 * time.Millisecond)
			e.end(d, m, ends)
			s.over()
			other.stays(200 * time.Millisecond)
		})
	}
}
