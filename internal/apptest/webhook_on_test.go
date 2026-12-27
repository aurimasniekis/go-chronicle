package apptest_test

import (
	"net/http"
	"testing"

	"github.com/aurimasniekis/go-chronicle/internal/apptest"
)

// Turning a webhook on drops the deliveries queued for it before, and keeps
// the ones queued after.
func TestTurningAWebhookOnDropsTheQueue(t *testing.T) {
	type delivery struct {
		ID     string `json:"id"`
		Status string `json:"status"`
	}
	s := apptest.New(t)
	admin := s.Admin()
	var created struct {
		Webhook createdItem `json:"webhook"`
	}
	admin.Want(http.StatusCreated, "POST", "/api/v1/webhooks", hook("queued", true), &created)
	id := created.Webhook.ID
	path := "/api/v1/webhooks/" + id
	state := func(id string) (status, lastError string) {
		t.Helper()
		if err := s.Store.Read().QueryRowContext(t.Context(), `SELECT status, last_error FROM webhook_deliveries WHERE id = ?`, id).
			Scan(&status, &lastError); err != nil {
			t.Fatal(err)
		}
		return status, lastError
	}

	// Queued while the webhook is on, then the webhook is switched off in the
	// database, which leaves the delivery waiting.
	var before delivery
	admin.Want(http.StatusOK, "POST", path+"/test", nil, &before)
	if status, _ := state(before.ID); status != "failed" && status != "pending" {
		t.Fatalf("the delivery is not waiting: %s", status)
	}
	if _, err := s.Store.Write().ExecContext(t.Context(), `UPDATE webhooks SET enabled = 0 WHERE id = ?`, id); err != nil {
		t.Fatal(err)
	}

	h := admin.Want(http.StatusOK, "GET", path, nil, nil)
	admin.Want(http.StatusOK, "PUT", path, hook("queued", true), nil, http.Header{"If-Match": {h.Get("ETag")}})
	if status, lastError := state(before.ID); status != "dead" || lastError != "the webhook is disabled" {
		t.Errorf("the delivery queued before the webhook was turned on: %s %q, want dead", status, lastError)
	}

	var after delivery
	admin.Want(http.StatusOK, "POST", path+"/test", nil, &after)
	if status, lastError := state(after.ID); status == "dead" || lastError == "the webhook is disabled" {
		t.Errorf("the delivery queued after the webhook was turned on was dropped: %s %q", status, lastError)
	}
}
