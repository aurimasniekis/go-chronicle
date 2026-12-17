import { Link } from '@tanstack/react-router'
import { useSession } from '@/lib/session'
import { mainNav, visible } from './nav'

/** TabBar is the navigation on phones, above the home indicator. */
export function TabBar() {
  const { data: me } = useSession()
  return (
    <nav aria-label="Primary" className="fixed inset-x-0 bottom-0 z-40 border-t border-subtle bg-sidebar/90 pb-[env(safe-area-inset-bottom)] backdrop-blur-xl">
      <ul className="mx-auto flex h-[var(--tabbar-height)] max-w-lg items-stretch">
        {visible(mainNav, me).map((n) => (
          <li key={n.id} className="flex-1">
            <Link
              to={n.to}
              activeOptions={{ exact: n.to === '/' }}
              className="group relative flex h-full flex-col items-center justify-center gap-1 text-[10.5px] leading-3 font-medium text-muted transition-colors duration-150 ease-standard active:text-secondary data-[status=active]:text-accent-fg"
            >
              <span aria-hidden="true" className="absolute top-0 hidden h-0.5 w-7 rounded-b-full bg-accent group-data-[status=active]:block" />
              <n.icon className="size-[18px]" strokeWidth={1.75} aria-hidden="true" />
              {n.label}
            </Link>
          </li>
        ))}
      </ul>
    </nav>
  )
}
