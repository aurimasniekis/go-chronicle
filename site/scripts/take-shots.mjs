// Adapted from the sibling project go-playhead's site/scripts/take-shots.mjs (Apache-2.0, same author).
// Takes the screenshots in public/screenshots from the real web interface: a throwaway Radicale CalDAV server in Docker
// holds sample calendars with invented events, a fresh Chronicle synchronizes them, and a sample MCP client proposes
// changes through the agent API. Nothing here is anyone's real calendar, and no token or secret is shown.
//
// Needs: the binary with the web interface embedded (make web build), the web dependencies (Playwright) and
// Playwright's Chromium (cd web && pnpm exec playwright install chromium), and Docker. Run it with: make site-shots
//   CHRONICLE_BIN        the binary (default bin/chronicle)
//   SHOTS_BROWSER_ARGS   Chromium flags, space separated, when your environment needs them
import { spawn, execFileSync } from 'node:child_process';
import { createRequire } from 'node:module';
import crypto from 'node:crypto';
import fs from 'node:fs';
import net from 'node:net';
import os from 'node:os';
import path from 'node:path';
import { parse } from 'yaml';

const root = path.resolve(import.meta.dirname, '..', '..');
const out = path.join(root, 'site', 'public', 'screenshots');
const bin = process.env.CHRONICLE_BIN ?? path.join(root, 'bin', 'chronicle');
if (!fs.existsSync(bin)) throw new Error(`${bin} is missing: run make web build first`);
const { chromium } = createRequire(path.join(root, 'web', 'package.json'))('@playwright/test');
const spec = parse(fs.readFileSync(path.join(root, 'api', 'openapi.yaml'), 'utf8'));

const TZ = 'Europe/Vilnius';
const tmp = fs.mkdtempSync(path.join(os.tmpdir(), 'chronicle-shots-'));
const password = crypto.randomBytes(18).toString('base64url');
const radicaleName = `chronicle-shots-radicale-${process.pid}`;
const children = [];
let radicaleStarted = false;

const stop = () => {
  for (const c of children) c.kill('SIGTERM');
  if (radicaleStarted) {
    try {
      execFileSync('docker', ['rm', '-f', radicaleName], { stdio: 'ignore' });
    } catch {}
    radicaleStarted = false;
  }
  fs.rmSync(tmp, { recursive: true, force: true });
};
process.on('exit', stop);
process.on('SIGINT', () => process.exit(130));

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
function freePort() {
  return new Promise((resolve, reject) => {
    const s = net.createServer();
    s.on('error', reject);
    s.listen(0, '127.0.0.1', () => {
      const { port } = s.address();
      s.close(() => resolve(port));
    });
  });
}
async function waitFor(what, ok, tries = 150) {
  for (let i = 0; i < tries; i++) {
    try {
      if (await ok()) return;
    } catch {}
    await sleep(200);
  }
  throw new Error('timed out waiting for ' + what);
}

// ---- The CalDAV server and its sample calendars ----

const DAV_USER = 'chronicle'; // a user of deploy/radicale/users
const davAuth = 'Basic ' + Buffer.from(`${DAV_USER}:${DAV_USER}`).toString('base64');
let dav;
async function davCall(method, p, body, headers = {}) {
  const res = await fetch(dav + p, { method, body, headers: { Authorization: davAuth, ...headers } });
  await res.arrayBuffer();
  return res.status;
}

const VTZ = `BEGIN:VTIMEZONE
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
`;
const pad = (n) => String(n).padStart(2, '0');
const ymd = (d) => `${d.getFullYear()}${pad(d.getMonth() + 1)}${pad(d.getDate())}`;
const local = (d) => `${ymd(d)}T${pad(d.getHours())}${pad(d.getMinutes())}00`;
function ics(uid, title, start, end, extra = '', allDay = false) {
  const stamp = new Date().toISOString().replace(/[-:]/g, '').replace(/\.\d+Z$/, 'Z');
  const times = allDay
    ? `DTSTART;VALUE=DATE:${ymd(start)}\nDTEND;VALUE=DATE:${ymd(end)}\n`
    : `DTSTART;TZID=${TZ}:${local(start)}\nDTEND;TZID=${TZ}:${local(end)}\n`;
  return `BEGIN:VCALENDAR\nVERSION:2.0\nPRODID:-//Chronicle//site screenshots//EN\n${VTZ}BEGIN:VEVENT\nUID:${uid}\nDTSTAMP:${stamp}\nSUMMARY:${title}\n${times}${extra}END:VEVENT\nEND:VCALENDAR\n`.replace(/\n/g, '\r\n');
}

