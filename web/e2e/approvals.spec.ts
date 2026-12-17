import { admin, agent } from './api'
import { expect, expectGoodPage, isPhone, signIn, test } from './fixtures'

// The main flow, against a real CalDAV server (make radicale):
// an MCP client proposes an event, a person approves it in the browser and
// the event reaches the CalDAV server.
//   CHRONICLE_TEST_CALDAV_URL=http://127.0.0.1:5232/ pnpm e2e
const CALDAV = process.env.CHRONICLE_TEST_CALDAV_URL?.replace(/\/$/, '')
const DAV_USER = 'other'
const auth = 'Basic ' + Buffer.from(`${DAV_USER}:${DAV_USER}`).toString('base64')

async function dav(method: string, url: string, body?: string, headers: Record<string, string> = {}) {
  const res = await fetch(url, { method, body, headers: { Authorization: auth, ...headers } })
  return { status: res.status, text: await res.text() }
}

test.describe('approvals', () => {
  test.skip(!CALDAV, 'set CHRONICLE_TEST_CALDAV_URL to run against a CalDAV server')

  test('a proposal approved in the browser reaches the calendar', async ({ page, baseURL }, info) => {
    test.skip(isPhone(page), 'the phone layout is covered by the pages test')
    const name = `e2e${Date.now()}${info.project.name}`
    const calURL = `${CALDAV}/${DAV_USER}/${name}/`
    const made = await dav(
      'MKCALENDAR',
      calURL,
      `<?xml version="1.0"?><C:mkcalendar xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:caldav"><D:set><D:prop><D:displayname>${name}</D:displayname></D:prop></D:set></C:mkcalendar>`,
      { 'Content-Type': 'application/xml' },
    )
    expect(made.status).toBe(201)
    try {
      const a = await admin(baseURL!)
      await a.update<Record<string, unknown>>('/settings/caldav', (c) => ({ ...c, allow_http: true, allowed_networks: ['127.0.0.1/32'] }))
      const acc = await a.call('POST', '/accounts/caldav', { name: 'Radicale', url: `${CALDAV}/`, username: DAV_USER, password: DAV_USER, email: 'other@example.com' })
      expect(acc.status).toBe(201)
      const cals = await a.call<{ items: { id: string; alias: string; provider_id: string }[] }>('GET', '/calendars')
      const cal = cals.body.items.find((c) => c.provider_id.includes(name))!
      await a.update<{ restrictions: Record<string, unknown> } & Record<string, unknown>>(`/calendars/${cal.id}`, (c) => ({
        display_name: c.display_name, alias: c.alias, color_override: c.color_override, timezone_override: c.timezone_override, sync_enabled: true, visible: true,
        policy: 'approval_required', restrictions: { ...c.restrictions, allow_create: true }, publishing: c.publishing,
      }))
      const created = await a.call<{ client: { id: string }; token: string }>('POST', '/mcp-clients', { name: 'E2E assistant', enabled: true })
      const client = await a.call('GET', `/mcp-clients/${created.body.client.id}`)
      const granted = await a.call('PUT', `/mcp-clients/${created.body.client.id}/grants`, { grants: [{ calendar: cal.id, access: 'write' }] }, client.etag)
      expect(granted.status).toBe(200)

      const start = new Date(Date.now() + 2 * 24 * 3600_000)
      start.setUTCHours(9, 0, 0, 0)
      const call = await agent(baseURL!, created.body.token)
      const r = await call<{ outcome: string; proposal: { id: string } }>('POST', '/events', {
        calendar: cal.alias,
        justification: 'Booked because you asked for a kickoff.',
        idempotency_key: 'e2e-1',
        event: { title: 'Project kickoff', start: { date_time: start.toISOString() }, end: { date_time: new Date(start.getTime() + 3600_000).toISOString() } },
      })
      expect(r.outcome).toBe('pending_approval')

      await signIn(page)
      const row = page.getByRole('button', { name: /Project kickoff/ }).first()
      await expect(row).toBeVisible()
      await row.click()
      await expect(page.getByText('Booked because you asked for a kickoff.')).toBeVisible()
      await expectGoodPage(page)
      await page.getByRole('button', { name: /^Approve/ }).click()

      await expect.poll(async () => (await a.call<{ status: string }>('GET', `/proposals/${r.proposal.id}`)).body.status).toBe('applied')
      const listing = await dav('PROPFIND', calURL, undefined, { Depth: '1' })
      expect(listing.text.match(/\.ics/g)?.length).toBe(1)

      // The approved event is in the calendar view.
      await page.goto(`/calendar?date=${start.toISOString().slice(0, 10)}`)
      await expect(page.getByRole('button', { name: /Project kickoff/ }).first()).toBeVisible()
    } finally {
      await dav('DELETE', calURL)
    }
  })
})
