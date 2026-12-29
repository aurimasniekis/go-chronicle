package apptest_test

import (
	"net/http"
	"testing"

	"github.com/aurimasniekis/go-x/sqlitedb"

	"github.com/aurimasniekis/go-chronicle/internal/app"
	"github.com/aurimasniekis/go-chronicle/internal/apptest"
	"github.com/aurimasniekis/go-chronicle/internal/store"
)

// tokenWith is a client with an API token of the administrator that holds the
// permissions, each an object and an action.
func tokenWith(s *apptest.Server, admin *apptest.Client, perms ...[2]string) *apptest.Client {
	list := []map[string]string{}
	for _, p := range perms {
		list = append(list, map[string]string{"object": p[0], "action": p[1]})
	}
	var issued struct{ Token string }
	admin.Want(http.StatusCreated, "POST", "/api/v1/auth/tokens", map[string]any{"name": perms[len(perms)-1][1], "permissions": list}, &issued)
	return s.WithToken(issued.Token)
}

// Without publishing:manage a webhook is shown with the scheme and host of its
// address, also in its deliveries' errors and in the audit log.
func TestWebhookAddressNeedsPublishingManage(t *testing.T) {
	s := apptest.New(t)
	admin := s.Admin()
	const full, origin = "https://hooks.example.com:8443/made-up-path?key=made-up-query", "https://hooks.example.com:8443"
	in := hook("hook", true)
	in["url"] = full
	var created struct {
		Webhook createdItem `json:"webhook"`
	}
	admin.Want(http.StatusCreated, "POST", "/api/v1/webhooks", in, &created)
	id := created.Webhook.ID

	// Each stored error, and how it reads without publishing:manage.
	errors := map[string]string{
		`Post "` + full + `": dial tcp: connection refused`:       `Post "` + origin + `": the delivery failed`,
		`Post "` + origin + `": dial tcp: connection refused`:     `Post "` + origin + `": dial tcp: connection refused`,
		`Post "https://hooks.example.com:8443/made-up-pa`:         "the delivery failed",
		`parse "https://hooks.example.com/made-up-%": bad escape`: "the delivery failed",
		"the endpoint answered 500":                               "the endpoint answered 500",
		"the webhook's address cannot be read":                    "the webhook's address cannot be read",
		"":                                                        "",
	}
	ctx := app.System(t.Context(), "test")
	stored := map[string]string{}
	n := 0
	for text := range errors {
		n++
		did := "whd_made_up_" + string(rune('a'+n))
		stored[did] = text
		if err := s.Store.Exec(ctx, "test.delivery", `INSERT INTO webhook_deliveries (id, webhook_id, event_id, event_type, payload, status,
			next_attempt_at, last_error, created_at) VALUES (?, ?, ?, 'webhook.test', x'7b7d', 'dead', 0, ?, 0)`, did, id, did, text); err != nil {
			t.Fatal(err)
		}
	}
	// An audit entry that holds a whole address.
	if err := s.Store.Tx(ctx, "test.audit", func(tx *sqlitedb.Tx) error {
		return s.Store.Record(ctx, tx, store.Change{Kind: "webhook", Action: "update", ID: id, Name: "hook",
			Details: map[string]any{"url": full}})
	}); err != nil {
		t.Fatal(err)
	}

	read := [2]string{"publishing", "read"}
	audit := [2]string{"audit", "read"}
	for _, c := range []struct {
		name   string
		client *apptest.Client
		whole  bool
	}{
		{"session", admin, true},
		{"token with publishing:manage", tokenWith(s, admin, read, audit, [2]string{"publishing", "manage"}), true},
		{"token without publishing:manage", tokenWith(s, admin, read, audit), false},
	} {
		url := origin
		if c.whole {
			url = full
		}
		type webhook struct {
			URL string `json:"url"`
		}
		var one webhook
		var list struct{ Items []webhook }
		c.client.Want(http.StatusOK, "GET", "/api/v1/webhooks/"+id, nil, &one)
		c.client.Want(http.StatusOK, "GET", "/api/v1/webhooks", nil, &list)
		if one.URL != url || len(list.Items) != 1 || list.Items[0].URL != url {
			t.Errorf("%s: url %q, listed %v, want %q", c.name, one.URL, list.Items, url)
		}

		var deliveries struct {
			Items []struct {
				ID        string `json:"id"`
				LastError string `json:"last_error"`
			}
		}
		c.client.Want(http.StatusOK, "GET", "/api/v1/webhooks/"+id+"/deliveries", nil, &deliveries)
		if len(deliveries.Items) != len(stored) {
			t.Fatalf("%s: %d deliveries, want %d", c.name, len(deliveries.Items), len(stored))
		}
		for _, d := range deliveries.Items {
			want := stored[d.ID]
			if !c.whole {
				want = errors[want]
			}
			if d.LastError != want {
				t.Errorf("%s: last_error %q, want %q", c.name, d.LastError, want)
			}
		}

		var entries struct {
			Items []struct {
				Details map[string]any `json:"details"`
			}
		}
		c.client.Want(http.StatusOK, "GET", "/api/v1/audit-events?action=webhook.update&target_id="+id, nil, &entries)
		if len(entries.Items) != 1 || entries.Items[0].Details["url"] != url {
			t.Errorf("%s: audit entries %+v, want url %q", c.name, entries.Items, url)
		}
	}
}
