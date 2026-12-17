package settings

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestDetectZone(t *testing.T) {
	dir := t.TempDir()
	zoneinfo := filepath.Join(dir, "usr", "share", "zoneinfo", "Europe")
	if err := os.MkdirAll(zoneinfo, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(zoneinfo, "Vilnius"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "localtime")
	if err := os.Symlink(filepath.Join(zoneinfo, "Vilnius"), link); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ tz, localtime, want string }{
		{"America/New_York", link, "America/New_York"},
		{":Asia/Tokyo", link, "Asia/Tokyo"},
		{"Mars/Base", link, "Europe/Vilnius"},
		{"", link, "Europe/Vilnius"},
		{"", filepath.Join(dir, "missing"), "UTC"},
	} {
		// time.Local follows the test process's own zone; only check it when
		// it does not decide the answer.
		if c.tz == "" || c.tz == "Mars/Base" {
			if l := time.Local.String(); l != "" && l != "Local" && l != "UTC" {
				continue
			}
		}
		if got := detectZone(c.tz, c.localtime); got != c.want {
			t.Errorf("detectZone(%q, %q) = %q, want %q", c.tz, c.localtime, got, c.want)
		}
	}
}
