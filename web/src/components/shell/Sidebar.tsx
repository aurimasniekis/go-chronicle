import { Link } from '@tanstack/react-router'
import { PanelLeftClose, PanelLeftOpen, Search } from 'lucide-react'
import { Logo } from '@/components/brand/Logo'
import { IconButton } from '@/components/ui/button'
import { KbdCombo } from '@/components/ui/kbd'
import { Tooltip } from '@/components/ui/tooltip'
import { useConnection } from '@/lib/connection'
import { useSession } from '@/lib/session'
import { toggleSidebar } from '@/lib/ui-store'
import { cn } from '@/lib/utils'
import { mainNav, visible, type NavItem } from './nav'
import { openPalette } from './palette'
import { ConnectionDot, UserMenu } from './UserMenu'

/** Sidebar holds the navigation, the command palette, the connection and the user menu. `collapsed` is the icon rail. */
export function Sidebar({ collapsed, canToggle }: { collapsed: boolean; canToggle: boolean }) {
  const { data: me } = useSession()
  const conn = useConnection()
  return (
    <aside
      aria-label="Sidebar"
      className={cn(
        'sticky top-0 flex h-dvh shrink-0 flex-col border-r border-subtle bg-sidebar transition-[width] duration-200 ease-standard',
        collapsed ? 'w-[var(--rail-width)]' : 'w-[var(--sidebar-width)]',
      )}
    >
      <div className={cn('flex h-14 shrink-0 items-center', collapsed ? 'justify-center' : 'justify-between pr-2.5 pl-5')}>
        <Link to="/" aria-label="Chronicle, go to Home" className="rounded-md">
          <Logo variant={collapsed ? 'mark' : 'full'} size={collapsed ? 24 : 22} title="" />
        </Link>
        {canToggle && !collapsed && <IconButton label="Collapse sidebar" shortcut="[" icon={<PanelLeftClose />} size="icon-sm" onClick={toggleSidebar} tooltipSide="right" />}
      </div>

      <div className={cn('shrink-0 pb-3', collapsed ? 'flex justify-center' : 'px-3')}>
        {collapsed ? (
          <IconButton label="Search" shortcut="mod+k" icon={<Search />} variant="secondary" onClick={openPalette} tooltipSide="right" className="size-10" />
        ) : (
          <button
            type="button"
            onClick={openPalette}
            className="flex h-9 w-full items-center gap-2.5 rounded-md border border-default bg-surface pr-1.5 pl-2.5 text-[13px] text-muted transition-colors duration-150 ease-standard hover:border-strong hover:text-secondary"
          >
            <Search className="size-3.5" strokeWidth={1.75} aria-hidden="true" />
            <span className="flex-1 text-left">Search</span>
            <KbdCombo combo="mod+k" />
          </button>
        )}
      </div>

      <nav aria-label="Primary" className={cn('min-h-0 flex-1 overflow-y-auto', collapsed ? 'px-2.5' : 'px-3 pb-4')}>
        <ul className="flex flex-col gap-px">
          {visible(mainNav, me).map((n) => (
            <li key={n.id}>
              <NavLink item={n} collapsed={collapsed} />
            </li>
          ))}
        </ul>
      </nav>

      <div className={cn('shrink-0 border-t border-subtle', collapsed ? 'flex flex-col items-center gap-1 py-2.5' : 'px-3 pt-2.5 pb-3')}>
        {collapsed ? (
          <>
            {canToggle && <IconButton label="Expand sidebar" shortcut="[" icon={<PanelLeftOpen />} onClick={toggleSidebar} tooltipSide="right" />}
            <Tooltip content={conn.label} side="right">
              <span role="status" aria-label={conn.label} className="flex size-8 items-center justify-center">
                <ConnectionDot state={conn.state} />
              </span>
            </Tooltip>
            <UserMenu compact side="right" />
          </>
        ) : (
          <>
            <div role="status" className="mb-1.5 flex h-7 items-center gap-2 px-2 text-meta font-normal text-muted">
              <ConnectionDot state={conn.state} />
              {conn.label}
            </div>
            <UserMenu />
          </>
        )}
      </div>
    </aside>
  )
}

function NavLink({ item, collapsed }: { item: NavItem; collapsed: boolean }) {
  const link = (
    <Link
      to={item.to}
      activeOptions={{ exact: item.to === '/' }}
      aria-label={collapsed ? item.label : undefined}
      className={cn(
        'group flex items-center rounded-md text-[14px] font-medium text-secondary transition-colors duration-150 ease-standard',
        'hover:bg-surface-hover hover:text-primary data-[status=active]:bg-surface-hover data-[status=active]:text-primary',
        collapsed ? 'size-10 justify-center' : 'h-8 gap-2.5 px-2.5',
      )}
    >
      <item.icon className="size-4 shrink-0 text-muted transition-colors group-hover:text-secondary group-data-[status=active]:text-accent-fg" strokeWidth={1.75} aria-hidden="true" />
      {!collapsed && <span className="min-w-0 flex-1 truncate">{item.label}</span>}
    </Link>
  )
  if (!collapsed) return link
  return (
    <Tooltip content={item.label} shortcut={item.shortcut} side="right">
      {link}
    </Tooltip>
  )
}
