package apptest_test

import (
	"net/http"
	"net/http/httptest"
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
	}{{"/metrics", http.StatusOK}, {"/healthz", http.StatusOK}, {"/readyz", -1}, {"/api/v1/me", http.StatusNotFound}} {
		rec := httptest.NewRecorder()
		s.ManagementHandler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, tt.path, nil))
		if tt.want != -1 && rec.Code != tt.want {
			t.Errorf("%s: status %d, want %d", tt.path, rec.Code, tt.want)
		}
		if tt.path == "/metrics" && !contains(rec.Body.String(), "chronicle_pulse_outbox_pending") {
			t.Error("the pulse outbox gauge is not exported")
		}
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
