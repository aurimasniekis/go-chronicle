import * as React from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { KeyRound, Pencil, RotateCcw, Trash2 } from 'lucide-react'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { ConfirmDialog } from '@/components/ui/confirm-dialog'
import { Dialog, DialogContent, DialogFooter } from '@/components/ui/dialog'
import { EmptyState, ErrorState, Skeleton } from '@/components/ui/feedback'
import { Field } from '@/components/ui/field'
import { Input, NativeSelect } from '@/components/ui/input'
import { KVList } from '@/components/ui/kv-list'
import { Notice } from '@/components/ui/notice'
import { Sheet, SheetContent } from '@/components/ui/sheet'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { RelativeTime } from '@/components/ui/time'
import { CalendarDot } from '@/features/calendars/CalendarDot'
import type { Policy } from '@/features/calendars/policy'
import { PolicyBadge } from '@/features/calendars/status'
import { ApiError, api, errorMessage } from '@/lib/api/client'
import { accountsQuery, calendarsQuery } from '@/lib/api/queries'
import type { Calendar } from '@/lib/api/types'
import { formatCount, formatDate, formatDateTime } from '@/lib/format'
import { useAppMutation } from '@/lib/mutation'
import { useCan } from '@/lib/session'
import { ChangedNotice, useVersionedDraft } from '@/lib/versioned-draft'
import { creatorLabel } from '../creator'
import { ACCESS, ceilingOf, effectiveAccess, toolLabel, type GrantChoice } from './access'
import { EffectiveBadge, RequestsTable } from './parts'
import type { McpClient, McpToken } from './queries'
import { TokenDialog } from './TokenDialog'

export type SheetTab = 'details' | 'grants' | 'tokens' | 'requests'

interface Props {
  client: McpClient
  tab: SheetTab
  onTab: (t: SheetTab) => void
  onClose: () => void
  onEdit: (c: McpClient) => void
  onDelete: (c: McpClient) => void
}

/** ClientSheet shows one MCP client: what it is, the calendars it may use, its tokens and what it asked lately. */
export function ClientSheet({ client, tab, onTab, onClose, onEdit, onDelete }: Props) {
  const manage = useCan('clients:manage')
  return (
    <Sheet open onOpenChange={(o) => !o && onClose()}>
      <SheetContent
        width={600}
        title={client.name}
        description={<span className="font-mono text-[12.5px]">{client.slug}</span>}
        actions={
          manage && (
            <Button size="sm" onClick={() => onEdit(client)}>
              <Pencil aria-hidden="true" /> Edit
            </Button>
          )
        }
      >
        <Tabs value={tab} onValueChange={(t) => onTab(t as SheetTab)}>
          <TabsList>
            <TabsTrigger value="details">Details</TabsTrigger>
            <TabsTrigger value="grants">Calendars</TabsTrigger>
            <TabsTrigger value="tokens">Tokens</TabsTrigger>
            <TabsTrigger value="requests">Requests</TabsTrigger>
          </TabsList>
          <TabsContent value="details">
            <Details client={client} manage={manage} onDelete={() => onDelete(client)} />
          </TabsContent>
          {/* Stays mounted, so that unsaved choices are kept while another tab is shown. */}
          <TabsContent value="grants" forceMount className="data-[state=inactive]:hidden">
            <Grants client={client} manage={manage} />
          </TabsContent>
          <TabsContent value="tokens">
            <Tokens client={client} manage={manage} />
          </TabsContent>
          <TabsContent value="requests">
            <RequestsTable client={client.id} />
          </TabsContent>
        </Tabs>
      </SheetContent>
    </Sheet>
  )
}

const set = (s?: string) => !!s && !s.startsWith('0001')

function Details({ client: c, manage, onDelete }: { client: McpClient; manage: boolean; onDelete: () => void }) {
  const tools = c.tools ?? []
  return (
    <div className="flex flex-col gap-6">
      {c.description && <p className="text-[13px] leading-5 whitespace-pre-wrap text-secondary">{c.description}</p>}
      <KVList
        labelWidth="8.5rem"
        items={[
          { label: 'State', value: c.enabled ? <Badge tone="success">Enabled</Badge> : <Badge>Disabled</Badge> },
          { label: 'Tools', value: tools.length ? tools.map(toolLabel).join(', ') : 'All tools' },
          { label: 'Rate limit', value: c.rate_per_minute > 0 ? `${formatCount(c.rate_per_minute)} requests a minute` : 'No limit' },
          { label: 'Stops working', value: set(c.expires_at) ? formatDate(c.expires_at) : 'Never' },
          { label: 'Last used', value: set(c.last_used_at) ? <RelativeTime value={c.last_used_at} /> : 'Never' },
          { label: 'Requests', value: formatCount(c.request_count) },
          { label: 'Added', value: formatDateTime(c.created_at) },
          { label: 'Created by', value: creatorLabel(c) },
          { label: 'ID', value: c.id, mono: true },
        ]}
      />
      {manage && (
        <div className="border-t border-subtle pt-4">
          <Button variant="danger" onClick={onDelete}>
            <Trash2 aria-hidden="true" /> Delete client
          </Button>
        </div>
      )}
    </div>
  )
}

