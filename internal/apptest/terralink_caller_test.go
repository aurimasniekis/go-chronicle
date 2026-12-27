package apptest_test

import (
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/aurimasniekis/go-x/audit"
	"github.com/aurimasniekis/go-x/sqlitedb"

	"github.com/aurimasniekis/terraform-provider-terralink/sdk/link"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/linktest"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/protocol"

	"github.com/aurimasniekis/go-chronicle/internal/terralink"
)

// terraform calls the Link over HTTP as the TerraLink provider does.
type terraform struct {
	d      *desk
	frozen *link.Frozen
	plan   *linktest.Harness
}

func newTerraform(d *desk) terraform {
	d.t.Helper()
	frozen, err := terralink.New(terralink.Services{Store: d.Store, Catalog: d.Catalog, Clients: d.Clients, Webhooks: d.Webhooks, Publisher: d.Publisher})
	if err != nil {
		d.t.Fatal(err)
	}
	return terraform{d, frozen, linktest.New(d.t, frozen)}
}

// resource is the request of an operation on a resource. config is what the
// Terraform configuration says and prior what Terraform holds.
func (tf terraform) resource(typeID, op string, config map[string]any, prior *linktest.State, importID string) request {
	tf.d.t.Helper()
	in := protocol.ResourceRequest{Protocol: protocol.Version, Contract: tf.frozen.Contract(), RequestID: "test", ImportID: importID}
	marshal := func(v map[string]any) json.RawMessage {
		b, err := json.Marshal(v)
		if err != nil {
			tf.d.t.Fatal(err)
		}
		return b
	}
	if config != nil {
		planned, unknown := tf.plan.Plan(typeID, config, prior)
		in.Config, in.Planned, in.UnknownPaths = marshal(config), marshal(planned), unknown
	}
	if prior != nil {
		in.Prior, in.Private = marshal(prior.Values), prior.Private
	}
	return request{"POST", "/terralink/v1/links/chronicle/resources/" + typeID + "/" + op, in, nil}
}

// apply runs a request as the administrator's API token and returns the state.
func (tf terraform) apply(by *response, r request) *linktest.State {
	tf.d.t.Helper()
	if by.status != http.StatusOK {
		tf.d.t.Fatalf("%s: %d %s", r.path, by.status, by.body)
	}
	var out struct {
		State   map[string]any  `json:"state"`
		Private json.RawMessage `json:"private"`
	}
	if err := json.Unmarshal([]byte(by.body), &out); err != nil {
		tf.d.t.Fatal(err)
	}
	return &linktest.State{Values: out.State, Private: out.Private}
}

// linkResource is how the table sets up one resource.
type linkResource struct {
	// create and update are the configurations applied; importID names an
	// instance to import, the created one unless the import writes.
	create, update func(d *desk) map[string]any
	importID       func(created *linktest.State) string
	// importWrites is set when importing writes: a settings section that
	// still has its defaults is stored.
	importWrites bool
}

func fixed(m map[string]any) func(*desk) map[string]any {
	return func(*desk) map[string]any { return maps.Clone(m) }
}

func attr(name string) func(*linktest.State) string {
	return func(s *linktest.State) string { return fmt.Sprint(s.Values[name]) }
}

// calendarConfig connects an account and returns a configuration that names it
// or its calendar.
func calendarConfig(key, policy string) func(d *desk) map[string]any {
	refs := map[*desk]map[string]string{}
	return func(d *desk) map[string]any {
		if refs[d] == nil {
			account, calendar := d.connected()
			refs[d] = map[string]string{"account": account, "calendar": calendar}
		}
		return map[string]any{key: refs[d][key], "policy": policy}
	}
}

func linkResources() map[string]linkResource {
	account, calendar := calendarConfig("account", "read_only"), calendarConfig("calendar", "read_only")
	// The update names the instance the create made.
	changed := func(create func(*desk) map[string]any, fields map[string]any) func(*desk) map[string]any {
		return func(d *desk) map[string]any {
			c := create(d)
			maps.Copy(c, fields)
			return c
		}
	}
	client := fixed(map[string]any{"name": "Terraform"})
	webhook := fixed(map[string]any{"name": "Hook", "url": "https://hooks.example.com/a"})
	settings := fixed(map[string]any{"section": "general", "values": `{"meeting_minutes":45}`})
	google := fixed(map[string]any{"name": "extra", "client_id": "999-x.apps.googleusercontent.com", "secret_wo": "made-up", "secret_version": 1})
	return map[string]linkResource{
		"account":  {create: account, update: changed(account, map[string]any{"policy": "approval_required"}), importID: attr("id")},
		"calendar": {create: calendar, update: changed(calendar, map[string]any{"policy": "approval_required"}), importID: attr("id")},
		"mcp_client": {create: client, update: changed(client, map[string]any{"enabled": false, "token_version": 1}),
			importID: attr("id")},
		"webhook": {create: webhook, update: changed(webhook, map[string]any{"url": "https://hooks.example.com/b", "secret_version": 1}),
			importID: attr("id")},
		"settings": {create: settings, update: changed(settings, map[string]any{"values": `{"meeting_minutes":60}`}),
			importID: func(*linktest.State) string { return "retention" }, importWrites: true},
		"google_client": {create: google, update: changed(google, map[string]any{"label": "Extra"}), importID: attr("name")},
	}
}

