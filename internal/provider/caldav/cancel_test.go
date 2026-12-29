package caldav

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"testing"
)

// A cancelled request is reported as that, without its address.
func TestCancelledRequestNamesNoAddress(t *testing.T) {
	err := classify(&url.Error{Op: "Put", URL: "https://dav.example.com/made-up-path/event.ics", Err: context.Canceled}, true)
	if !errors.Is(err, context.Canceled) || strings.Contains(err.Error(), "made-up-path") {
		t.Errorf("classify: %v", err)
	}
}
