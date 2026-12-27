package apptest_test

import (
	"bytes"
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/aurimasniekis/go-x/audit"
	"github.com/aurimasniekis/go-x/sqlitedb"

	"github.com/aurimasniekis/terraform-provider-terralink/sdk/linktest"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/protocol"
)

// slowBody is a request body during whose sending something happens: arrive
// runs before its first byte is read.
type slowBody struct {
	io.Reader
	arrive func()
}

func (b *slowBody) Read(p []byte) (int, error) {
	if b.arrive != nil {
		b.arrive()
		b.arrive = nil
	}
	return b.Reader.Read(p)
}

// Every operation is refused, without data, to a caller whose access ends while
// the request is still being sent. A refused change is audited once, and a
// refused read is not.
func TestTerraformNeedsAccessOnceTheBodyArrived(t *testing.T) {
	d := newDesk(t)
	tf := newTerraform(d)
	account, calendar := d.connected()
	admin := d.WithToken(issueToken(d.admin))
	create := tf.resource("calendar", protocol.OpCreate, map[string]any{"calendar": calendar, "policy": "read_only"}, nil, "")
	made := send(t.Context(), admin, create)
	state := tf.apply(&made, create)
	// The calendar is changed elsewhere, so state is out of date.
	elsewhere := tf.resource("calendar", protocol.OpUpdate, map[string]any{"calendar": calendar, "policy": "approval_required"}, state, "")
	changed := send(t.Context(), admin, elsewhere)
	tf.apply(&changed, elsewhere)
	gone := &linktest.State{Values: map[string]any{"id": "no-such-calendar"}}

	for _, op := range []struct {
		name string
		r    request
		// status answers a caller who has access.
		status int
		// changes is set for an operation that would change something.
		changes bool
	}{
		{"read", tf.resource("calendar", protocol.OpRead, nil, state, ""), http.StatusOK, false},
		{"import", tf.resource("account", protocol.OpImport, nil, nil, account), http.StatusOK, false},
		{"data source", request{"POST", "/terralink/v1/links/chronicle/data-sources/calendars/read", protocol.DataSourceRequest{
			Protocol: protocol.Version, Contract: tf.frozen.Contract(), RequestID: "test", Config: json.RawMessage(`{}`),
		}, nil}, http.StatusOK, false},
		{"create", tf.resource("webhook", protocol.OpCreate, map[string]any{"name": "Hook", "url": "https://hooks.example.com/a"}, nil, ""),
			http.StatusOK, true},
		{"update of what changed elsewhere", tf.resource("calendar", protocol.OpUpdate, map[string]any{"calendar": calendar, "policy": "hidden"}, state, ""),
			http.StatusConflict, true},
		{"delete of what does not exist", tf.resource("calendar", protocol.OpDelete, nil, gone, ""), http.StatusOK, true},
	} {
		name, r := op.name, op.r
		body, err := json.Marshal(r.body)
		if err != nil {
			t.Fatal(err)
		}
		for _, l := range tokenLosses {
			c := d.caller()
			token := issueToken(c.browser)
			arrived, audited := false, len(d.refusals())
			var before map[string]string
			req := httptest.NewRequestWithContext(t.Context(), r.method, r.path, &slowBody{bytes.NewReader(body), func() {
				arrived = true
				if err := d.Store.DB.Tx(t.Context(), "test.lose", func(tx *sqlitedb.Tx) (err error) {
					if err = l.apply(t.Context(), tx, c.id); err == nil {
						before, err = contents(t.Context(), tx)
					}
					return err
				}); err != nil {
					t.Error(err)
				}
			}})
			req.Header.Set("Authorization", "Bearer "+token)
			req.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()

			d.Handler().ServeHTTP(w, req)

			if !arrived || w.Code != l.status || bytes.Contains(w.Body.Bytes(), []byte(`"state"`)) {
				t.Errorf("%s, %s: got %d, want %d (body read: %v): %s", name, l.name, w.Code, l.status, arrived, w.Body)
			}
			if !maps.Equal(d.contents(), before) {
				t.Errorf("%s, %s: the database changed", name, l.name)
			}
			refused := d.refusals()
			switch {
			case !op.changes:
				if len(refused) != audited {
					t.Errorf("%s, %s: a refused read is audited: %+v", name, l.name, refused[0].Event)
				}
			case len(refused) != audited+1 || refused[0].Event.Reason != l.reason || refused[0].Event.Outcome != audit.OutcomeDenied ||
				refused[0].Event.Actor.ID != c.id:
				t.Errorf("%s, %s: audit entries: %+v", name, l.name, refused)
			}
		}
		if got := send(t.Context(), admin, r); got.status != op.status {
			t.Errorf("%s with access: %d %s", name, got.status, got.body)
		}
	}
}
