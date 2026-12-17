import { createFileRoute, redirect } from '@tanstack/react-router'
import { Bot, BookOpen, History, Radio, Webhook } from 'lucide-react'
import { PageContainer, PageHeader } from '@/components/shell/PageHeader'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { EventCatalogue } from '@/features/integrations/EventCatalogue'
import { McpClientsPanel } from '@/features/integrations/mcp/McpClientsPanel'
import type { SheetTab } from '@/features/integrations/mcp/ClientSheet'
import { PublishedEventsPanel } from '@/features/integrations/PublishedEventsPanel'
import { PulsePanel } from '@/features/integrations/PulsePanel'
import { WebhooksPanel } from '@/features/integrations/WebhooksPanel'
import { can, sessionQuery, useSession } from '@/lib/session'

const TABS = [
  { value: 'mcp', label: 'MCP clients', icon: Bot, perm: 'clients:read' },
  { value: 'pulse', label: 'Pulse', icon: Radio, perm: 'publishing:read' },
  { value: 'webhooks', label: 'Webhooks', icon: Webhook, perm: 'publishing:read' },
  { value: 'events', label: 'Published events', icon: History, perm: 'publishing:read' },
  { value: 'catalogue', label: 'Event catalogue', icon: BookOpen, perm: 'publishing:read' },
] as const

const SHEET_TABS: SheetTab[] = ['details', 'grants', 'tokens', 'requests']

type Tab = (typeof TABS)[number]['value']

interface Search {
  tab?: Tab
  /** The webhook whose sheet is open. */
  webhook?: string
  /** The MCP client whose sheet is open, and its tab. */
  client?: string
  section?: SheetTab
}

const text = (v: unknown) => (typeof v === 'string' && v ? v : undefined)

export const Route = createFileRoute('/_app/integrations')({
  // MCP clients and publishing are separate permissions; either opens the page, with the tabs it allows.
  beforeLoad: async ({ context }) => {
    const me = await context.queryClient.ensureQueryData(sessionQuery)
    if (!TABS.some((t) => can(me, t.perm))) throw redirect({ to: '/' })
  },
  validateSearch: (s: Record<string, unknown>): Search => ({
    tab: TABS.find((t) => t.value === s.tab)?.value,
    webhook: text(s.webhook),
    client: text(s.client),
    section: SHEET_TABS.find((t) => t === s.section),
  }),
  component: Integrations,
})

function Integrations() {
  const search = Route.useSearch()
  const navigate = Route.useNavigate()
  const { data: me } = useSession()
  const tabs = TABS.filter((t) => can(me, t.perm))
  const first = tabs[0]?.value ?? 'mcp'
  const tab = tabs.find((t) => t.value === search.tab)?.value ?? first
  const shows = (t: Tab) => tabs.some((x) => x.value === t)
  return (
    <PageContainer wide>
      <PageHeader title="MCP & Events" description="Who uses your calendars over MCP, and where calendar events go: Pulse and webhooks." />
      <Tabs value={tab} onValueChange={(t) => void navigate({ search: { tab: t === first ? undefined : (t as Tab) }, replace: true })}>
        <TabsList>
          {tabs.map((t) => (
            <TabsTrigger key={t.value} value={t.value}>
              <t.icon aria-hidden="true" strokeWidth={1.75} />
              {t.label}
            </TabsTrigger>
          ))}
        </TabsList>
        {shows('mcp') && (
          <TabsContent value="mcp" className="pt-6">
            <McpClientsPanel
              selected={{ client: search.client, tab: search.section }}
              onSelect={(sel) => void navigate({ search: (s) => ({ ...s, client: sel.client, section: sel.tab }), replace: !sel.client || search.client === sel.client })}
            />
          </TabsContent>
        )}
        {shows('pulse') && (
          <TabsContent value="pulse" className="max-w-[1080px] pt-6">
            <PulsePanel />
          </TabsContent>
        )}
        {shows('webhooks') && (
          <TabsContent value="webhooks" className="pt-6">
            <WebhooksPanel selected={search.webhook} onSelect={(id) => void navigate({ search: (s) => ({ ...s, webhook: id }), replace: !id })} />
          </TabsContent>
        )}
        {shows('events') && (
          <TabsContent value="events" className="pt-6">
            <PublishedEventsPanel />
          </TabsContent>
        )}
        {shows('catalogue') && (
          <TabsContent value="catalogue" className="max-w-[1080px] pt-6">
            <EventCatalogue />
          </TabsContent>
        )}
      </Tabs>
    </PageContainer>
  )
}