/** A calendar's choice: its own grant, or its account's (no grant of its own). */
type CalendarChoice = GrantChoice | 'account'

interface GrantDraft {
  /** By calendar; one without an entry follows its account. */
  cal: Record<string, CalendarChoice>
  /** By account; one without an entry has no grant. */
  acc: Record<string, GrantChoice>
}

const grantsOf = (c: McpClient): GrantDraft => ({
  cal: Object.fromEntries((c.grants ?? []).map((g) => [g.calendar_id, g.access as CalendarChoice])),
  acc: Object.fromEntries((c.account_grants ?? []).map((g) => [g.account_id, g.access as GrantChoice])),
})

/** A record with one choice made; the default is the absence of an entry. */
function choose<V extends string>(record: Record<string, V>, id: string, value: V, unset: V): Record<string, V> {
  const next = { ...record, [id]: value }
  if (value === unset) delete next[id]
  return next
}

/**
 * Grants edits the most the client may do: per account, for all its
 * calendars, those found later included, and per calendar, overriding the
 * account. The calendar's policy can lower it.
 */
function Grants({ client, manage }: { client: McpClient; manage: boolean }) {
  const qc = useQueryClient()
  const calendars = useQuery(calendarsQuery)
  const accounts = useQuery(accountsQuery)
  const savedCal = React.useMemo(() => new Map((client.grants ?? []).map((g) => [g.calendar_id, g])), [client.grants])
  const { values: draft, initial, edit, outdated, change, discard, saved } = useVersionedDraft({ etag: client.etag ?? '', values: grantsOf(client) })
  const calChoice = (id: string): CalendarChoice => draft.cal[id] ?? 'account'
  const accChoice = (id: string): GrantChoice => draft.acc[id] ?? 'none'
  const calDirty = (id: string) => calChoice(id) !== (initial.cal[id] ?? 'account')
  const accDirty = (id: string) => accChoice(id) !== (initial.acc[id] ?? 'none')

  const save = useAppMutation({
    mutationFn: ({ etag, draft }: { etag: string; draft: GrantDraft }) => {
      // A choice made for an account or calendar that has been removed since is left out.
      const gone = <T extends { id: string }>(list: T[] | undefined, saved: string[], id: string) => !saved.includes(id) && !list?.some((x) => x.id === id)
      const savedAccounts = (client.account_grants ?? []).map((g) => g.account_id)
      return api.put('/mcp-clients/{id}/grants', {
        path: { id: client.id },
        ifMatch: etag,
        body: {
          // A calendar's none matters only where its account is granted.
          grants: Object.entries(draft.cal).flatMap(([calendar, access]) => {
            const cal = calendars.data?.find((c) => c.id === calendar)
            if (access === 'account' || (access === 'none' && (!cal || (draft.acc[cal.account_id] ?? 'none') === 'none'))) return []
            return gone(calendars.data, [...savedCal.keys()], calendar) ? [] : [{ calendar, access }]
          }),
          account_grants: Object.entries(draft.acc).flatMap(([account, access]) => (access === 'none' || gone(accounts.data, savedAccounts, account) ? [] : [{ account, access }])),
        },
      })
    },
    invalidate: [['mcp-clients']],
    silentErrors: true,
    success: `The calendars of ${client.name} were saved.`,
    onSuccess: (c, sent) => {
      qc.setQueryData<McpClient[]>(['mcp-clients', 'list'], (list) => list?.map((x) => (x.id === c.id && c.version >= x.version ? c : x)))
      saved({ etag: c.etag ?? '', values: grantsOf(c) }, sent.draft)
    },
  })
  // A failed save says something about the changes it sent, not about ones begun since.
  const error = save.variables?.etag === edit?.etag ? save.error : null
  const refused = error instanceof ApiError && error.status === 412
  // The list also brings the version this form is saving, which is no news.
  const changed = !!edit && (outdated || refused) && !save.isPending
  const reset = () => {
    discard()
    save.reset()
  }
  const reload = async () => {
    await qc.refetchQueries({ queryKey: ['mcp-clients', 'list'] })
    reset()
  }

  if (calendars.isPending || accounts.isPending) return <Skeleton className="h-40" />
  if (calendars.isError) return <ErrorState title="The calendars could not be loaded" error={calendars.error} onRetry={() => void calendars.refetch()} className="py-8" />
  if (accounts.isError) return <ErrorState title="The accounts could not be loaded" error={accounts.error} onRetry={() => void accounts.refetch()} className="py-8" />
  const list = (calendars.data ?? []).filter((c) => !c.removed || savedCal.has(c.id) || c.id in draft.cal)
  const groups = (accounts.data ?? []).map((a) => ({ account: a, calendars: list.filter((c) => c.account_id === a.id) }))
  if (groups.length === 0) return <EmptyState icon={KeyRound} title="No calendars yet" description="Connect an account under Calendars first." className="py-10" />

  return (
    <div className="flex flex-col gap-4">
      <p className="text-[13px] leading-5 text-muted">
        What the client may do. An account&rsquo;s grant covers all its calendars, including those it gets later; a calendar&rsquo;s own choice wins over it. The client never gets more than the
        calendar&rsquo;s policy allows, so the result is shown beside each choice.
      </p>
      {groups.map(({ account: a, calendars: cals }) => (
        <section key={a.id} aria-label={`Grants for ${a.name}`} className="overflow-hidden rounded-lg border border-subtle">
          <div className="flex flex-col gap-2 bg-subtle/40 px-3 py-2.5 sm:flex-row sm:items-center sm:gap-3">
            <label htmlFor={`grant-acc-${a.id}`} className="min-w-0 flex-1 text-[13px] font-semibold text-primary">
              <span className="truncate">{a.name}</span>
              <span className="mt-0.5 block text-meta font-normal text-muted">All its calendars{cals.length ? '' : ' (none yet)'}</span>
            </label>
            <div className="flex items-center gap-2">
              <NativeSelect
                id={`grant-acc-${a.id}`}
                value={accChoice(a.id)}
                disabled={!manage}
                onChange={(e) => change((d) => ({ ...d, acc: choose(d.acc, a.id, e.target.value as GrantChoice, 'none') }))}
                className="w-48"
              >
                {ACCESS.map((x) => (
                  <option key={x.value} value={x.value}>
                    {x.label}
                  </option>
                ))}
              </NativeSelect>
              <span className="flex w-32 items-center gap-1.5 text-micro text-muted">{accDirty(a.id) && 'unsaved'}</span>
            </div>
          </div>
          {cals.length > 0 && (
            <ul className="divide-y divide-subtle border-t border-subtle">
              {cals.map((cal) => (
                <GrantRow
                  key={cal.id}
                  cal={cal}
                  value={calChoice(cal.id)}
                  accountGrant={accChoice(a.id)}
                  changed={calDirty(cal.id) || (calChoice(cal.id) === 'account' && accDirty(a.id))}
                  server={savedCal.get(cal.id)?.access === calChoice(cal.id) ? savedCal.get(cal.id)?.effective : undefined}
                  readOnly={!manage}
                  onChange={(v) => change((d) => ({ ...d, cal: choose(d.cal, cal.id, v, 'account') }))}
                />
              ))}
            </ul>
          )}
        </section>
      ))}
      {changed ? <ChangedNotice noun="client" onReload={() => void reload()} /> : edit && error && !refused && <Notice tone="danger">{errorMessage(error)}</Notice>}
      {manage && edit && (
        <div className="flex items-center justify-end gap-2">
          <Button onClick={reset} disabled={save.isPending}>
            <RotateCcw aria-hidden="true" /> Discard
          </Button>
          <Button variant="primary" onClick={() => save.mutate(edit)} disabled={save.isPending}>
            {save.isPending ? 'Saving…' : 'Save calendars'}
          </Button>
        </div>
      )}
    </div>
  )
}

