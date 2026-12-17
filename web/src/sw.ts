/// <reference lib="webworker" />
/**
 * Chronicle's service worker (built by vite-plugin-pwa with injectManifest).
 *
 * It precaches the built assets and answers page navigations with the cached
 * index.html, so the installed app opens its shell at once and offline.
 * Nothing the server answers itself (the API, sign-in, MCP,
 * Terralink, health) is cached or intercepted; those go to the network.
 */
import { cleanupOutdatedCaches, createHandlerBoundToURL, precacheAndRoute } from 'workbox-precaching'
import { NavigationRoute, registerRoute } from 'workbox-routing'

declare const self: ServiceWorkerGlobalScope

/** Paths the worker never answers, not even for navigations. */
const NETWORK_ONLY = [/^\/api\//, /^\/mcp/, /^\/terralink\//, /^\/healthz/, /^\/readyz/, /^\/metrics/, /^\/sign-in/, /^\/\.well-known\//]

cleanupOutdatedCaches()
precacheAndRoute(self.__WB_MANIFEST)

registerRoute(new NavigationRoute(createHandlerBoundToURL('/index.html'), { denylist: NETWORK_ONLY }))

// The page asks a waiting worker to take over after the user accepts the update.
self.addEventListener('message', (event) => {
  if ((event.data as { type?: string } | undefined)?.type === 'SKIP_WAITING') void self.skipWaiting()
})
