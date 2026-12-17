import * as React from 'react'
import { PageHeader } from '@/components/shell/PageHeader'
import { cn } from '@/lib/utils'

/** SettingsPage is a settings screen. Every one has the same width, set by the settings layout. On phones it links back to the list of settings. */
export function SettingsPage({ title, description, actions, children }: { title: string; description?: React.ReactNode; actions?: React.ReactNode; children: React.ReactNode }) {
  return (
    <div>
      <PageHeader title={title} description={description} actions={actions} back={{ to: '/settings', label: 'Settings' }} className="md:pt-0" />
      <div className="flex flex-col gap-8">{children}</div>
    </div>
  )
}

/** SettingsSection is a titled group; its content sits in a card unless `bare`. */
export function SettingsSection({
  title,
  description,
  actions,
  bare,
  children,
  className,
}: {
  title: string
  description?: React.ReactNode
  actions?: React.ReactNode
  bare?: boolean
  children: React.ReactNode
  className?: string
}) {
  const id = React.useId()
  return (
    <section aria-labelledby={id} className={className}>
      <div className="mb-3 flex items-end justify-between gap-4">
        <div className="min-w-0">
          <h2 id={id} className="text-section text-primary">
            {title}
          </h2>
          {description && <p className="mt-0.5 max-w-prose text-[13px] leading-5 text-muted">{description}</p>}
        </div>
        {actions && <div className="flex shrink-0 items-center gap-2">{actions}</div>}
      </div>
      {bare ? children : <div className="rounded-lg border border-subtle bg-surface p-4 md:p-5">{children}</div>}
    </section>
  )
}

/** SettingsList is a bordered list of rows (sessions, tokens, users); rows stack on phones. */
export function SettingsList({ label, children, className }: { label: string; children: React.ReactNode; className?: string }) {
  return (
    <ul aria-label={label} className={cn('divide-y divide-subtle overflow-hidden rounded-lg border border-subtle bg-surface', className)}>
      {children}
    </ul>
  )
}

export function SettingsRow({ children, className }: { children: React.ReactNode; className?: string }) {
  return <li className={cn('flex flex-col gap-3 px-4 py-3.5 sm:flex-row sm:items-center sm:gap-4', className)}>{children}</li>
}

/** Meta is a small muted line of facts separated by dots. */
export function Meta({ items }: { items: (React.ReactNode | false | undefined | null)[] }) {
  const parts = items.filter(Boolean)
  return (
    <p className="mt-0.5 flex flex-wrap items-center gap-x-1.5 text-meta font-normal text-muted">
      {parts.map((p, i) => (
        <React.Fragment key={i}>
          {i > 0 && <span aria-hidden="true">·</span>}
          <span>{p}</span>
        </React.Fragment>
      ))}
    </p>
  )
}
