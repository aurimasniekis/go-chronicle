import * as React from 'react'
import { useNavigate } from '@tanstack/react-router'
import { installKeyboardVars } from '@/lib/keyboard'
import { useLayoutMode } from '@/lib/platform'
import { useSession } from '@/lib/session'
import { installShortcuts, openShortcutsHelp, register, useShortcut } from '@/lib/shortcuts'
import { toggleSidebar, useUI } from '@/lib/ui-store'
import { cn } from '@/lib/utils'
import { CommandPalette } from './CommandPalette'
import { mainNav, visible } from './nav'
import { togglePalette } from './palette'
import { ShortcutsHelp } from './ShortcutsHelp'
import { Sidebar } from './Sidebar'
import { TabBar } from './TabBar'

/**
 * AppShell surrounds every signed-in page: a sidebar from 1024 px, an icon
 * rail from 768 px, a tab bar below that, the command palette and the help for
 * shortcuts.
 */
export function AppShell({ children }: { children: React.ReactNode }) {
  const mode = useLayoutMode()
  const collapsedPref = useUI((s) => s.sidebarCollapsed)
  const mobile = mode === 'mobile'
  React.useEffect(installShortcuts, [])
  React.useEffect(installKeyboardVars, [])
  useGlobalShortcuts(mode === 'desktop')

  return (
    <div className="flex min-h-dvh">
      <a href="#main" className="sr-only-focusable fixed top-2 left-2 z-[90] rounded-md bg-accent-solid px-3 py-1.5 text-[13px] font-medium text-on-accent">
        Skip to content
      </a>
      {!mobile && <Sidebar collapsed={mode === 'rail' || collapsedPref} canToggle={mode === 'desktop'} />}
      <main id="main" tabIndex={-1} className={cn('min-w-0 flex-1 outline-none', mobile ? 'pt-[env(safe-area-inset-top)] pb-[calc(var(--tabbar-height)+env(safe-area-inset-bottom)+16px)]' : 'pb-12')}>
        {children}
      </main>
      {mobile && <TabBar />}
      <CommandPalette />
      <ShortcutsHelp />
    </div>
  )
}

function useGlobalShortcuts(desktop: boolean) {
  const navigate = useNavigate()
  const { data: me } = useSession()
  useShortcut('mod+k', togglePalette, { description: 'Command palette', scope: 'General', allowInOverlay: true })
  useShortcut('?', openShortcutsHelp, { description: 'Keyboard shortcuts', scope: 'General' })
  useShortcut('[', toggleSidebar, { description: 'Toggle sidebar', scope: 'General' }, desktop)
  React.useEffect(() => {
    const off = visible(mainNav, me).map((n) => register(n.shortcut, () => void navigate({ to: n.to }), { description: `Go to ${n.label}`, scope: 'Navigation' }))
    return () => off.forEach((f) => f())
  }, [me, navigate])
}
