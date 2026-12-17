import * as React from 'react'
import { Command } from 'cmdk'
import { Dialog as D } from 'radix-ui'
import { useNavigate } from '@tanstack/react-router'
import { CornerDownLeft, Search } from 'lucide-react'
import { Kbd, KbdCombo } from '@/components/ui/kbd'
import { useSignOut } from '@/features/auth/useSignOut'
import { useOverlayEscape } from '@/lib/overlay-stack'
import { useIsMobile, useLayoutMode } from '@/lib/platform'
import { useSession } from '@/lib/session'
import { cn } from '@/lib/utils'
import { closePalette, collectPaletteEntries, groupEntries, openPalette, useAsyncPaletteEntries, usePaletteOpen, usePaletteProviders, type PaletteEntry } from './palette'

/**
 * paletteFilter ranks an entry for the query: every word must appear in the
 * label or keywords; label prefix matches rank highest. keywords[0] is the label.
 */
export function paletteFilter(_value: string, search: string, keywords: string[] = []): number {
  const words = search.trim().toLowerCase().split(/\s+/).filter(Boolean)
  if (!words.length) return 1
  const label = (keywords[0] ?? '').toLowerCase()
  const hay = keywords.join(' ').toLowerCase()
  if (!words.every((w) => hay.includes(w))) return 0
  if (label.startsWith(words.join(' '))) return 1
  if (words.every((w) => label.split(/\s+/).some((p) => p.startsWith(w)))) return 0.8
  if (words.every((w) => label.includes(w))) return 0.6
  return 0.3
}

/** CommandPalette opens with ⌘K or Ctrl+K and covers navigation, settings and actions; full screen on phones. */
export function CommandPalette() {
  const open = usePaletteOpen()
  const mobile = useIsMobile()
  const layout = useLayoutMode()
  const { data: me } = useSession()
  const providers = usePaletteProviders()
  const navigate = useNavigate()
  const signOut = useSignOut()
  const [query, setQuery] = React.useState('')
  useOverlayEscape(open, closePalette)
  React.useEffect(() => {
    if (open) setQuery('')
  }, [open])

  const env = React.useMemo(() => ({ me, layout }), [me, layout])
  const asyncEntries = useAsyncPaletteEntries(query, env, open)
  const groups = React.useMemo(() => groupEntries([...collectPaletteEntries(env, providers), ...asyncEntries]), [env, providers, asyncEntries])

  const run = (e: PaletteEntry) => {
    closePalette()
    e.perform({ navigate: (href) => void navigate({ href }), signOut: () => void signOut() })
  }

  return (
    <D.Root open={open} onOpenChange={(o) => (o ? openPalette() : closePalette())}>
      <D.Portal>
        <D.Overlay className="fixed inset-0 z-[60] bg-scrim data-[state=closed]:animate-fade-out data-[state=open]:animate-fade-in max-md:hidden" />
        <D.Content
          aria-describedby={undefined}
          onEscapeKeyDown={(e) => e.preventDefault()}
          className={cn(
            'fixed z-[60] flex flex-col overflow-hidden outline-none',
            mobile
              ? 'inset-0 bg-canvas pt-[env(safe-area-inset-top)] data-[state=closed]:animate-fade-out data-[state=open]:animate-fade-in'
              : 'top-[14vh] left-1/2 max-h-[min(70vh,560px)] w-[min(640px,calc(100vw-2rem))] -translate-x-1/2 rounded-xl bg-surface shadow-float data-[state=closed]:animate-pop-out data-[state=open]:animate-pop-in',
          )}
        >
          <D.Title className="sr-only">Command palette</D.Title>
          <Command label="Command palette" loop filter={paletteFilter} className="flex min-h-0 flex-1 flex-col">
            <div className={cn('flex shrink-0 items-center gap-3 border-b border-subtle px-4', mobile ? 'h-14' : 'h-[52px]')}>
              <Search className="size-[18px] shrink-0 text-muted" strokeWidth={1.75} aria-hidden="true" />
              <Command.Input
                value={query}
                onValueChange={setQuery}
                autoFocus
                placeholder="Jump to a page or run a command…"
                className="h-full min-w-0 flex-1 bg-transparent text-[15px] text-primary outline-none placeholder:text-muted"
              />
              {mobile ? (
                <button type="button" onClick={closePalette} className="-mr-1 h-10 shrink-0 rounded-md px-2 text-[15px] font-medium text-accent-fg">
                  Cancel
                </button>
              ) : (
                <Kbd>Esc</Kbd>
              )}
            </div>
            <Command.List
              className={cn(
                'min-h-0 flex-1 overflow-y-auto overscroll-contain p-2 outline-none',
                '[&_[cmdk-group-heading]]:px-2.5 [&_[cmdk-group-heading]]:pt-2.5 [&_[cmdk-group-heading]]:pb-1.5 [&_[cmdk-group-heading]]:text-micro [&_[cmdk-group-heading]]:text-muted',
                mobile && 'pb-[max(0.5rem,env(safe-area-inset-bottom))]',
              )}
            >
              <Command.Empty className="px-3 py-10 text-center text-[13px] text-muted">No matches.</Command.Empty>
              {groups.map(([group, entries]) => (
                <Command.Group key={group} heading={group}>
                  {entries.map((e) => (
                    <PaletteItem key={e.id} value={e.id} keywords={[e.label, ...(e.keywords ?? []), e.description ?? '']} onSelect={() => run(e)}>
                      <e.icon className="size-4 shrink-0 text-muted group-data-[selected=true]/item:text-accent-fg" strokeWidth={1.75} aria-hidden="true" />
                      <span className="min-w-0 flex-1 truncate">
                        {e.label}
                        {e.description && <span className="ml-2 text-muted max-md:hidden">{e.description}</span>}
                      </span>
                      {e.shortcut && !mobile && <KbdCombo combo={e.shortcut} className="shrink-0" />}
                    </PaletteItem>
                  ))}
                </Command.Group>
              ))}
            </Command.List>
            {!mobile && (
              <div className="flex shrink-0 items-center gap-4 border-t border-subtle px-4 py-2.5 text-micro text-muted">
                <span className="flex items-center gap-1.5">
                  <Kbd>↑</Kbd>
                  <Kbd>↓</Kbd> navigate
                </span>
                <span className="flex items-center gap-1.5">
                  <Kbd>
                    <CornerDownLeft className="size-3" aria-hidden="true" />
                  </Kbd>{' '}
                  open
                </span>
                <span className="ml-auto flex items-center gap-1.5">
                  <KbdCombo combo="mod+k" /> toggle
                </span>
              </div>
            )}
          </Command>
        </D.Content>
      </D.Portal>
    </D.Root>
  )
}

function PaletteItem({ className, ...props }: React.ComponentProps<typeof Command.Item>) {
  return (
    <Command.Item
      className={cn(
        'group/item flex h-10 cursor-default items-center gap-3 rounded-md px-2.5 text-[14px] text-secondary select-none',
        'data-[selected=true]:bg-surface-hover data-[selected=true]:text-primary data-[disabled=true]:opacity-45 pointer-coarse:h-12',
        className,
      )}
      {...props}
    />
  )
}