// Every change Terraform can make is stored only while the API token works at
// the moment of writing: otherwise it is refused and audited, stores nothing
// and returns no state. Reading stores nothing and never writes.
func TestTerraformNeedsAccessAtTheWrite(t *testing.T) {
	// The table covers what the Link defines.
	frozen, err := terralink.New(terralink.Services{})
	if err != nil {
		t.Fatal(err)
	}
	doc := frozen.Document()
	if got, want := slices.Sorted(maps.Keys(linkResources())), slices.Sorted(maps.Keys(doc.Resources)); !slices.Equal(got, want) {
		t.Fatalf("resources in the table: %v, the Link has %v", got, want)
	}
	if got, want := slices.Sorted(maps.Keys(doc.DataSources)), []string{"accounts", "calendars"}; !slices.Equal(got, want) {
		t.Fatalf("data sources in the table: %v, the Link has %v", want, got)
	}
	for typeID := range doc.Resources {
		for _, op := range []string{protocol.OpCreate, protocol.OpRead, protocol.OpUpdate, protocol.OpDelete, protocol.OpImport} {
			t.Run(typeID+"/"+op, func(t *testing.T) {
				res := linkResources()[typeID]
				d := newDesk(t)
				tf := newTerraform(d)
				admin := d.WithToken(issueToken(d.admin))
				var created *linktest.State
				if op != protocol.OpCreate && (op != protocol.OpImport || !res.importWrites) {
					r := tf.resource(typeID, protocol.OpCreate, res.create(d), nil, "")
					got := send(t.Context(), admin, r)
					created = tf.apply(&got, r)
				}
				var r request
				switch op {
				case protocol.OpCreate:
					r = tf.resource(typeID, op, res.create(d), nil, "")
				case protocol.OpUpdate:
					r = tf.resource(typeID, op, res.update(d), created, "")
				case protocol.OpRead, protocol.OpDelete:
					r = tf.resource(typeID, op, nil, created, "")
				case protocol.OpImport:
					r = tf.resource(typeID, op, nil, nil, res.importID(created))
				}
				if op == protocol.OpRead || op == protocol.OpImport && !res.importWrites {
					d.reads(r)
					return
				}
				d.writes(r)
			})
		}
	}
	for typeID := range doc.DataSources {
		t.Run(typeID+"/data source", func(t *testing.T) {
			d := newDesk(t)
			d.connected()
			d.reads(request{"POST", "/terralink/v1/links/chronicle/data-sources/" + typeID + "/read", protocol.DataSourceRequest{
				Protocol: protocol.Version, Contract: newTerraform(d).frozen.Contract(), RequestID: "test", Config: json.RawMessage(`{}`),
			}, nil})
		})
	}
}

// writes checks a request that writes: refused for every way its token can
// lose access before the write, and done with access.
func (d *desk) writes(r request) {
	t := d.t
	t.Helper()
	for _, l := range tokenLosses {
		c := d.caller()
		sent, audited := d.sent(), len(d.refusals())
		var before map[string]string
		got := d.atWrite(c.token, r, func(tx *sqlitedb.Tx) (err error) {
			if err = l.apply(t.Context(), tx, c.id); err == nil {
				before, err = contents(t.Context(), tx)
			}
			return err
		})
		if got.status != l.status || strings.Contains(got.body, `"state"`) {
			t.Errorf("%s: got %d, want %d: %s", l.name, got.status, l.status, got.body)
		}
		for table, rows := range d.contents() {
			if rows != before[table] {
				t.Errorf("%s: %s changed:\n%s\nwas\n%s", l.name, table, rows, before[table])
			}
		}
		if n := d.sent() - sent; n != 0 {
			t.Errorf("%s: %d requests sent out", l.name, n)
		}
		refused := d.refusals()
		if len(refused) != audited+1 || refused[0].Event.Reason != l.reason || refused[0].Event.Outcome != audit.OutcomeDenied || refused[0].Event.Actor.ID != c.id {
			t.Errorf("%s: audit entries: %+v", l.name, refused)
		}
	}
	c := d.caller()
	if got := d.atWrite(c.token, r, func(*sqlitedb.Tx) error { return nil }); got.status != http.StatusOK {
		t.Errorf("with access: %d %s", got.status, got.body)
	}
}

// reads checks a request that only reads: it is answered while another write
// holds the database, changes nothing, and is refused without access.
func (d *desk) reads(r request) {
	t := d.t
	t.Helper()
	c := d.caller()
	before := d.contents()
	var got response
	err := d.Store.DB.Tx(t.Context(), "test.hold", func(*sqlitedb.Tx) error {
		res := c.token.Do(t.Context(), r.method, r.path, r.body, r.header)
		defer func() { _ = res.Body.Close() }()
		b, err := io.ReadAll(res.Body)
		got = response{res.StatusCode, string(b)}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.status != http.StatusOK {
		t.Errorf("with access: %d %s", got.status, got.body)
	}
	if after := d.contents(); !maps.Equal(after, before) {
		t.Errorf("reading changed the database:\n%v\nwas\n%v", after, before)
	}
	for _, l := range tokenLosses {
		c := d.caller()
		if slices.Contains(l.queries, viewerOnly) {
			// Through the API: a request reads the roles the server holds.
			p := "/api/v1/users/" + c.id
			d.admin.Want(http.StatusOK, "PUT", p, map[string]any{"username": fmt.Sprintf("caller%d", d.callers), "roles": []string{"viewer"}}, nil, d.etag(p))
		} else if err := d.Store.DB.Tx(t.Context(), "test.lose", func(tx *sqlitedb.Tx) error { return l.apply(t.Context(), tx, c.id) }); err != nil {
			t.Fatal(err)
		}
		before := d.contents()
		got := send(t.Context(), c.token, r)
		if got.status != l.status {
			t.Errorf("%s: got %d, want %d: %s", l.name, got.status, l.status, got.body)
		}
		if after := d.contents(); !maps.Equal(after, before) {
			t.Errorf("%s: the database changed", l.name)
		}
	}
}