function GrantRow({
  cal,
  value,
  accountGrant,
  changed,
  server,
  readOnly,
  onChange,
}: {
  cal: Calendar
  value: CalendarChoice
  accountGrant: GrantChoice
  changed: boolean
  server?: Policy
  readOnly: boolean
  onChange: (v: CalendarChoice) => void
}) {
  const id = `grant-${cal.id}`
  const resolved = value === 'account' ? accountGrant : value
  // The server's result only for a calendar grant of its own; an inherited one is computed here.
  const effective = changed || !server || value === 'account' ? effectiveAccess(cal, resolved) : server
  const lowered = resolved !== 'none' && effective !== ceilingOf(resolved)
  const accountLabel = ACCESS.find((a) => a.value === accountGrant)?.label ?? 'None'
  return (
    <li className="flex flex-col gap-2 px-3 py-2.5 pl-6 sm:flex-row sm:items-center sm:gap-3">
      <div className="min-w-0 flex-1">
        <label htmlFor={id} className="flex items-center gap-2 text-[13px] font-medium text-primary">
          <CalendarDot color={cal.color} />
          <span className="truncate">{cal.name}</span>
          <span className="font-mono text-micro font-normal text-muted">{cal.alias}</span>
        </label>
        <span className="mt-0.5 flex flex-wrap items-center gap-x-1.5 gap-y-0.5 pl-[18px] text-meta font-normal text-muted">
          Policy <PolicyBadge policy={cal.policy} />
          {cal.policy_source === 'account' && <span className="whitespace-nowrap">from the account</span>}
        </span>
      </div>
      <div className="flex items-center gap-2 pl-[18px] sm:pl-0">
        <NativeSelect id={id} value={value} disabled={readOnly} onChange={(e) => onChange(e.target.value as CalendarChoice)} className="w-48" aria-describedby={`${id}-effective`}>
          <option value="account">Account’s ({accountLabel})</option>
          {ACCESS.map((a) => (
            <option key={a.value} value={a.value}>
              {a.label}
            </option>
          ))}
        </NativeSelect>
        <span id={`${id}-effective`} className="flex w-32 items-center gap-1.5" title={lowered ? 'Lowered by the calendar’s policy or the account’s permissions' : undefined}>
          <span className="sr-only">Effective access:</span>
          <EffectiveBadge access={effective} />
          {changed && <span className="text-micro text-muted">unsaved</span>}
        </span>
      </div>
    </li>
  )
}

