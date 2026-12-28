import { admin } from './api'
import { expect, expectGoodPage, signIn, test } from './fixtures'

// A form with unsaved changes while someone else saves the same record: the
// change is refused, not overwritten. Accounts need a CalDAV server.
//   CHRONICLE_TEST_CALDAV_URL=http://127.0.0.1:5232/ pnpm e2e
const CALDAV = process.env.CHRONICLE_TEST_CALDAV_URL?.replace(/\/$/, '')

test.describe('saving against a changed record', () => {
  test.skip(!CALDAV, 'set CHRONICLE_TEST_CALDAV_URL to run against a CalDAV server')

  test('an account policy and client grants changed elsewhere are not overwritten', async ({ page, baseURL }) => {
    const a = await admin(baseURL!)
    await a.update<Record<string, unknown>>('/settings/caldav', (c) => ({ ...c, allow_http: true, allowed_networks: ['127.0.0.1/32'] }))
    const account = await a.call<{ id: string }>('POST', '/accounts/caldav', { name: 'Radicale', url: `${CALDAV}/`, username: 'other', password: 'other', email: 'other@example.com' })
    expect(account.status).toBe(201)
    const client = await a.call<{ client: { id: string } }>('POST', '/mcp-clients', { name: 'Forms assistant', enabled: true })
    expect(client.status).toBe(201)

    type Policy = { policy: string; restrictions: object }
    const accountPath = `/accounts/${account.body.id}`
    const policy = async () => (await a.call<Policy>('GET', accountPath)).body.policy
    const setPolicy = async (to: string) => {
      const cur = await a.call<Policy>('GET', accountPath)
      expect((await a.call('PUT', `${accountPath}/policy`, { policy: to, restrictions: cur.body.restrictions }, cur.etag)).status).toBe(200)
    }

    await signIn(page)
    await page.goto('/calendars')
    await page.getByRole('button', { name: /^MCP policy of Radicale:/ }).click()
    const sheet = page.getByRole('dialog', { name: 'MCP policy of Radicale' })
    await sheet.getByRole('radio', { name: /^Approval required/ }).check()
    await setPolicy('read_only')
    // The live updates bring the newer version.
    await expect(sheet.getByRole('alert')).toContainText('This account changed')
    await expect(sheet.getByRole('radio', { name: /^Approval required/ })).toBeChecked()
    await expectGoodPage(page)
    await sheet.getByRole('button', { name: 'Save' }).click()
    await expect(sheet.getByRole('button', { name: 'Save' })).toBeEnabled()
    expect(await policy()).toBe('read_only')
    await sheet.getByRole('button', { name: 'Reload' }).click()
    await expect(sheet.getByRole('radio', { name: /^Read only/ })).toBeChecked()
    await sheet.getByRole('radio', { name: /^Availability only/ }).check()
    await sheet.getByRole('button', { name: 'Save' }).click()
    await expect.poll(policy).toBe('availability_only')

    const clientPath = `/mcp-clients/${client.body.client.id}`
    type Client = { account_grants: { access: string }[] | null }
    const access = async () => (await a.call<Client>('GET', clientPath)).body.account_grants?.[0]?.access ?? 'none'
    const grant = async (to: string) => {
      const cur = await a.call('GET', clientPath)
      const body = { grants: [], account_grants: [{ account: account.body.id, access: to }] }
      expect((await a.call('PUT', `${clientPath}/grants`, body, cur.etag)).status).toBe(200)
    }

    await page.goto(`/integrations?client=${client.body.client.id}&section=grants`)
    const choice = page.getByRole('combobox', { name: /^Radicale/ })
    await choice.selectOption('write')
    await grant('availability')
    await expect(page.getByRole('alert')).toContainText('This client changed')
    await expect(choice).toHaveValue('write')
    await expectGoodPage(page)
    await page.getByRole('button', { name: 'Save calendars' }).click()
    await expect(page.getByRole('button', { name: 'Save calendars' })).toBeEnabled()
    expect(await access()).toBe('availability')
    await page.getByRole('button', { name: 'Reload' }).click()
    await expect(choice).toHaveValue('availability')

    // After its own save, the next save in the same open form works.
    for (const to of ['read', 'propose']) {
      await choice.selectOption(to)
      await page.getByRole('button', { name: 'Save calendars' }).click()
      await expect(page.getByRole('button', { name: 'Save calendars' })).toHaveCount(0)
      expect(await access()).toBe(to)
    }
  })
})
