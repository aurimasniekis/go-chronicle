import { expect, expectGoodPage, isPhone, signIn, test } from './fixtures'

// Every screen opens, without console errors, accessible and without
// sideways scrolling, on an empty server.
const pages: { path: string; heading: string | RegExp }[] = [
  { path: '/', heading: 'Approvals' },
  { path: '/calendar', heading: /\w+ \d{4}/ },
  { path: '/calendars', heading: 'Calendars' },
  { path: '/integrations', heading: 'MCP & Events' },
  { path: '/settings/general', heading: 'General' },
]

test('sign-in page', async ({ page }) => {
  await page.goto('/')
  await expect(page).toHaveURL(/\/sign-in/)
  await expectGoodPage(page)
})

test('sign-in page has no single sign-on button without OIDC configured', async ({ page }) => {
  await page.goto('/sign-in')
  await expect(page.getByLabel('Username')).toBeVisible()
  await expect(page.getByRole('link', { name: /^Continue with / })).toHaveCount(0)
})

for (const p of pages) {
  test(`${p.path} opens`, async ({ page }) => {
    await signIn(page)
    await page.goto(p.path)
    await expect(page.getByRole('heading', { level: 1, name: p.heading })).toBeVisible()
    await expectGoodPage(page)
  })
}

test('navigation reaches every main screen', async ({ page }) => {
  test.skip(isPhone(page), 'the phone tab bar is covered by the pages test')
  await signIn(page)
  for (const [link, heading] of [['Calendar', /\w+ \d{4}/], ['Calendars', 'Calendars'], ['MCP & Events', 'MCP & Events'], ['Approvals', 'Approvals']] as const) {
    await page.getByRole('navigation').getByRole('link', { name: link, exact: true }).first().click()
    await expect(page.getByRole('heading', { level: 1, name: heading })).toBeVisible()
  }
})