const LIFETIMES = [
  { value: '30', label: '30 days' },
  { value: '90', label: '90 days' },
  { value: '365', label: '1 year' },
  { value: '0', label: 'Never expires' },
]

function Tokens({ client, manage }: { client: McpClient; manage: boolean }) {
  const tokens = client.tokens ?? []
  const [name, setName] = React.useState('')
  const [ttl, setTtl] = React.useState('90')
  const [issued, setIssued] = React.useState<{ token: string; expires?: string }>()
  const [revoking, setRevoking] = React.useState<McpToken>()
  const [editing, setEditing] = React.useState<McpToken>()
  const issue = useAppMutation({
    mutationFn: () => api.post('/mcp-clients/{id}/tokens', { path: { id: client.id }, body: { name: name.trim() || 'token', ttl_days: Number(ttl) } }),
    invalidate: [['mcp-clients']],
    forget: true,
    silentErrors: true,
    onSuccess: (r) => {
      setName('')
      setIssued({ token: r.token, expires: set(r.info.expires_at) ? r.info.expires_at : undefined })
    },
  })
  const revoke = useAppMutation({
    mutationFn: (t: McpToken) => api.delete('/mcp-clients/{id}/tokens/{token}', { path: { id: client.id, token: t.id } }),
    invalidate: [['mcp-clients']],
    success: (_, t) => `The token ${t.name} was revoked.`,
  })
  return (
    <div className="flex flex-col gap-5">
      {tokens.length === 0 ? (
        <Notice tone="warning">The client has no tokens, so it cannot connect. Issue one below.</Notice>
      ) : (
        <ul aria-label="Tokens" className="divide-y divide-subtle rounded-lg border border-subtle">
          {tokens.map((t) => (
            <li key={t.id} className="flex items-center gap-3 px-3 py-2.5">
              <KeyRound className="size-4 shrink-0 text-muted" aria-hidden="true" />
              <div className="min-w-0 flex-1">
                <p className="flex items-center gap-2 text-[13px] font-medium text-primary">
                  <span className="truncate">{t.name}</span>
                  <span className="font-mono text-micro font-normal text-muted">…{t.hint}</span>
                </p>
                <p className="text-meta font-normal text-muted">
                  Issued {formatDate(t.created_at)} · {set(t.last_used_at) ? <>used <RelativeTime value={t.last_used_at} /></> : 'never used'} ·{' '}
                  {set(t.expires_at) ? `expires ${formatDate(t.expires_at)}` : 'does not expire'}
                </p>
              </div>
              {manage && (
                <>
                  <Button size="sm" onClick={() => setEditing(t)} aria-label={`Edit the token ${t.name}`}>
                    <Pencil className="size-3.5" aria-hidden="true" />
                    Edit
                  </Button>
                  <Button size="sm" variant="danger" onClick={() => setRevoking(t)}>
                    Revoke
                  </Button>
                </>
              )}
            </li>
          ))}
        </ul>
      )}
      {manage && (
        <form
          className="flex flex-col gap-3 rounded-lg border border-subtle p-3"
          onSubmit={(e) => {
            e.preventDefault()
            issue.mutate()
          }}
        >
          <p className="text-section text-primary">Issue a token</p>
          {issue.error && <Notice tone="danger">{errorMessage(issue.error)}</Notice>}
          <div className="grid gap-3 sm:grid-cols-[1fr_10rem_auto] sm:items-end">
            <Field label="Name">
              {(p) => <Input {...p} autoComplete="off" value={name} onChange={(e) => setName(e.target.value)} placeholder="Where it is used, such as laptop" />}
            </Field>
            <Field label="Expires after">
              {(p) => (
                <NativeSelect {...p} value={ttl} onChange={(e) => setTtl(e.target.value)}>
                  {LIFETIMES.map((l) => (
                    <option key={l.value} value={l.value}>
                      {l.label}
                    </option>
                  ))}
                </NativeSelect>
              )}
            </Field>
            <Button type="submit" variant="primary" disabled={issue.isPending}>
              {issue.isPending ? 'Issuing…' : 'Issue token'}
            </Button>
          </div>
        </form>
      )}
      {issued && <TokenDialog client={client.name} slug={client.slug} token={issued.token} expires={issued.expires} onClose={() => setIssued(undefined)} />}
      {editing && <EditToken client={client} token={editing} onClose={() => setEditing(undefined)} />}
      {revoking && (
        <ConfirmDialog
          open
          onOpenChange={(o) => !o && setRevoking(undefined)}
          tone="danger"
          title={`Revoke the token ${revoking.name}?`}
          description="What uses it is refused from now on. Other tokens of the client keep working."
          confirmLabel="Revoke"
          onConfirm={() => revoke.mutateAsync(revoking)}
        />
      )}
    </div>
  )
}

