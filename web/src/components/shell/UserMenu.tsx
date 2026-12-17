import * as React from 'react'
import { useNavigate } from '@tanstack/react-router'
import { Keyboard, LogOut, ShieldCheck } from 'lucide-react'
import { Avatar } from '@/components/ui/avatar'
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuLabel, DropdownMenuRadioGroup, DropdownMenuRadioItem, DropdownMenuSeparator, DropdownMenuTrigger } from '@/components/ui/dropdown-menu'
import { useSignOut } from '@/features/auth/useSignOut'
import { openShortcutsHelp } from '@/lib/shortcuts'
import { displayName, useSession } from '@/lib/session'
import { roleLabel, strongestRole } from '@/lib/roles'
import { setTheme, useUI, type Theme } from '@/lib/ui-store'
import { cn } from '@/lib/utils'
import { THEMES } from './themes'

/** UserMenu holds the user's own settings, the theme and sign out. `compact` shows only the avatar. */
export function UserMenu({ compact, side = 'top' }: { compact?: boolean; side?: 'top' | 'right' | 'bottom' }) {
  const { data: s } = useSession()
  const navigate = useNavigate()
  const signOut = useSignOut()
  const theme = useUI((u) => u.theme)
  const name = displayName(s) || 'Account'
  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <button
          type="button"
          // Expanded, the visible name and role are the accessible name (WCAG 2.5.3).
          aria-label={compact ? `Account menu for ${name}` : undefined}
          className={cn(
            'flex min-w-0 items-center gap-2.5 rounded-md text-left transition-colors duration-150 ease-standard hover:bg-surface-hover data-[state=open]:bg-surface-hover',
            compact ? 'size-10 justify-center' : 'h-11 w-full px-2',
          )}
        >
          <Avatar name={name} size="md" />
          {!compact && (
            <span className="min-w-0 flex-1">
              <span className="block truncate text-[13px] leading-[18px] font-medium text-primary">{name}</span>
              <span className="block truncate text-micro font-normal text-muted">{roleLabel(strongestRole(s?.roles))}</span>
              <span className="sr-only">, account menu</span>
            </span>
          )}
        </button>
      </DropdownMenuTrigger>
      <DropdownMenuContent side={side} align={side === 'right' ? 'end' : 'start'} className="w-60">
        <div className="flex items-center gap-2.5 px-2.5 pt-2 pb-2.5">
          <Avatar name={name} size="lg" />
          <div className="min-w-0">
            <p className="truncate text-[13px] font-medium text-primary">{name}</p>
            <p className="truncate font-mono text-micro text-muted">@{s?.user?.username}</p>
          </div>
        </div>
        <DropdownMenuSeparator />
        <DropdownMenuItem onSelect={() => navigate({ to: '/settings/authentication' })}>
          <ShieldCheck strokeWidth={1.75} /> Password and two-factor
        </DropdownMenuItem>
        <DropdownMenuItem onSelect={openShortcutsHelp} shortcut="?" className="max-md:hidden">
          <Keyboard strokeWidth={1.75} /> Keyboard shortcuts
        </DropdownMenuItem>
        <DropdownMenuSeparator />
        <DropdownMenuLabel>Theme</DropdownMenuLabel>
        <DropdownMenuRadioGroup value={theme} onValueChange={(v) => setTheme(v as Theme)}>
          {THEMES.map((t) => (
            <DropdownMenuRadioItem key={t.value} value={t.value} onSelect={(e) => e.preventDefault()}>
              <t.icon strokeWidth={1.75} /> {t.label}
            </DropdownMenuRadioItem>
          ))}
        </DropdownMenuRadioGroup>
        <DropdownMenuSeparator />
        <DropdownMenuItem onSelect={() => void signOut()}>
          <LogOut strokeWidth={1.75} /> Sign out
        </DropdownMenuItem>
      </DropdownMenuContent>
    </DropdownMenu>
  )
}

export const ConnectionDot = React.memo(function ConnectionDot({ state }: { state: 'online' | 'offline' | 'reconnecting' }) {
  return (
    <span className="relative flex size-2 shrink-0" aria-hidden="true">
      {state === 'online' && <span className="absolute inset-0 rounded-full bg-success opacity-40 motion-safe:animate-ping [animation-duration:2.4s] [animation-iteration-count:2]" />}
      <span className={cn('relative size-2 rounded-full', state === 'online' ? 'bg-success' : state === 'reconnecting' ? 'bg-warning' : 'bg-faint')} />
    </span>
  )
})
