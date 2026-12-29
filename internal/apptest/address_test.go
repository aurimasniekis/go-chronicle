package apptest_test

import (
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/aurimasniekis/go-chronicle/internal/apptest"
)

// A change reaches an event whatever its CalDAV file is called.
func TestChangesAnEventWhateverItsFileIsCalled(t *testing.T) {
	for _, name := range []string{"meeting%.ics", "meeting 1.ics", "meeting#1.ics"} {
		t.Run(name, func(t *testing.T) {
			a := newAgency(t, "CalDAV")
			home := caldavURL(t) + "/" + davUser + "/" + a.names[0] + "/"
			_, event := dav(t, "GET", home+"meeting.ics", "", nil)
			if st, b := dav(t, "DELETE", home+"meeting.ics", "", nil); st/100 != 2 {
				t.Fatalf("DELETE: %d %s", st, b)
			}
			put := func() {
				if st, b := dav(t, "PUT", home+url.PathEscape(name), event, map[string]string{"Content-Type": "text/calendar"}); st/100 != 2 {
					t.Fatalf("PUT: %d %s", st, b)
				}
				a.find()
			}
			apply := func(op string) {
				if p := a.stored(a.http(a.agent(), a.call(op)).change(t).Proposal.ID); p.Status != "applied" {
					t.Fatalf("%s: %+v", op, p)
				}
				a.sync(0)
			}
			put()
			apply("update")
			apply("respond")
			if got := a.state(); !strings.Contains(got, "SUMMARY:Renamed") || !strings.Contains(got, "PARTSTAT=ACCEPTED") {
				t.Errorf("after the changes:\n%s", got)
			}
			apply("delete")
			if got := a.events(); got != [2]int{0, 0} {
				t.Fatalf("events after the delete: %v", got)
			}
			put()
			apply("move")
			if got := a.events(); got != [2]int{0, 1} {
				t.Errorf("events after the move: %v", got)
			}
		})
	}
}

// unreachable fails every request, so that Go's HTTP client words the error.
type unreachable struct{}

func (unreachable) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connection refused")}
}

// The audit log names a webhook by the scheme and host of its address.
func TestAuditNamesAWebhooksSchemeAndHost(t *testing.T) {
	s := apptest.New(t)
	admin := s.Admin()
	in := hook("hook", true)
	in["url"] = "https://hooks.example.com:8443/made-up-path?key=made-up-query#made-up-fragment"
	var created struct {
		Webhook createdItem `json:"webhook"`
	}
	admin.Want(http.StatusCreated, "POST", "/api/v1/webhooks", in, &created)
	path := "/api/v1/webhooks/" + created.Webhook.ID
	h := admin.Want(http.StatusOK, "GET", path, nil, nil)
	in["url"] = "https://other.example.com/made-up-other-path"
	admin.Want(http.StatusOK, "PUT", path, in, nil, http.Header{"If-Match": {h.Get("ETag")}})

	for action, want := range map[string]string{
		"webhook.create": "https://hooks.example.com:8443",
		"webhook.update": "https://other.example.com",
	} {
		if got := lastAudit(t, s, action).Details["url"]; got != want {
			t.Errorf("%s: url %v, want %s", action, got, want)
		}
	}
}

// The error of a failed delivery names the address by its scheme and host.
func TestFailedDeliveryNamesSchemeAndHost(t *testing.T) {
	s := apptest.New(t)
	s.Webhooks.Client = &http.Client{Transport: unreachable{}}
	admin := s.Admin()
	in := hook("hook", true)
	in["url"] = "https://hooks.example.com/made-up-path?key=made-up-query"
	var created struct {
		Webhook createdItem `json:"webhook"`
	}
	admin.Want(http.StatusCreated, "POST", "/api/v1/webhooks", in, &created)
	path := "/api/v1/webhooks/" + created.Webhook.ID

	type delivery struct {
		LastError string `json:"last_error"`
	}
	var sent delivery
	admin.Want(http.StatusOK, "POST", path+"/test", nil, &sent)
	var list struct{ Items []delivery }
	admin.Want(http.StatusOK, "GET", path+"/deliveries", nil, &list)
	if len(list.Items) != 1 {
		t.Fatalf("%d deliveries, want 1", len(list.Items))
	}
	for _, got := range []string{sent.LastError, list.Items[0].LastError} {
		if !strings.Contains(got, `"https://hooks.example.com": dial tcp: connection refused`) || strings.Contains(got, "made-up") {
			t.Errorf("last_error %q", got)
		}
	}
}

// The audit log names a CalDAV account by its user name and the server's host.
func TestAuditNamesACalDAVAccountsUserAndHost(t *testing.T) {
	s := apptest.New(t)
	admin := s.Admin()
	dav := newDAVServer(t)
	var rules map[string]any
	h := admin.Want(http.StatusOK, "GET", "/api/v1/settings/caldav", nil, &rules)
	rules["allow_http"], rules["allowed_networks"] = true, []string{"127.0.0.1/32"}
	admin.Want(http.StatusOK, "PUT", "/api/v1/settings/caldav", rules, nil, http.Header{"If-Match": {h.Get("ETag")}})

	in := map[string]any{"url": dav.URL + "/made-up-path/", "name": "Home", "email": "alice@example.com",
		"username": "alice", "password": "made-up"}
	var acc createdItem
	admin.Want(http.StatusCreated, "POST", "/api/v1/accounts/caldav", in, &acc)
	// Connected again, it is the same account.
	admin.Want(http.StatusCreated, "POST", "/api/v1/accounts/caldav", in, nil)
	path := "/api/v1/accounts/" + acc.ID
	h = admin.Want(http.StatusOK, "GET", path, nil, nil)
	admin.Want(http.StatusNoContent, "DELETE", path, nil, nil, http.Header{"If-Match": {h.Get("ETag")}})

	want := "alice@" + strings.TrimPrefix(dav.URL, "http://")
	for _, action := range []string{"account.create", "account.reconnect", "account.delete"} {
		if got := lastAudit(t, s, action).Details["identity"]; got != want {
			t.Errorf("%s: identity %v, want %s", action, got, want)
		}
	}
}
