import { admin } from './api'
import { expect, expectGoodPage, signIn, test } from './fixtures'

// Google clients: the settings page lists them, and the connect menu offers
// each usable one. Fixtures are invented; nothing reaches Google.
test('Google clients are listed, chosen when connecting, and removed', async ({ page, baseURL }) => {
  const api = await admin(baseURL!)
  // A retry starts over: whatever an earlier attempt left behind goes first.
  await api.call('DELETE', '/settings/google/clients/work')
  await api.update('/settings/google', (cur: object) => ({ ...cur, client_id: '1234-abc.apps.googleusercontent.com', client_secret: 'secret-one' }))
  const put = await api.call('PUT', '/settings/google/clients/work', { label: 'Work (Example Corp)', client_id: '5678-def.apps.googleusercontent.com', client_secret: 'secret-two' })
  expect(put.status).toBe(200)

  try {
    await signIn(page)
    await page.goto('/settings/google')
    await expect(page.getByRole('heading', { level: 1, name: 'Google' })).toBeVisible()
    const list = page.getByRole('list', { name: 'Google clients' })
    await expect(list.getByRole('listitem')).toHaveCount(2)
    await expect(list).toContainText('Work (Example Corp)')
    await expect(list).toContainText('Settings')
    await expect(list).toContainText('0 accounts')
    await expectGoodPage(page)

    // With two usable clients the connect menu has an item for each.
    await page.goto('/calendars')
    let started: unknown
    await page.route('**/api/v1/accounts/google/start', async (route) => {
      started = route.request().postDataJSON()
      await route.fulfill({ json: { url: new URL('/calendars?connected=1', baseURL!).toString() } })
    })
    await page.getByRole('button', { name: 'Connect account' }).first().click()
    await expect(page.getByRole('menuitem', { name: /^Google — / })).toHaveCount(2)
    await page.getByRole('menuitem', { name: /Work \(Example Corp\)/ }).click()
    await expect.poll(() => started).toEqual({ client: 'work' })
    await page.waitForURL(/connected=1/)

    // A client nobody uses can be removed; then the menu is as it was.
    await page.goto('/settings/google')
    await page.getByRole('button', { name: 'Actions for Work (Example Corp)' }).click()
    await page.getByRole('menuitem', { name: 'Remove' }).click()
    await page.getByRole('button', { name: 'Remove client' }).click()
    await expect(list.getByRole('listitem')).toHaveCount(1)
  } finally {
    await api.call('DELETE', '/settings/google/clients/work')
  }
})

// A callback without a session, or without the permission, ends on the
// calendars page with the reason. Nothing reaches Google.
test('A refused Google connection says why on the calendars page', async ({ page, baseURL }) => {
  const callback = '/api/v1/accounts/google/callback?code=invented&state=invented'
  const viewer = { username: 'viewer', password: 'e2e-viewer-password' }
  const api = await admin(baseURL!)
  const made = await api.call('POST', '/users', { ...viewer, roles: ['viewer'] })
  expect([201, 409]).toContain(made.status)

  // Signed out: the message is there after signing in.
  await page.goto(callback)
  await page.getByLabel('Username').fill(viewer.username)
  await page.getByLabel('Password').fill(viewer.password)
  await page.getByRole('button', { name: 'Sign in', exact: true }).click()
  await expect(page.getByText('Google did not connect: you were signed out. Connect the account again.')).toBeVisible()

  await page.goto(callback)
  await expect(page.getByText('Google did not connect: this needs the permission accounts:manage')).toBeVisible()
  await expect(page).toHaveURL(/\/calendars$/)

  // Declined at Google, as someone who may connect accounts.
  await page.context().clearCookies()
  await signIn(page)
  await page.goto('/api/v1/accounts/google/callback?error=access_denied&state=invented')
  await expect(page.getByText('Google did not connect: access was declined at Google.')).toBeVisible()
  await expect(page).toHaveURL(/\/calendars$/)
})
