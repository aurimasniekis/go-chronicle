package terralink_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/aurimasniekis/terraform-provider-terralink/sdk/protocol"

	"github.com/aurimasniekis/go-chronicle/internal/apptest"
	"github.com/aurimasniekis/go-chronicle/internal/publish"
	"github.com/aurimasniekis/go-chronicle/internal/terralink"
)

// A refresh or an import without publishing:manage does not learn the address:
// it reads the scheme and host, unless Terraform already holds the stored one.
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

	// call returns the state an operation of the webhook resource answers.
	call := func(tok, op string, req protocol.ResourceRequest) map[string]any {
		t.Helper()
		req.Protocol, req.Contract, req.RequestID = protocol.Version, frozen.Contract(), "test"
		body, err := json.Marshal(req)
		if err != nil {
			t.Fatal(err)
		}
		code, answer := post(t, s, tok, "/terralink/v1/links/chronicle/resources/webhook/"+op, string(body))
		var out struct{ State map[string]any }
		if err := json.Unmarshal([]byte(answer), &out); err != nil || code != http.StatusOK {
			t.Fatalf("%s: %d %s", op, code, answer)
		}
		return out.State
	}
	for _, c := range []struct {
		name, tok, told string
	}{
		{"with publishing:manage", token(t, admin, append(read, [2]string{"publishing", "manage"})...), full},
		{"without publishing:manage", token(t, admin, read...), origin},
	} {
		state := call(c.tok, "import", protocol.ResourceRequest{ImportID: created.Webhook.ID})
		if state["url"] != c.told {
			t.Errorf("%s: import url %v, want %s", c.name, state["url"], c.told)
		}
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
