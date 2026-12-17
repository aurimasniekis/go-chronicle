#!/usr/bin/env python3
"""Fills a local Radicale with calendars and events and connects it to a
development Chronicle, so the interface has real synchronized data.

Everything goes through the real protocols: calendars and events are made
with CalDAV (MKCALENDAR, PUT) on Radicale, and the account is connected
through Chronicle's API, which then synchronizes it like any other server.

  make radicale            # starts Radicale on 127.0.0.1:5232
  scripts/dev-seed.py      # CHRONICLE_URL, CHRONICLE_PASSWORD to override
"""
import base64
import datetime as dt
import http.cookiejar
import json
import os
import sys
import urllib.error
import urllib.request

RADICALE = os.environ.get("RADICALE_URL", "http://127.0.0.1:5232")
DAV_USER = os.environ.get("RADICALE_USER", "chronicle")
DAV_PASS = os.environ.get("RADICALE_PASSWORD", "chronicle")
CHRONICLE = os.environ.get("CHRONICLE_URL", "http://127.0.0.1:8097")
ADMIN = os.environ.get("CHRONICLE_USER", "admin")
PASSWORD = os.environ.get("CHRONICLE_PASSWORD", "chronicle-dev")
# The origin the server believes in (http.external_url).
ORIGIN = os.environ.get("CHRONICLE_ORIGIN", CHRONICLE)
TZ = "Europe/Vilnius"

AUTH = "Basic " + base64.b64encode(f"{DAV_USER}:{DAV_PASS}".encode()).decode()


def dav(method, path, body=None, headers=None):
    req = urllib.request.Request(RADICALE + path, data=body.encode() if body else None, method=method)
    req.add_header("Authorization", AUTH)
    for k, v in (headers or {}).items():
        req.add_header(k, v)
    try:
        with urllib.request.urlopen(req) as r:
            return r.status
    except urllib.error.HTTPError as e:
        return e.code


VTZ = """BEGIN:VTIMEZONE
TZID:Europe/Vilnius
BEGIN:STANDARD
DTSTART:19701025T040000
RRULE:FREQ=YEARLY;BYMONTH=10;BYDAY=-1SU
TZOFFSETFROM:+0300
TZOFFSETTO:+0200
TZNAME:EET
END:STANDARD
BEGIN:DAYLIGHT
DTSTART:19700329T030000
RRULE:FREQ=YEARLY;BYMONTH=3;BYDAY=-1SU
TZOFFSETFROM:+0200
TZOFFSETTO:+0300
TZNAME:EEST
END:DAYLIGHT
END:VTIMEZONE
"""


def ics(uid, title, start, end, extra="", all_day=False):
    stamp = dt.datetime.now(dt.timezone.utc).strftime("%Y%m%dT%H%M%SZ")
    if all_day:
        times = f"DTSTART;VALUE=DATE:{start:%Y%m%d}\nDTEND;VALUE=DATE:{end:%Y%m%d}\n"
    else:
        times = f"DTSTART;TZID={TZ}:{start:%Y%m%dT%H%M%S}\nDTEND;TZID={TZ}:{end:%Y%m%dT%H%M%S}\n"
    body = (f"BEGIN:VCALENDAR\nVERSION:2.0\nPRODID:-//Chronicle//dev-seed//EN\n{VTZ}BEGIN:VEVENT\nUID:{uid}\nDTSTAMP:{stamp}\n"
            f"SUMMARY:{title}\n{times}{extra}END:VEVENT\nEND:VCALENDAR\n")
    return body.replace("\n", "\r\n")


def calendar(slug, name, color):
    path = f"/{DAV_USER}/{slug}/"
    status = dav("MKCALENDAR", path, f"""<?xml version="1.0" encoding="utf-8"?>
<C:mkcalendar xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:caldav" xmlns:A="http://apple.com/ns/ical/">
<D:set><D:prop><D:displayname>{name}</D:displayname><A:calendar-color>{color}</A:calendar-color></D:prop></D:set></C:mkcalendar>""",
                 {"Content-Type": "application/xml"})
    if status not in (201, 405, 409):
        sys.exit(f"MKCALENDAR {path}: {status}")
    return path


def put(cal, uid, body):
    status = dav("PUT", f"{cal}{uid}.ics", body, {"Content-Type": "text/calendar; charset=utf-8"})
    if status not in (201, 204):
        sys.exit(f"PUT {uid}: {status}")