/** EditToken renames a token or gives it a new lifetime; the token itself stays the same. */
function EditToken({ client, token, onClose }: { client: McpClient; token: McpToken; onClose: () => void }) {
  const [name, setName] = React.useState(token.name)
  const [ttl, setTtl] = React.useState('keep')
  // The name when the dialog opened: a rename is sent only when the name differs from it.
  const [opened] = React.useState(token.name)
  const renamed = name !== opened
  const save = useAppMutation({
    mutationFn: () =>
      api.patch('/mcp-clients/{id}/tokens/{token}', {
        path: { id: client.id, token: token.id },
        // Only what was edited, so that nothing else is set back to what the dialog opened with.
        body: { ...(renamed ? { name: name.trim() || 'token' } : {}), ...(ttl === 'keep' ? {} : { ttl_days: Number(ttl) }) },
      }),
    invalidate: [['mcp-clients']],
    silentErrors: true,
    success: 'The token was saved.',
    onSuccess: onClose,
  })
  const expired = set(token.expires_at) && new Date(token.expires_at ?? 0) < new Date()
  return (
    <Dialog open onOpenChange={(o) => !o && onClose()}>
      <DialogContent title={`Edit the token ${token.name}`} description={`…${token.hint}. Whatever uses it keeps working; nothing has to be reconfigured.`} size="md">
        <form
          noValidate
          autoComplete="off"
          className="flex flex-col gap-4"
          onSubmit={(e) => {
            e.preventDefault()
            if (renamed || ttl !== 'keep') save.mutate()
            else onClose()
          }}
        >
          {save.error && <Notice tone="danger">{errorMessage(save.error)}</Notice>}
          <Field label="Name">{(p) => <Input {...p} value={name} onChange={(e) => setName(e.target.value)} />}</Field>
          <Field
            label="Expires"
            hint={expired ? 'It has expired; a new lifetime makes it work again.' : 'A new lifetime counts from now.'}
          >
            {(p) => (
              <NativeSelect {...p} value={ttl} onChange={(e) => setTtl(e.target.value)}>
                <option value="keep">{set(token.expires_at) ? `Keep: ${expired ? 'expired' : 'expires'} ${formatDate(token.expires_at)}` : 'Keep: does not expire'}</option>
                {LIFETIMES.map((l) => (
                  <option key={l.value} value={l.value}>
                    {l.value === '0' ? l.label : `${l.label} from now`}
                  </option>
                ))}
              </NativeSelect>
            )}
          </Field>
          <DialogFooter className="mt-2">
            <Button onClick={onClose}>Cancel</Button>
            <Button type="submit" variant="primary" disabled={save.isPending}>
              {save.isPending ? 'Saving…' : 'Save'}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}
