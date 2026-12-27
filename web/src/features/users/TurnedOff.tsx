import * as React from 'react'
import { useQuery } from '@tanstack/react-query'
import { Notice } from '@/components/ui/notice'
import { mcpClientsQuery } from '@/features/integrations/mcp/queries'
import { errorMessage } from '@/lib/api/client'
import { webhooksQuery } from '@/lib/api/queries'
import type { User } from '@/lib/api/types'

/** TurnedOff lists the MCP clients and webhooks that disabling or deleting `user` turns off: those the user created that are on. */
export function TurnedOff({ user }: { user: User }) {
  const clients = useQuery(mcpClientsQuery)
  const webhooks = useQuery(webhooksQuery)
  const error = clients.error ?? webhooks.error
  const loaded = !!clients.data && !!webhooks.data
  // Screen readers announce what is added to a live region, not what it holds when it appears.
  const [ready, setReady] = React.useState(false)
  React.useEffect(() => {
    const t = setTimeout(() => setReady(true), 100)
    return () => clearTimeout(t)
  }, [])
  const failed = !!error
  // The edit dialog adds this below its visible part.
  const region = React.useRef<HTMLDivElement>(null)
  React.useEffect(() => {
    if (ready) region.current?.scrollIntoView({ block: 'nearest' })
  }, [ready, loaded, failed])
  if (error)
    return (
      <div ref={region}>
        <Notice tone="danger">What this turns off could not be loaded: {errorMessage(error)}</Notice>
      </div>
    )
  return (
    <div ref={region} role="status">
      {ready && content()}
    </div>
  )

  function content() {
    if (!clients.data || !webhooks.data) return <Notice>Looking up what this turns off…</Notice>
    const mine = <T extends { created_by: string; enabled: boolean }>(list: T[]) => list.filter((x) => x.enabled && x.created_by === user.id)
    const items = [...mine(clients.data).map((c) => ({ id: c.id, kind: 'MCP client', name: c.name })), ...mine(webhooks.data).map((w) => ({ id: w.id, kind: 'Webhook', name: w.name }))]
    if (items.length === 0) return <Notice>No MCP client or webhook is turned off: none that is on was created by {user.username}.</Notice>
    return (
      <Notice tone="warning">
        <p>This turns off what {user.username} created ({items.length}). It stays off until someone turns it on:</p>
        {/* eslint-disable-next-line jsx-a11y/no-noninteractive-tabindex -- a long list scrolls, so it takes the keyboard */}
        <ul aria-label="Turned off" tabIndex={0} className="mt-1 max-h-40 list-disc overflow-y-auto pl-5">
          {items.map((i) => (
            <li key={i.id}>
              {i.kind} {i.name}
            </li>
          ))}
        </ul>
      </Notice>
    )
  }
}
