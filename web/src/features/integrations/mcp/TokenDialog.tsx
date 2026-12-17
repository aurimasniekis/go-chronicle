import { Button } from '@/components/ui/button'
import { CodeBlock } from '@/components/ui/code-block'
import { Dialog, DialogContent, DialogFooter } from '@/components/ui/dialog'
import { formatDate } from '@/lib/format'

/** The MCP endpoint of this installation. */
export const mcpURL = () => `${location.origin}/mcp`

/** TokenDialog shows a client's token once, with what to paste into an MCP client. A click beside it does not close it. */
export function TokenDialog({ client, slug, token, expires, onClose }: { client: string; slug: string; token: string; expires?: string; onClose: () => void }) {
  const name = slug || 'chronicle'
  const json = JSON.stringify({ mcpServers: { [name]: { type: 'http', url: mcpURL(), headers: { Authorization: `Bearer ${token}` } } } }, null, 2)
  return (
    <Dialog open onOpenChange={(o) => !o && onClose()}>
      <DialogContent
        title="Copy the token now"
        description={`It is shown only once. Anyone who has it can act as ${client}${expires ? ` until ${formatDate(expires)}` : ''}, within its grants.`}
        size="xl"
        onInteractOutside={(e) => e.preventDefault()}
      >
        <div className="flex flex-col gap-4">
          <CodeBlock caption="Bearer token" code={token} copyLabel="Copy token" />
          <CodeBlock caption="Claude Code" code={`claude mcp add --transport http ${name} ${mcpURL()} --header "Authorization: Bearer ${token}"`} copyLabel="Copy command" />
          <CodeBlock caption="MCP configuration (mcpServers)" code={json} copyLabel="Copy configuration" />
          <p className="text-[13px] leading-5 text-muted">
            Other clients need the address <code className="font-mono text-[12.5px] text-secondary">{mcpURL()}</code> (Streamable HTTP) and the header{' '}
            <code className="font-mono text-[12.5px] text-secondary">Authorization: Bearer &lt;token&gt;</code>.
          </p>
        </div>
        <DialogFooter>
          <Button variant="primary" onClick={onClose}>
            I have copied it
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
