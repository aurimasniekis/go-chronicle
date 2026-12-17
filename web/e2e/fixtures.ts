import path from 'node:path'
import { test as base, expect, type Page } from '@playwright/test'
import AxeBuilder from '@axe-core/playwright'
import { ADMIN, startServer, type ChronicleServer } from './server'

export { ADMIN, expect }

// The server of the spec file running now in this worker (see server.ts).
let current: { key: string; server: ChronicleServer } | undefined

/**
 * test gives every spec file, per project, its own fresh server through
 * baseURL, and fails on any console error, which includes everything the
 * Content-Security-Policy refuses.
 */
export const test = base.extend<{ consoleErrors: string[] }, { servers: void }>({
  servers: [
    async ({}, use) => {
      await use()
      await current?.server.stop()
      current = undefined
    },
    { scope: 'worker', auto: true },
  ],
  baseURL: async ({}, use, testInfo) => {
    const key = `${testInfo.project.name}-${path.basename(testInfo.file, '.spec.ts')}-${testInfo.repeatEachIndex}`
    if (current?.key !== key) {
      await current?.server.stop()
      current = undefined
      current = { key, server: await startServer(key) }
    }
    await use(current.server.url)
  },
  consoleErrors: [
    async ({ page }, use) => {
      const errors: string[] = []
      page.on('console', (m) => {
        // Refused input and missing permissions answer with 4xx, which the browser logs by itself.
        if (m.type() === 'error' && !/status of 4\d\d/.test(m.text())) errors.push(m.text())
      })
      page.on('pageerror', (e) => errors.push(e.message))
      await use(errors)
      expect(errors, 'console errors').toEqual([])
    },
    { auto: true },
  ],
})

/** isPhone is true where the tab bar replaces the sidebar. */
export const isPhone = (page: Page) => (page.viewportSize()?.width ?? 1440) < 768

export async function signIn(page: Page, who: { username: string; password: string } = ADMIN) {
  await page.goto('/sign-in')
  await page.getByLabel('Username').fill(who.username)
  await page.getByLabel('Password').fill(who.password)
  await page.getByRole('button', { name: 'Sign in', exact: true }).click()
  await expect(page.getByRole('heading', { level: 1, name: 'Approvals' })).toBeVisible()
}

/** settled waits until nothing on the page is loading or moving. */
export async function settled(page: Page) {
  await expect(page.locator('[aria-busy="true"], .animate-shimmer')).toHaveCount(0)
  await page.evaluate(() => document.fonts.ready.then(() => Promise.allSettled(document.getAnimations().filter((a) => a.effect?.getTiming().iterations !== Infinity).map((a) => a.finished))).then(() => undefined))
}

/** expectGoodPage checks accessibility (WCAG 2.2 AA), that the page does not scroll sideways, and field sizes on phones. */
export async function expectGoodPage(page: Page) {
  await settled(page)
  const r = await new AxeBuilder({ page }).withTags(['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa', 'wcag22aa']).analyze()
  expect(r.violations.map((v) => `${v.id}: ${v.nodes.map((n) => n.target.join(' ')).join(', ')}`)).toEqual([])
  const overflow = await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth)
  expect(overflow, 'sideways overflow of the page in px').toBeLessThanOrEqual(0)
  if (isPhone(page)) {
    // iOS zooms into focused text fields with smaller text; sliders and boxes are not typed in.
    const small = await page.evaluate(() =>
      [...document.querySelectorAll<HTMLElement>('input:not([type=checkbox], [type=radio], [type=range]), textarea, select')]
        .filter((el) => el.offsetParent && parseFloat(getComputedStyle(el).fontSize) < 16)
        .map((el) => el.getAttribute('aria-label') ?? el.id),
    )
    expect(small, 'fields under 16 px').toEqual([])
  }
}