// Dates are wall-clock times in Europe/Vilnius in the coming week, so every proposal is still in the future; the date
// of this script's machine only picks the week.
const today = new Date();
const monday = new Date(today.getFullYear(), today.getMonth(), today.getDate() - ((today.getDay() + 6) % 7) + 7);
const at = (day, h, m = 0) => new Date(monday.getFullYear(), monday.getMonth(), monday.getDate() + day, h, m);
const day = (n) => new Date(monday.getFullYear(), monday.getMonth(), monday.getDate() + n);
// An RFC 3339 time with Vilnius' offset for a wall-clock time this week.
function vilnius(d) {
  const fmt = new Intl.DateTimeFormat('en-GB', { timeZone: TZ, timeZoneName: 'longOffset' });
  const guess = new Date(Date.UTC(d.getFullYear(), d.getMonth(), d.getDate(), d.getHours(), d.getMinutes()));
  const off = fmt.formatToParts(guess).find((p) => p.type === 'timeZoneName').value.replace('GMT', '') || '+00:00';
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T${pad(d.getHours())}:${pad(d.getMinutes())}:00${off}`;
}

async function seedCalDAV() {
  const calendar = async (slug, name, color) => {
    const p = `/${DAV_USER}/${slug}/`;
    const s = await davCall(
      'MKCALENDAR',
      p,
      `<?xml version="1.0" encoding="utf-8"?><C:mkcalendar xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:caldav" xmlns:A="http://apple.com/ns/ical/"><D:set><D:prop><D:displayname>${name}</D:displayname><A:calendar-color>${color}</A:calendar-color></D:prop></D:set></C:mkcalendar>`,
      { 'Content-Type': 'application/xml' },
    );
    if (s !== 201) throw new Error(`MKCALENDAR ${p}: ${s}`);
    return p;
  };
  const put = async (cal, uid, body) => {
    const s = await davCall('PUT', `${cal}${uid}.ics`, body, { 'Content-Type': 'text/calendar; charset=utf-8' });
    if (s !== 201 && s !== 204) throw new Error(`PUT ${uid}: ${s}`);
  };
  const work = await calendar('work', 'Work', '#6366F1');
  const personal = await calendar('personal', 'Personal', '#10B981');
  const family = await calendar('family', 'Family', '#F59E0B');

  await put(work, 'standup', ics('standup@shots', 'Team standup', at(0, 9, 30), at(0, 9, 45), 'RRULE:FREQ=WEEKLY;BYDAY=MO,TU,WE,TH,FR\nLOCATION:Meet\n'));
  await put(work, 'planning', ics('planning@shots', 'Sprint planning', at(1, 11), at(1, 12, 30),
    'LOCATION:Room Atlas\nDESCRIPTION:Plan the next two weeks.\nORGANIZER;CN=Me:mailto:me@example.com\n' +
    'ATTENDEE;CN=Ana;PARTSTAT=ACCEPTED:mailto:ana@example.com\nATTENDEE;CN=Jonas;PARTSTAT=NEEDS-ACTION:mailto:jonas@example.com\n'));
  await put(work, 'design-review', ics('design-review@shots', 'Design review', at(2, 14), at(2, 15), 'LOCATION:Room Atlas\nDESCRIPTION:Approval queue and calendar views.\n'));
  await put(work, 'one-on-one', ics('one-on-one@shots', '1:1 with Ana', at(3, 10), at(3, 10, 30), 'RRULE:FREQ=WEEKLY;BYDAY=TH\n'));
  await put(work, 'customer-call', ics('customer-call@shots', 'Customer call', at(3, 15), at(3, 16), 'LOCATION:Meet\n'));
  await put(work, 'retro', ics('retro@shots', 'Retrospective', at(4, 15), at(4, 16)));
  await put(work, 'launch', ics('launch@shots', 'Release week', day(7), day(12), '', true));
  await put(personal, 'gym', ics('gym@shots', 'Gym', at(0, 18), at(0, 19), 'RRULE:FREQ=WEEKLY;BYDAY=MO,WE,FR\n'));
  await put(personal, 'dentist', ics('dentist@shots', 'Dentist', at(2, 8), at(2, 8, 45), 'CLASS:PRIVATE\nLOCATION:Clinic\n'));
  await put(personal, 'lunch', ics('lunch@shots', 'Lunch with Mia', at(3, 12, 30), at(3, 13, 30), 'LOCATION:Cafe\n'));
  await put(family, 'dinner', ics('dinner@shots', 'Family dinner', at(6, 18), at(6, 20)));
  await put(family, 'school', ics('school@shots', 'School concert', at(4, 17, 30), at(4, 19)));
  await put(family, 'birthday', ics('birthday@shots', "Grandma's birthday", day(5), day(6), 'RRULE:FREQ=YEARLY\n', true));
}

