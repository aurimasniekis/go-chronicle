import { admin } from './api'
import { expect, expectGoodPage, signIn, test } from './fixtures'

// A policy saved from a sheet that was opened before someone else changed the
// account is refused and does not overwrite their change. Against a real
// CalDAV server (make radicale), as in approvals.spec.ts. Everything is invented.
const CALDAV = process.env.CHRONICLE_TEST_CALDAV_URL?.replace(/\/$/, '')
const DAV_USER = 'other'

test.describe('versioned forms', () => {
  test.skip(!CALDAV, 'set CHRONICLE_TEST_CALDAV_URL to run against a CalDAV server')

  test('an account policy changed elsewhere is not overwritten by the sheet', async ({ page, baseURL }, info) => {
    const name = `policy ${Date.now()} ${info.project.name}`
    const a = await admin(baseURL!)
    await a.update<Record<string, unknown>>('/settings/caldav', (c) => ({ ...c, allow_http: true, allowed_networks: ['127.0.0.1/32'] }))
    const made = await a.call('POST', '/accounts/caldav', { name, url: `${CALDAV}/`, username: DAV_USER, password: DAV_USER, email: 'other@example.com' })
    expect(made.status).toBe(201)
    const list = await a.call<{ items: { id: string; name: string }[] }>('GET', '/accounts')
    const id = list.body.items.find((x) => x.name === name)!.id

    await signIn(page)
    await page.goto('/calendars')
    await page.getByRole('button', { name: new RegExp(`^MCP policy of ${name}`) }).click()
    // The person's change, made on the sheet first.
    await page.getByText('Approval required', { exact: true }).click()

    // Someone else changes the same policy meanwhile.
    const cur = await a.call<{ policy: string; restrictions: Record<string, unknown> }>('GET', `/accounts/${id}`)
    const elsewhere = await a.call('PUT', `/accounts/${id}/policy`, { policy: 'auto_approve', restrictions: cur.body.restrictions }, cur.etag)
    expect(elsewhere.status).toBe(200)

    await page.getByRole('button', { name: 'Save', exact: true }).click()
    await expect(page.getByText(/Someone else changed this account after you opened it/)).toBeVisible()
    await expectGoodPage(page)
    // Refused: the other person's policy is still the one stored.
    expect((await a.call<{ policy: string }>('GET', `/accounts/${id}`)).body.policy).toBe('auto_approve')
  })
})
