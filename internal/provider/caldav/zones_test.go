package caldav

import "testing"

func TestVTimezoneZone(t *testing.T) {
	for ics, want := range map[string]string{
		"BEGIN:VCALENDAR\r\nBEGIN:VTIMEZONE\r\nTZID:Europe/Vilnius\r\nEND:VTIMEZONE\r\nEND:VCALENDAR\r\n": "Europe/Vilnius",
		"BEGIN:VTIMEZONE\nTZID:/mozilla.org/20050126_1/America/New_York\nEND:VTIMEZONE\n":                 "America/New_York",
		"BEGIN:VTIMEZONE\nTZID:Eastern Standard Time\nX-LIC-LOCATION:America/New_York\nEND:VTIMEZONE\n":   "America/New_York",
		"BEGIN:VTIMEZONE\nTZID;X-FOO=1:Asia/Tokyo\nEND:VTIMEZONE\n":                                       "Asia/Tokyo",
		"BEGIN:VTIMEZONE\nTZID:Custom zone\nEND:VTIMEZONE\n":                                              "",
		"": "",
	} {
		if got := vtimezoneZone(ics); got != want {
			t.Errorf("vtimezoneZone(%q) = %q, want %q", ics, got, want)
		}
	}
}