// ---- Chronicle ----

let base;
let cookie = '';
let csrf = '';
async function api(method, p, body, ifMatch) {
  const res = await fetch(base + '/api/v1' + p, {
    method,
    body: body === undefined ? undefined : JSON.stringify(body),
    headers: {
      'Content-Type': 'application/json',
      Origin: base,
      ...(cookie ? { Cookie: cookie } : {}),
      ...(csrf ? { 'X-CSRF-Token': csrf } : {}),
      ...(ifMatch ? { 'If-Match': ifMatch } : {}),
    },
  });
  const text = await res.text();
  const json = text ? JSON.parse(text) : undefined;
  if (!res.ok) throw new Error(`${method} ${p}: ${res.status} ${text}`);
  return { body: json, etag: res.headers.get('etag') ?? '', res };
}
async function update(p, change) {
  const cur = await api('GET', p);
  return (await api('PUT', p, change(cur.body), cur.etag)).body;
}
let agentToken;
async function agent(method, p, body) {
  const res = await fetch(base + '/agent/v1' + p, {
    method,
    body: body === undefined ? undefined : JSON.stringify(body),
    headers: { 'Content-Type': 'application/json', Authorization: `Bearer ${agentToken}` },
  });
  const text = await res.text();
  if (!res.ok) throw new Error(`agent ${method} ${p}: ${res.status} ${text}`);
  return JSON.parse(text);
}

// The fields a calendar update takes, from the API document, so the script follows the API.
const calendarFields = Object.keys(spec.components.schemas.CatalogCalendarUpdate.properties);
const configure = (id, change) =>
  update(`/calendars/${id}`, (c) => ({ ...Object.fromEntries(calendarFields.map((k) => [k, c[k] ?? ''])), ...change(c) }));

