import { admin } from './api'
import { expect, expectGoodPage, signIn, test } from './fixtures'

// Disabling an account says what it turns off. Everything here is invented.
const BOB = { username: 'bob', password: 'bob has a long password' }

test('the list of what disabling an account turns off', async ({ page, baseURL }) => {
  const api = await admin(baseURL!)
  type List = { items: { id: string; name: string; username?: string }[] }
  const cleanUp = async () => {
    for (const path of ['/webhooks', '/users']) {
      const { body } = await api.call<List>('GET', path)
      for (const i of body.items) if (i.username === BOB.username || i.name?.startsWith('Bob hook')) await api.call('DELETE', `${path}/${i.id}`)
    }
  }
  // A retry starts over: whatever an earlier attempt left behind goes first.
  await cleanUp()
  expect((await api.call('POST', '/users', { ...BOB, roles: ['admin'] })).status).toBe(201)
  const bob = await admin(baseURL!, BOB)
  for (let i = 1; i <= 25; i++) {
    const made = await bob.call('POST', '/webhooks', { name: `Bob hook ${i}`, url: 'https://hooks.example.com/bob', enabled: true, calendars: [], event_types: [], privacy: 'basic' })
    expect(made.status).toBe(201)
  }

  try {
    await signIn(page)
    await page.goto('/settings/users')
    const list = page.getByRole('list', { name: 'Turned off' })
    const check = async () => {
      await expect(list.getByRole('listitem')).toHaveCount(25)
      // In view without the reader scrolling to it.
      await expect(list).toBeInViewport({ ratio: 1 })
      await expectGoodPage(page)
      await page.keyboard.press('Escape')
      await expect(page.getByRole('dialog')).toHaveCount(0)
    }

    await page.getByRole('button', { name: 'Actions for bob' }).click()
    await page.getByRole('menuitem', { name: 'Disable' }).click()
    await check()

    await page.getByRole('button', { name: 'Actions for bob' }).click()
    await page.getByRole('menuitem', { name: /^(Edit|Change)/ }).click()
    await page.getByRole('switch', { name: 'May sign in' }).click()
    await check()
  } finally {
    await cleanUp()
  }
})
