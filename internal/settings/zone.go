package settings

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/aurimasniekis/go-chronicle/internal/calendar"
)

// ServerZone is the IANA zone of the machine Chronicle runs on, read once:
// the TZ environment variable, else the zone /etc/localtime links to, else
// UTC. It is the general time zone until an administrator sets one.
var ServerZone = sync.OnceValue(func() string { return detectZone(os.Getenv("TZ"), "/etc/localtime") })

func detectZone(tz, localtime string) string {
	valid := func(name string) bool {
		_, err := calendar.LoadLocation(name)
		return name != "" && name != "Local" && err == nil
	}
	if tz = strings.TrimPrefix(strings.TrimSpace(tz), ":"); valid(tz) {
		return tz
	}
	if name := time.Local.String(); valid(name) {
		return name
	}
	// /etc/localtime is a link into a zoneinfo directory on most systems
	// (macOS: /var/db/timezone/zoneinfo/Europe/Vilnius).
	if target, err := filepath.EvalSymlinks(localtime); err == nil {
		if _, name, ok := strings.Cut(filepath.ToSlash(target), "/zoneinfo/"); ok && valid(name) {
			return name
		}
	}
	return "UTC"
}