async function arrange() {
  const login = await api('POST', '/auth/login', { username: 'admin', password });
  cookie = login.res.headers.getSetCookie().map((c) => c.split(';')[0]).join('; ');
  csrf = login.body.csrf_token;

  await update('/settings/general', (g) => ({ ...g, timezone: TZ }));
  await update('/settings/caldav', (c) => ({ ...c, allow_http: true, allowed_networks: ['127.0.0.1/32'] }));
  await api('POST', '/accounts/caldav', { name: 'Home server', url: dav + '/', username: DAV_USER, password: DAV_USER, email: 'me@example.com' });
  let cals = [];
  await waitFor('the first synchronization', async () => {
    cals = (await api('GET', '/calendars')).body.items;
    return cals.length === 3 && cals.every((c) => c.sync?.initial_done);
  });
  const byName = Object.fromEntries(cals.map((c) => [c.name, c]));
  const work = byName.Work;

  // The account's policy covers its calendars, also those found later; Work follows it, Personal and Family set
  // their own.
  const account = (await api('GET', '/accounts')).body.items[0];
  const acc = await api('GET', `/accounts/${account.id}`);
  await api('PUT', `/accounts/${account.id}/policy`, {
    policy: 'approval_required',
    restrictions: { ...acc.body.restrictions, conflicts: 'require_approval', hidden_fields: ['attendees'] },
  }, acc.etag);
  await configure(work.id, (c) => ({
    alias: 'work',
    policy_source: 'account',
    publishing: { ...c.publishing, enabled: true, privacy: 'basic' },
  }));
  await configure(byName.Personal.id, () => ({ alias: 'personal', policy_source: 'calendar', policy: 'availability_only' }));
  await configure(byName.Family.id, () => ({ alias: 'family', policy_source: 'calendar', policy: 'read_only' }));

  const created = await api('POST', '/mcp-clients', {
    name: 'Scheduling assistant',
    description: 'Books and moves meetings for me',
    enabled: true,
    rate_per_minute: 60,
  });
  agentToken = created.body.token;
  const clientId = created.body.client.id;
  const client = await api('GET', `/mcp-clients/${clientId}`);
  await api('PUT', `/mcp-clients/${clientId}/grants`, {
    account_grants: [{ account: account.id, access: 'write' }],
    grants: [
      { calendar: byName.Personal.id, access: 'availability' },
      { calendar: byName.Family.id, access: 'read' },
    ],
  }, client.etag);

  // The agent asks for changes; with approval_required they wait for a person.
  const events = await agent('GET', `/events?calendars=work&from=${encodeURIComponent(vilnius(day(0)))}&to=${encodeURIComponent(vilnius(day(7)))}`);
  const find = (title) => events.events.find((e) => e.content?.title === title);
  const t = (d) => ({ date_time: vilnius(d), time_zone: TZ });
  const moved = await agent('PATCH', `/events/${encodeURIComponent(find('Design review').ref)}`, {
    changes: { start: t(at(2, 16)), end: t(at(2, 17)) },
    justification: 'Ana asked to move the design review after her customer workshop, which runs until 15:30.',
    idempotency_key: 'shots-move-design-review',
  });
  await agent('POST', '/events', {
    calendar: 'work',
    event: { title: 'Quarterly planning', location: 'Room Atlas', start: t(at(4, 10)), end: t(at(4, 12)) },
    justification: 'You asked for two hours with the team before the release week; Friday morning is the first free slot.',
    idempotency_key: 'shots-quarterly-planning',
  });
  await agent('POST', '/events', {
    calendar: 'work',
    event: { title: 'Interview: backend engineer', start: t(at(3, 15, 30)), end: t(at(3, 16, 30)) },
    justification: 'The recruiter offered Thursday afternoon. It overlaps the customer call, so I am asking first.',
    idempotency_key: 'shots-interview',
  });
  const approved = await agent('POST', '/events', {
    calendar: 'work',
    event: { title: 'Focus time', start: t(at(1, 14)), end: t(at(1, 16)) },
    justification: 'You wanted two hours on Tuesday afternoon without meetings.',
    idempotency_key: 'shots-focus-time',
  });
  const p = await api('GET', `/proposals/${approved.proposal.id}`);
  await api('POST', `/proposals/${approved.proposal.id}/approve`, { note: 'Fine.' }, p.etag);
  await waitFor('the approved proposal to apply', async () => (await api('GET', `/proposals/${approved.proposal.id}`)).body.status === 'applied');

  return { workId: work.id, clientId, movedId: moved.proposal.id };
}