def seed():
    today = dt.date.today()
    monday = today - dt.timedelta(days=today.weekday())

    def at(day, hour, minute=0):
        d = monday + dt.timedelta(days=day)
        return dt.datetime(d.year, d.month, d.day, hour, minute)

    work = calendar("work", "Work", "#6366F1")
    personal = calendar("personal", "Personal", "#10B981")
    family = calendar("family", "Family", "#F59E0B")

    put(work, "standup", ics("standup@dev-seed", "Team standup", at(0, 9, 30), at(0, 9, 45),
                             "RRULE:FREQ=WEEKLY;BYDAY=MO,TU,WE,TH,FR\nLOCATION:Meet\n"))
    put(work, "planning", ics("planning@dev-seed", "Sprint planning", at(1, 11), at(1, 12, 30),
                              "LOCATION:Room Atlas\nDESCRIPTION:Plan the next two weeks.\n"
                              "ORGANIZER;CN=Me:mailto:me@example.com\n"
                              "ATTENDEE;CN=Ana;PARTSTAT=ACCEPTED:mailto:ana@example.com\n"
                              "ATTENDEE;CN=Jonas;PARTSTAT=NEEDS-ACTION:mailto:jonas@example.com\n"))
    put(work, "design-review", ics("design-review@dev-seed", "Design review", at(2, 14), at(2, 15),
                                   "DESCRIPTION:Approval queue and calendar views.\n"))
    put(work, "one-on-one", ics("one-on-one@dev-seed", "1:1 with Ana", at(3, 10), at(3, 10, 30),
                                "RRULE:FREQ=WEEKLY;BYDAY=TH\n"))
    put(work, "retro", ics("retro@dev-seed", "Retrospective", at(4, 15), at(4, 16)))
    put(work, "launch", ics("launch@dev-seed", "Release week", monday + dt.timedelta(days=7), monday + dt.timedelta(days=12), all_day=True))
    put(personal, "gym", ics("gym@dev-seed", "Gym", at(0, 18), at(0, 19), "RRULE:FREQ=WEEKLY;BYDAY=MO,WE,FR\nTRANSP:OPAQUE\n"))
    put(personal, "dentist", ics("dentist@dev-seed", "Dentist", at(2, 8), at(2, 8, 45), "CLASS:PRIVATE\nLOCATION:Clinic\n"))
    put(personal, "lunch", ics("lunch@dev-seed", "Lunch with Mia", at(3, 12, 30), at(3, 13, 30), "LOCATION:Cafe\n"))
    put(family, "dinner", ics("dinner@dev-seed", "Family dinner", at(6, 18), at(6, 20)))
    put(family, "birthday", ics("birthday@dev-seed", "Grandma's birthday", monday + dt.timedelta(days=5), monday + dt.timedelta(days=6),
                                "RRULE:FREQ=YEARLY\n", all_day=True))
    print("seeded Radicale calendars work, personal and family")


def chronicle():
    jar = http.cookiejar.CookieJar()
    opener = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(jar))
    csrf = {"token": ""}

    def call(method, path, body=None, if_match=None):
        req = urllib.request.Request(CHRONICLE + "/api/v1" + path, data=json.dumps(body).encode() if body is not None else None, method=method)
        req.add_header("Content-Type", "application/json")
        req.add_header("Origin", ORIGIN)
        if csrf["token"]:
            req.add_header("X-CSRF-Token", csrf["token"])
        if if_match:
            req.add_header("If-Match", if_match)
        try:
            with opener.open(req) as r:
                data = r.read()
                return r.status, (json.loads(data) if data else None), r.headers.get("ETag")
        except urllib.error.HTTPError as e:
            return e.code, json.loads(e.read() or b"null"), None

    status, me, _ = call("POST", "/auth/login", {"username": ADMIN, "password": PASSWORD})
    if status != 200:
        sys.exit(f"sign-in failed: {status} {me}")
    csrf["token"] = me.get("csrf_token", "")
    status, cfg, etag = call("GET", "/settings/caldav")
    cfg.update({"allow_http": True, "allowed_networks": sorted(set((cfg.get("allowed_networks") or []) + ["127.0.0.1/32"]))})
    status, body, _ = call("PUT", "/settings/caldav", cfg, etag)
    if status != 200:
        sys.exit(f"CalDAV settings: {status} {body}")
    status, body, _ = call("POST", "/accounts/caldav", {"name": "Radicale (local)", "url": RADICALE + "/", "username": DAV_USER,
                                                       "password": DAV_PASS, "email": "me@example.com"})
    if status not in (200, 201):
        sys.exit(f"connecting the account failed: {status} {body}")
    print(f"connected account {body['slug']}; Chronicle is synchronizing it")


if __name__ == "__main__":
    seed()
    chronicle()
