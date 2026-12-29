package terralink_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/aurimasniekis/terraform-provider-terralink/sdk/protocol"

	"github.com/aurimasniekis/go-chronicle/internal/apptest"
	"github.com/aurimasniekis/go-chronicle/internal/publish"
	"github.com/aurimasniekis/go-chronicle/internal/terralink"
)

// A refresh without publishing:manage does not learn the address: it reads the
// scheme and host, unless Terraform already holds the stored one. An import
// needs publishing:manage, as the state it gives keeps the whole address.
func TestWebhookAddressNeedsPublishingManage(t *testing.T) {
	s := apptest.New(t)
	admin := s.Admin()
	const full, origin = "https://hooks.example.com/made-up-path?key=made-up-query", "https://hooks.example.com"
	var created struct{ Webhook publish.Webhook }
	admin.Want(http.StatusCreated, "POST", "/api/v1/webhooks", map[string]any{"name": "Hook", "url": full, "enabled": true,
		"calendars": []string{}, "event_types": []string{}, "privacy": "basic"}, &created)
	frozen, err := terralink.New(services(s))
	if err != nil {
		t.Fatal(err)
	}
	read := [][2]string{{"terralink", "manage"}, {"calendars", "read"}, {"publishing", "read"}}
	manager := token(t, admin, append(read, [2]string{"publishing", "manage"})...)
	reader := token(t, admin, read...)

	// request sends one operation of the webhook resource and answers its status and body.
	request := func(tok, op string, req protocol.ResourceRequest) (int, string) {
		t.Helper()
		req.Protocol, req.Contract, req.RequestID = protocol.Version, frozen.Contract(), "test"
		body, err := json.Marshal(req)
		if err != nil {
			t.Fatal(err)
		}
		return post(t, s, tok, "/terralink/v1/links/chronicle/resources/webhook/"+op, string(body))
	}
	// call returns the state an operation of the webhook resource answers.
	call := func(tok, op string, req protocol.ResourceRequest) map[string]any {
		t.Helper()
		code, answer := request(tok, op, req)
		var out struct{ State map[string]any }
		if err := json.Unmarshal([]byte(answer), &out); err != nil || code != http.StatusOK {
			t.Fatalf("%s: %d %s", op, code, answer)
		}
		return out.State
	}

	// An import without publishing:manage is refused and names the permission.
	if code, body := request(reader, "import", protocol.ResourceRequest{ImportID: created.Webhook.ID}); code != http.StatusForbidden || !strings.Contains(body, "publishing:manage") {
		t.Errorf("import without publishing:manage: %d %s, want %d naming publishing:manage", code, body, http.StatusForbidden)
	}
	state := call(manager, "import", protocol.ResourceRequest{ImportID: created.Webhook.ID})
	if state["url"] != full {
		t.Fatalf("import with publishing:manage: url %v, want %s", state["url"], full)
	}

	for _, c := range []struct {
		name, tok, told string
	}{
		{"with publishing:manage", manager, full},
		{"without publishing:manage", reader, origin},
	} {
		for _, r := range []struct{ prior, want string }{
			{full, full},     // nothing changed
			{origin, c.told}, // as imported
			{"https://hooks.example.com/other", c.told}, // changed elsewhere
		} {
			state["url"] = r.prior
			prior, err := json.Marshal(state)
			if err != nil {
				t.Fatal(err)
			}
			if got := call(c.tok, "read", protocol.ResourceRequest{Prior: prior})["url"]; got != r.want {
				t.Errorf("%s: read with prior %s: url %v, want %s", c.name, r.prior, got, r.want)
			}
		}
	}
}
