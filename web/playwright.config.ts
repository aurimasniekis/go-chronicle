import { defineConfig, devices } from '@playwright/test'

// Each spec file gets its own server (e2e/server.ts through the baseURL
// fixture), so there is no webServer here.
//
// E2E_CHROMIUM_ARGS adds Chromium launch flags, separated by spaces, to every
// project, for hosts that need them (for example --no-sandbox). Unset, nothing is added.
const chromiumArgs = (process.env.E2E_CHROMIUM_ARGS ?? '').split(' ').filter(Boolean)

export default defineConfig({
  testDir: './e2e',
  outputDir: 'test-results',
  fullyParallel: false,
  workers: process.env.CI ? 1 : 3,
  retries: process.env.CI ? 1 : 0,
  reporter: process.env.CI ? [['list'], ['html', { open: 'never' }]] : 'list',
  use: {
    trace: 'retain-on-failure',
    timezoneId: 'Europe/Vilnius',
    locale: 'en-GB',
    launchOptions: { args: chromiumArgs },
  },
  projects: [
    { name: 'desktop', use: { ...devices['Desktop Chrome'], viewport: { width: 1440, height: 900 } } },
    { name: 'laptop', use: { ...devices['Desktop Chrome'], viewport: { width: 1024, height: 768 } } },
    // Size, touch and user agent of an iPhone, in Chromium.
    { name: 'phone', use: { ...devices['iPhone 14'], browserName: 'chromium', defaultBrowserType: 'chromium', viewport: { width: 390, height: 844 } } },
  ],
})
