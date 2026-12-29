package caldav

import (
	"net/http"
	"net/url"
	"testing"
)

// A request reaches the object at its decoded path, whatever it is called.
func TestResolveKeepsThePath(t *testing.T) {
	c := &Client{origin: &url.URL{Scheme: "https", Host: "dav.example.com:8443"}}
	for _, ref := range []string{"/a/meeting%.ics", "/a/meeting%25.ics", "/a/meeting 1.ics", "/a/meeting#1.ics", "/a/meeting?1.ics"} {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, c.resolve(ref), nil)
		if err != nil {
			t.Errorf("%s: %v", ref, err)
			continue
		}
		if req.URL.Host != c.origin.Host || req.URL.Path != ref || req.URL.RawQuery != "" || req.URL.Fragment != "" {
			t.Errorf("%s: %s", ref, req.URL)
		}
	}
}
