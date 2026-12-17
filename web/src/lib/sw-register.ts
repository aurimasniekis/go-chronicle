import { toast } from 'sonner'

/**
 * registerServiceWorker installs /sw.js in production builds. When a new
 * version is waiting, a toast offers to reload; the new worker only takes
 * over after the user agrees, so an open page never loses its lazy chunks.
 */
export function registerServiceWorker() {
  if (!import.meta.env.PROD || !('serviceWorker' in navigator)) return
  // A lazy screen whose chunk is gone (a deploy without a worker, or one that
  // already took over) cannot load; offer the reload instead of a broken screen.
  window.addEventListener('vite:preloadError', (e) => {
    e.preventDefault()
    offerReload('Chronicle was updated. Reload to open this screen.', () => window.location.reload())
  })
  window.addEventListener('load', async () => {
    let reg: ServiceWorkerRegistration
    try {
      reg = await navigator.serviceWorker.register('/sw.js', { scope: '/' })
    } catch {
      return // Offline support is optional; the app works without it.
    }
    watchForUpdates(reg, navigator.serviceWorker)
    // Check for updates when the app comes back to the foreground (installed PWAs live long).
    document.addEventListener('visibilitychange', () => {
      if (document.visibilityState === 'visible') void reg.update().catch(() => {})
    })
  })
}

/** One update toast at a time, whichever path raised it. */
export const UPDATE_TOAST = 'chronicle-update'

function offerReload(message: string, onReload: () => void) {
  toast(message, { id: UPDATE_TOAST, duration: Infinity, action: { label: 'Reload', onClick: onReload } })
}

/** How long to wait for the new worker to take over before reloading anyway. */
export const TAKEOVER_TIMEOUT_MS = 4000

/**
 * watchForUpdates offers a waiting worker (found now or installed later) to
 * the user. Reload hands control to it and reloads once it is in charge; if
 * another window accepted the update first, this one is told its version is
 * stale instead of being reloaded under the user. Only a page that already
 * had a worker sees an update: the first install is not one.
 */
export function watchForUpdates(reg: ServiceWorkerRegistration, sw: ServiceWorkerContainer, reload: () => void = () => window.location.reload()) {
  if (!sw.controller) {
    // First visit: nothing to update from. A later visit sees the update.
    return
  }
  let accepted = false
  let reloading = false
  const reloadOnce = () => {
    if (reloading) return
    reloading = true
    reload()
  }
  const offer = (w: ServiceWorker) =>
    offerReload('A new version of Chronicle is ready.', () => {
      accepted = true
      sw.addEventListener('controllerchange', reloadOnce, { once: true })
      w.postMessage({ type: 'SKIP_WAITING' })
      // A worker that never reports the takeover (already active, or gone) must not leave the button dead.
      setTimeout(reloadOnce, TAKEOVER_TIMEOUT_MS)
    })
  sw.addEventListener('controllerchange', () => {
    if (!accepted && !reloading) offerReload('Chronicle was updated in another window.', reloadOnce)
  })
  if (reg.waiting) offer(reg.waiting)
  reg.addEventListener('updatefound', () => {
    const w = reg.installing
    w?.addEventListener('statechange', () => {
      if (w.state === 'installed') offer(w)
    })
  })
}
