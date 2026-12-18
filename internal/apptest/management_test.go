package apptest_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/aurimasniekis/go-chronicle/internal/apptest"
)

// TestManagementListener: /metrics needs settings:read on the main listener
// and nothing on the management one, which also serves the health probes.
func TestManagementListener(t *testing.T) {
	s := apptest.New(t)

	s.Anonymous().Want(http.StatusUnauthorized, http.MethodGet, "/metrics", nil, nil)
	s.Admin().Want(http.StatusOK, http.MethodGet, "/metrics", nil, nil)

	for _, tt := range []struct {
		path string
		want int
	}{{"/metrics", http.StatusOK}, {"/healthz", http.StatusOK}, {"/readyz", http.StatusServiceUnavailable}, {"/api/v1/me", http.StatusNotFound}} {
		rec := httptest.NewRecorder()
		s.ManagementHandler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, tt.path, nil))
		if tt.want != 0 && rec.Code != tt.want {
			t.Errorf("%s: status %d, want %d", tt.path, rec.Code, tt.want)
		}
		// apptest never calls Run, so MarkReady never runs: the answer is
		// always 503 "starting", never the 404 of an unrouted path.
		if tt.path == "/readyz" {
			if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "starting") {
				t.Errorf("%s: status %d body %q, want 503 starting", tt.path, rec.Code, rec.Body.String())
			}
		}
		if tt.path == "/metrics" && !strings.Contains(rec.Body.String(), "chronicle_pulse_outbox_pending") {
			t.Error("the pulse outbox gauge is not exported")
		}
		// The gauge carries the version and commit the binary was built with, not the toolchain's blanks.
		if tt.path == "/metrics" && !strings.Contains(rec.Body.String(), `revision="0123abc",version="test"`) {
			t.Error("chronicle_build_info does not carry the version and commit passed to the app")
		}
	}
}
