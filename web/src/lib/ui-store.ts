import { Store, useSelector } from '@tanstack/react-store'

export type Theme = 'dark' | 'light' | 'system'

/** Preferences of this browser. Saved to localStorage, never sent to the server. */
export interface UIState {
  sidebarCollapsed: boolean
  theme: Theme
}

const KEY = 'chronicle.ui.v1'
const defaults: UIState = { sidebarCollapsed: false, theme: 'dark' }

function load(): UIState {
  try {
    return { ...defaults, ...(JSON.parse(localStorage.getItem(KEY) ?? '{}') as Partial<UIState>) }
  } catch {
    return defaults // storage is off, or holds something else
  }
}

export const uiStore = new Store<UIState>(load())

uiStore.subscribe(() => {
  try {
    localStorage.setItem(KEY, JSON.stringify(uiStore.state))
  } catch {
    // The preference then lasts until the page is closed.
  }
})

export const useUI = <T>(select: (s: UIState) => T): T => useSelector(uiStore, select)
export const toggleSidebar = () => uiStore.setState((s) => ({ ...s, sidebarCollapsed: !s.sidebarCollapsed }))
export const setTheme = (theme: Theme) => uiStore.setState((s) => ({ ...s, theme }))

/** installTheme applies the chosen theme to the document and follows the system when asked to. */
export function installTheme() {
  const light = window.matchMedia('(prefers-color-scheme: light)')
  const apply = () => {
    const { theme } = uiStore.state
    const now = theme === 'system' ? (light.matches ? 'light' : 'dark') : theme
    document.documentElement.dataset.theme = now
    document.querySelector('meta[name="theme-color"]')?.setAttribute('content', getComputedStyle(document.documentElement).getPropertyValue('--bg-canvas').trim())
  }
  apply()
  uiStore.subscribe(apply)
  light.addEventListener('change', apply)
}
