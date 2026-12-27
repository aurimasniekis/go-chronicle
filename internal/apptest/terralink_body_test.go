package apptest_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/aurimasniekis/go-x/sqlitedb"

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

// An operation that answers with data is refused to a caller whose access ends
// while the request is still being sent.
func TestTerraformReadsNeedAccessOnceTheBodyArrived(t *testing.T) {
	d := newDesk(t)
	tf := newTerraform(d)
	account, calendar := d.connected()
	admin := d.WithToken(issueToken(d.admin))
	create := tf.resource("calendar", protocol.OpCreate, map[string]any{"calendar": calendar, "policy": "read_only"}, nil, "")
	made := send(t.Context(), admin, create)
	state := tf.apply(&made, create)

	for name, r := range map[string]request{
		"read":   tf.resource("calendar", protocol.OpRead, nil, state, ""),
		"import": tf.resource("account", protocol.OpImport, nil, nil, account),
		"data source": {"POST", "/terralink/v1/links/chronicle/data-sources/calendars/read", protocol.DataSourceRequest{
			Protocol: protocol.Version, Contract: tf.frozen.Contract(), RequestID: "test", Config: json.RawMessage(`{}`),
		}, nil},
	} {
		body, err := json.Marshal(r.body)
		if err != nil {
			t.Fatal(err)
		}
		for _, l := range tokenLosses {
			c := d.caller()
			token := issueToken(c.browser)
			arrived := false
			req := httptest.NewRequestWithContext(t.Context(), r.method, r.path, &slowBody{bytes.NewReader(body), func() {
				arrived = true
				if err := d.Store.DB.Tx(t.Context(), "test.lose", func(tx *sqlitedb.Tx) error { return l.apply(t.Context(), tx, c.id) }); err != nil {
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
		}
		if got := send(t.Context(), admin, r); got.status != http.StatusOK {
			t.Errorf("%s with access: %d %s", name, got.status, got.body)
		}
	}
}
