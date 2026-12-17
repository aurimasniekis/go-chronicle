import { test as base, expect } from '@playwright/test'
import AxeBuilder from '@axe-core/playwright'
import { startIdP, type FakeIdP } from './idp'
import { ADMIN, startServer, type ChronicleServer } from './server'
import { expectGoodPage } from './fixtures'

// Single sign-on against a fake provider: link it in Settings, sign out, sign
// back in with it, unlink it. The provider is HTTPS with a throw-away
// certificate, which the server trusts through SSL_CERT_FILE and the browser
// through ignoreHTTPSErrors.
const test = base.extend<{ idp: FakeIdP; chronicle: ChronicleServer }>({
  ignoreHTTPSErrors: true,
  idp: async ({}, use) => {
    const idp = await startIdP()
    await use(idp)
    await idp.close()
  },
  chronicle: async ({ idp }, use, info) => {
    const server = await startServer(`sso-${info.project.name}`, {
      env: {
        SSL_CERT_FILE: idp.certFile,
        CHRONICLE_AUTH_OIDC_ISSUER: idp.issuer,
        CHRONICLE_AUTH_OIDC_CLIENT_ID: idp.clientId,
        CHRONICLE_AUTH_OIDC_CLIENT_SECRET: idp.clientSecret,
        CHRONICLE_AUTH_OIDC_LABEL: 'Porch',
        CHRONICLE_AUTH_OIDC_ALLOW_PRIVATE_NETWORK: 'true',
      },
    })
    await use(server)
    await server.stop()
  },
  baseURL: async ({ chronicle }, use) => use(chronicle.url),
})

const accessible = async (page: import('@playwright/test').Page) => {
  const r = await new AxeBuilder({ page }).withTags(['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa', 'wcag22aa']).analyze()
  expect(r.violations.map((v) => `${v.id}: ${v.nodes.map((n) => n.target.join(' ')).join(', ')}`)).toEqual([])
}

test('link, sign out, sign in with single sign-on, unlink', async ({ page }) => {
  const heading = (name: string) => page.getByRole('heading', { level: 1, name })

  await page.goto('/sign-in')
  await expect(page.getByRole('link', { name: 'Continue with Porch' })).toBeVisible()
  await expectGoodPage(page)
  await page.getByLabel('Username').fill(ADMIN.username)
  await page.getByLabel('Password').fill(ADMIN.password)
  await page.getByRole('button', { name: 'Sign in', exact: true }).click()
  await expect(heading('Approvals')).toBeVisible()

  // Link.
  await page.goto('/settings/authentication')
  await expect(heading('Authentication')).toBeVisible()
  await expect(page.getByText('No account is linked yet.')).toBeVisible()
  await expectGoodPage(page)
  await page.getByRole('button', { name: 'Link Porch' }).click()
  await expect(page).toHaveURL(/\/settings\/authentication$/)
  const list = page.getByRole('list', { name: 'Linked accounts' })
  await expect(list).toBeVisible()
  await expect(list.getByRole('listitem')).toHaveCount(1)
  await expect(page.getByRole('button', { name: 'Link Porch', exact: true })).toHaveCount(0)
  await expectGoodPage(page)

  // Sign out, then back in through the provider.
  await page.goto('/')
  // From the page itself, so the request carries the origin the server checks.
  const status = await page.evaluate(async () => {
    const me = (await (await fetch('/api/v1/auth/me')).json()) as { csrf_token: string }
    return (await fetch('/api/v1/auth/logout', { method: 'POST', headers: { 'X-CSRF-Token': me.csrf_token } })).status
  })
  expect(status).toBeLessThan(300)
  await page.goto('/sign-in')
  await page.getByRole('link', { name: 'Continue with Porch' }).click()
  await expect(heading('Approvals')).toBeVisible()

  // Unlink: the sign-in with the provider counts as a recent one.
  await page.goto('/settings/authentication')
  await page.getByRole('button', { name: /^Unlink/ }).click()
  await accessible(page)
  await page.getByRole('alertdialog').getByRole('button', { name: 'Unlink', exact: true }).click()
  await expect(page.getByText('No account is linked yet.')).toBeVisible()
  await expect(page.getByRole('button', { name: 'Link Porch', exact: true })).toBeVisible()
  await expectGoodPage(page)
})

test('a failed link lands on Settings, not on the sign-in page', async ({ page }) => {
  await page.goto('/sign-in')
  await page.getByLabel('Username').fill(ADMIN.username)
  await page.getByLabel('Password').fill(ADMIN.password)
  await page.getByRole('button', { name: 'Sign in', exact: true }).click()
  await expect(page.getByRole('heading', { level: 1, name: 'Approvals' })).toBeVisible()
  await page.goto('/sign-in?sso_error=linked_elsewhere')
  await expect(page).toHaveURL(/\/settings\/authentication/)
  await expect(page.getByRole('alert').filter({ hasText: 'already linked to another user' })).toBeVisible()
  await expect(page).toHaveURL(/\/settings\/authentication$/)
  await expectGoodPage(page)
})
