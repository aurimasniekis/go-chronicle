package provider_test

import (
	"net/http"
	"testing"

	"github.com/aurimasniekis/go-chronicle/internal/provider"
)

func TestFromStatus(t *testing.T) {
	for status, want := range map[int]provider.ErrorKind{
		http.StatusUnauthorized:        provider.KindAuth,
		http.StatusForbidden:           provider.KindForbidden,
		http.StatusNotFound:            provider.KindNotFound,
		http.StatusGone:                provider.KindNotFound,
		http.StatusPreconditionFailed:  provider.KindConflict,
		http.StatusTooManyRequests:     provider.KindRateLimited,
		http.StatusNotImplemented:      provider.KindUnsupported,
		http.StatusMethodNotAllowed:    provider.KindUnsupported,
		http.StatusInternalServerError: provider.KindTransient,
		http.StatusServiceUnavailable:  provider.KindTransient,
		http.StatusRequestTimeout:      provider.KindTransient,
		http.StatusBadRequest:          provider.KindInvalid,
		http.StatusTeapot:              provider.KindPermanent,
	} {
		if got := provider.FromStatus(status, "", nil).Kind; got != want {
			t.Errorf("%d: %v, want %v", status, got, want)
		}
	}
}