try {
  // A Radicale with nothing stored, so the account holds only the calendars made here.
  const davPort = await freePort();
  execFileSync('docker', [
    'run', '-d', '--rm', '--name', radicaleName, '-p', `127.0.0.1:${davPort}:5232`,
    '-v', `${path.join(root, 'deploy', 'radicale', 'config')}:/config/config:ro`,
    '-v', `${path.join(root, 'deploy', 'radicale', 'users')}:/config/users:ro`,
    'tomsquest/docker-radicale:latest',
  ], { stdio: ['ignore', 'ignore', 'inherit'] });
  radicaleStarted = true;
  dav = `http://127.0.0.1:${davPort}`;
  await waitFor('Radicale', async () => (await fetch(dav + '/', { headers: { Authorization: davAuth } })).ok);
  await seedCalDAV();

  const port = await freePort();
  base = `http://127.0.0.1:${port}`;
  const env = Object.fromEntries(Object.entries(process.env).filter(([k]) => !k.startsWith('CHRONICLE_')));
  const server = spawn(bin, ['serve'], {
    cwd: tmp,
    stdio: ['ignore', 'ignore', 'inherit'],
    env: {
      ...env,
      TZ,
      CHRONICLE_HTTP_LISTEN: `127.0.0.1:${port}`,
      CHRONICLE_HTTP_EXTERNAL_URL: base,
      CHRONICLE_DATA_DIR: path.join(tmp, 'data'),
      CHRONICLE_BOOTSTRAP_USERNAME: 'admin',
      CHRONICLE_BOOTSTRAP_PASSWORD: password,
      CHRONICLE_LOG_LEVEL: 'warn',
    },
  });
  children.push(server);
  await waitFor('Chronicle', async () => (await fetch(base + '/readyz')).ok);
  const ids = await arrange();

  fs.mkdirSync(out, { recursive: true });
  const args = (process.env.SHOTS_BROWSER_ARGS ?? '').split(/\s+/).filter(Boolean);
  const browser = await chromium.launch({ args });
  for (const theme of ['dark', 'light']) {
    const ctx = await browser.newContext({
      viewport: { width: 1440, height: 900 },
      deviceScaleFactor: 1,
      timezoneId: TZ,
      locale: 'en-GB',
      colorScheme: theme,
    });
    await ctx.addInitScript((t) => localStorage.setItem('chronicle.ui.v1', JSON.stringify({ theme: t })), theme);
    const page = await ctx.newPage();
    const settled = async () => {
      await page.locator('[aria-busy="true"], .animate-shimmer').first().waitFor({ state: 'detached', timeout: 15000 }).catch(() => {});
      await page.evaluate(() => document.fonts.ready);
      await page.waitForTimeout(800);
    };
    const shot = async (name) => {
      await settled();
      // A sheet focuses its first button, which shows a focus ring and a tooltip: not part of the picture.
      await page.evaluate(() => document.activeElement instanceof HTMLElement && document.activeElement.blur());
      await page.mouse.move(0, 0);
      await page.waitForTimeout(400);
      await page.screenshot({ path: path.join(out, `${name}-${theme}.png`) });
      console.log('shot', `${name}-${theme}`);
    };

    await page.goto(base + '/sign-in');
    await page.getByLabel('Username').fill('admin');
    await page.getByLabel('Password').fill(password);
    await page.getByRole('button', { name: 'Sign in', exact: true }).click();
    await page.getByRole('heading', { level: 1, name: 'Approvals' }).waitFor();

    await page.goto(base + '/');
    await page.getByRole('button', { name: /Quarterly planning/ }).first().waitFor();
    await shot('approvals');

    await page.goto(base + `/?proposal=${ids.movedId}`);
    await page.getByText('Ana asked to move the design review', { exact: false }).first().waitFor();
    await shot('proposal');

    await page.goto(base + `/calendar?date=${monday.getFullYear()}-${pad(monday.getMonth() + 1)}-${pad(monday.getDate())}`);
    await page.getByRole('button', { name: /Sprint planning/ }).first().waitFor();
    await shot('calendar');

    await page.goto(base + '/calendars');
    await page.getByText('Home server').first().waitFor();
    await shot('calendars');

    await page.getByRole('button', { name: /^MCP policy of Home server/ }).click();
    await page.getByRole('dialog').first().waitFor();
    await shot('account-policy');

    await page.goto(base + `/calendars?calendar=${ids.workId}`);
    await page.getByRole('dialog').first().waitFor();
    await shot('calendar-policy');

    await page.goto(base + `/integrations?client=${ids.clientId}&section=grants`);
    await page.getByRole('dialog').first().waitFor();
    await shot('mcp-client');

    await page.goto(base + '/integrations?tab=catalogue');
    await page.getByText('event.rescheduled').first().waitFor();
    await shot('event-catalogue');
    await ctx.close();

    // A 390 px wide window, not a phone.
    const phone = await browser.newContext({
      viewport: { width: 390, height: 844 },
      deviceScaleFactor: 2,
      isMobile: true,
      hasTouch: true,
      timezoneId: TZ,
      locale: 'en-GB',
      colorScheme: theme,
    });
    await phone.addInitScript((t) => localStorage.setItem('chronicle.ui.v1', JSON.stringify({ theme: t })), theme);
    const mobile = await phone.newPage();
    await mobile.goto(base + '/sign-in');
    await mobile.getByLabel('Username').fill('admin');
    await mobile.getByLabel('Password').fill(password);
    await mobile.getByRole('button', { name: 'Sign in', exact: true }).click();
    await mobile.getByRole('heading', { level: 1, name: 'Approvals' }).waitFor();
    const phoneShot = async (name) => {
      await mobile.locator('[aria-busy="true"], .animate-shimmer').first().waitFor({ state: 'detached', timeout: 15000 }).catch(() => {});
      await mobile.evaluate(() => document.fonts.ready);
      await mobile.waitForTimeout(1000);
      await mobile.screenshot({ path: path.join(out, `phone-${name}-${theme}.png`) });
      console.log('shot', `phone-${name}-${theme}`);
    };
    await mobile.getByRole('button', { name: /Quarterly planning/ }).first().waitFor();
    await phoneShot('approvals');
    await mobile.goto(base + `/?proposal=${ids.movedId}`);
    await mobile.getByText('Ana asked to move the design review', { exact: false }).first().waitFor();
    await phoneShot('proposal');
    await phone.close();
  }
  await browser.close();
} finally {
  stop();
}
