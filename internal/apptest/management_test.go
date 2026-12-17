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
	}{{"/metrics", http.StatusOK}, {"/healthz", http.StatusOK}, {"/readyz", 0}, {"/api/v1/me", http.StatusNotFound}} {
		rec := httptest.NewRecorder()
		s.ManagementHandler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, tt.path, nil))
		if tt.want != 0 && rec.Code != tt.want {
			t.Errorf("%s: status %d, want %d", tt.path, rec.Code, tt.want)
		}
		// readiness depends on the machine (free disk space): either answer is
		// a health response, never the 404 of an unrouted path.
		if tt.path == "/readyz" && rec.Code != http.StatusOK && rec.Code != http.StatusServiceUnavailable {
			t.Errorf("%s: status %d, want 200 or 503", tt.path, rec.Code)
		}
		if tt.path == "/metrics" && !strings.Contains(rec.Body.String(), "chronicle_pulse_outbox_pending") {
			t.Error("the pulse outbox gauge is not exported")
		}
	}
}
