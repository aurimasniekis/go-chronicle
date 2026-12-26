// Fails the build when the service worker would not precache index.html. Workbox only warns when its globs match
// nothing, but src/sw.ts needs that entry: without it the worker does not register and the app does not open offline.
import { readFileSync } from 'node:fs'

const sw = readFileSync(new URL('../../internal/webui/dist/sw.js', import.meta.url), 'utf8')
if (!/["']?\burl["']?\s*:\s*["']index\.html["']/.test(sw)) {
  console.error('check-precache: index.html is missing from the precache in internal/webui/dist/sw.js')
  process.exit(1)
}
