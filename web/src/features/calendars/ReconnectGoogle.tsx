import { Button } from '@/components/ui/button'
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from '@/components/ui/dropdown-menu'
import type { Account } from '@/lib/api/types'
import type { useGoogleClients } from './googleClients'

/** ReconnectGoogle signs in again through the account's own client; where that client is gone or not set up, it offers the usable ones. */
export function ReconnectGoogle({ account: a, clients, pending, onPick }: { account: Account; clients: ReturnType<typeof useGoogleClients>; pending: boolean; onPick: (client?: string) => void }) {
  const own = a.google_client || 'default'
  const ownReady = !clients.clients || clients.ready.some((c) => c.name === own)
  if (ownReady || clients.ready.length === 0) {
    return (
      <Button size="sm" onClick={() => onPick(own)} disabled={pending}>
        Sign in with Google again
      </Button>
    )
  }
  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <Button size="sm" disabled={pending}>
          Sign in with Google again
        </Button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end">
        {clients.ready.map((c) => (
          <DropdownMenuItem key={c.name} onSelect={() => onPick(c.name)}>
            {c.label || c.name}
          </DropdownMenuItem>
        ))}
      </DropdownMenuContent>
    </DropdownMenu>
  )
}
