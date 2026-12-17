package caldav

import (
	"bufio"
	"context"
	"encoding/xml"
	"net/http"
	"net/url"
	"strings"

	"github.com/aurimasniekis/go-chronicle/internal/calendar"
)

// calendarZones reads the time zone of every calendar below home in one
// PROPFIND: RFC 7809's calendar-timezone-id when the server has it, else the
// TZID of the VTIMEZONE in calendar-timezone (RFC 4791). Only IANA names Go
// knows are kept. Zones are a nicety: any failure gives an empty map.
func (c *Client) calendarZones(ctx context.Context, home string) map[string]string {
	zones := map[string]string{}
	req, err := http.NewRequestWithContext(ctx, "PROPFIND", c.resolve(home), strings.NewReader(
		`<?xml version="1.0" encoding="utf-8"?><D:propfind xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:caldav">`+
			`<D:prop><C:calendar-timezone-id/><C:calendar-timezone/></D:prop></D:propfind>`))
	if err != nil {
		return zones
	}
	req.Header.Set("Depth", "1")
	req.Header.Set("Content-Type", "application/xml; charset=utf-8")
	resp, err := c.hc.Do(req)
	if err != nil {
		return zones
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusMultiStatus {
		return zones
	}
	var ms struct {
		Responses []struct {
			Href      string `xml:"DAV: href"`
			Propstats []struct {
				Status string `xml:"DAV: status"`
				Prop   struct {
					ID       string `xml:"urn:ietf:params:xml:ns:caldav calendar-timezone-id"`
					Timezone string `xml:"urn:ietf:params:xml:ns:caldav calendar-timezone"`
				} `xml:"DAV: prop"`
			} `xml:"DAV: propstat"`
		} `xml:"DAV: response"`
	}
	if err := xml.NewDecoder(http.MaxBytesReader(nil, resp.Body, 4<<20)).Decode(&ms); err != nil {
		return zones
	}
	for _, r := range ms.Responses {
		u, err := url.Parse(strings.TrimSpace(r.Href))
		if err != nil {
			continue
		}
		var zone string
		for _, ps := range r.Propstats {
			if !strings.Contains(ps.Status, " 200") {
				continue
			}
			if z := knownZone(ps.Prop.ID); z != "" {
				zone = z
				break
			}
			if z := vtimezoneZone(ps.Prop.Timezone); z != "" {
				zone = z
			}
		}
		if zone != "" {
			zones[u.Path] = zone
		}
	}
	return zones
}

// vtimezoneZone names the zone of an iCalendar VTIMEZONE: its TZID when that
// is an IANA name, else X-LIC-LOCATION (Thunderbird, Evolution), else the
// IANA name at the end of a prefixed TZID such as
// /mozilla.org/20050126_1/Europe/Vilnius.
func vtimezoneZone(ics string) string {
	var tzid, lic string
	sc := bufio.NewScanner(strings.NewReader(ics))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		name, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		name, _, _ = strings.Cut(strings.ToUpper(name), ";")
		switch name {
		case "TZID":
			if tzid == "" {
				tzid = value
			}
		case "X-LIC-LOCATION":
			lic = value
		}
	}
	if z := knownZone(tzid); z != "" {
		return z
	}
	if z := knownZone(lic); z != "" {
		return z
	}
	parts := strings.Split(strings.Trim(tzid, "/"), "/")
	for i := range parts {
		if z := knownZone(strings.Join(parts[i:], "/")); z != "" && strings.Contains(z, "/") {
			return z
		}
	}
	return ""
}

// knownZone returns the IANA name of a zone Chronicle knows by name (Windows
// names such as "Eastern Standard Time" included), or "".
func knownZone(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return ""
	}
	loc, err := calendar.LoadLocation(name)
	if err != nil {
		return ""
	}
	return loc.String()
}
