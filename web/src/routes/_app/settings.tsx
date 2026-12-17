import { Link, Outlet, createFileRoute } from '@tanstack/react-router'
import { visible } from '@/components/shell/nav'
import { PageContainer } from '@/components/shell/PageHeader'
import { SETTINGS_GROUPS, settingsPages } from '@/features/settings/registry'
import { useIsMobile } from '@/lib/platform'
import { useSession } from '@/lib/session'

export const Route = createFileRoute('/_app/settings')({ component: SettingsLayout })

/**
 * Settings has its own navigation beside the page; on phones that is the list
 * at /settings. The page stays at one place in the tree on every screen size,
 * so that resizing or turning the device keeps what is typed or shown in it.
 */
function SettingsLayout() {
  const mobile = useIsMobile()
  const { data: me } = useSession()
  const pages = visible(settingsPages, me)
  return (
    <PageContainer wide={!mobile}>
      <div className="flex justify-center gap-8 md:pt-6 lg:gap-10">
        <nav aria-label="Settings" hidden={mobile} className="sticky top-6 max-h-[calc(100dvh-3rem)] w-44 shrink-0 self-start overflow-y-auto">
          {SETTINGS_GROUPS.map((g) => {
            const items = pages.filter((p) => p.group === g)
            if (items.length === 0) return null
            return (
              <div key={g} className="mb-5">
                <p className="mb-1 px-2.5 text-micro text-muted">{g}</p>
                <ul className="flex flex-col gap-px" aria-label={g}>
                  {items.map((n) => (
                    <li key={n.id}>
                      <Link
                        to={n.to}
                        className="group flex h-8 items-center gap-2.5 rounded-md px-2.5 text-[13.5px] font-medium text-secondary transition-colors duration-150 ease-standard hover:bg-surface-hover hover:text-primary data-[status=active]:bg-surface-hover data-[status=active]:text-primary"
                      >
                        <n.icon className="size-4 shrink-0 text-muted group-data-[status=active]:text-accent-fg" strokeWidth={1.75} aria-hidden="true" />
                        <span className="truncate">{n.label}</span>
                      </Link>
                    </li>
                  ))}
                </ul>
              </div>
            )
          })}
        </nav>
        <div className="min-w-0 flex-1 md:max-w-[1080px]">
          <Outlet />
        </div>
      </div>
    </PageContainer>
  )
}
