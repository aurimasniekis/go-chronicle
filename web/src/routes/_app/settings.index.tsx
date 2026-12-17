import { Link, Navigate, createFileRoute } from '@tanstack/react-router'
import { ChevronRight } from 'lucide-react'
import { visible } from '@/components/shell/nav'
import { PageHeader } from '@/components/shell/PageHeader'
import { UserMenu } from '@/components/shell/UserMenu'
import { SETTINGS_GROUPS, settingsPages } from '@/features/settings/registry'
import { useIsMobile } from '@/lib/platform'
import { useSession } from '@/lib/session'

export const Route = createFileRoute('/_app/settings/')({ component: SettingsIndex })

/** On phones this lists the settings pages, below the account; elsewhere the first page opens, since the navigation is always there. */
function SettingsIndex() {
  const mobile = useIsMobile()
  const { data: me } = useSession()
  if (!mobile) return <Navigate to="/settings/general" replace />
  const pages = visible(settingsPages, me)
  return (
    <>
      <PageHeader title="Settings" />
      <div className="flex flex-col gap-6">
        <div className="rounded-lg border border-subtle bg-surface p-1">
          <UserMenu side="bottom" />
        </div>
        {SETTINGS_GROUPS.map((g) => {
          const items = pages.filter((p) => p.group === g)
          if (items.length === 0) return null
          return (
            <section key={g} aria-label={g}>
              <h2 className="mb-1.5 px-1 text-micro text-muted">{g}</h2>
              <ul className="divide-y divide-subtle overflow-hidden rounded-lg border border-subtle bg-surface">
                {items.map((n) => (
                  <li key={n.id}>
                    <Link to={n.to} className="flex min-h-14 items-center gap-3 px-3.5 py-2 active:bg-surface-hover">
                      <n.icon className="size-[18px] shrink-0 text-muted" strokeWidth={1.75} aria-hidden="true" />
                      <span className="min-w-0 flex-1">
                        <span className="block text-[14px] font-medium text-primary">{n.label}</span>
                        <span className="block truncate text-meta font-normal text-muted">{n.description}</span>
                      </span>
                      <ChevronRight className="size-4 shrink-0 text-muted" strokeWidth={1.75} aria-hidden="true" />
                    </Link>
                  </li>
                ))}
              </ul>
            </section>
          )
        })}
      </div>
    </>
  )
}
