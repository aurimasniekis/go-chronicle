import { Button } from '@/components/ui/button'
import { CodeBlock } from '@/components/ui/code-block'
import { Dialog, DialogContent, DialogFooter } from '@/components/ui/dialog'

/** SecretDialog shows a webhook's signing secret, once. A click beside it does not close it, so the secret is not lost by accident. */
export function SecretDialog({ name, secret, rotated, onClose }: { name: string; secret: string; rotated?: boolean; onClose: () => void }) {
  return (
    <Dialog open onOpenChange={(o) => !o && onClose()}>
      <DialogContent
        title="Copy the signing secret now"
        description={
          rotated
            ? `The secret of ${name} was replaced; deliveries are signed with this one from now on. It is shown only once.`
            : `It is shown only once. The receiver of ${name} uses it to check that deliveries come from Chronicle.`
        }
        size="lg"
        onInteractOutside={(e) => e.preventDefault()}
      >
        <div className="flex flex-col gap-4">
          <CodeBlock caption="Signing secret" code={secret} copyLabel="Copy secret" />
          <p className="text-[13px] leading-5 text-muted">
            Every delivery carries a <code className="font-mono text-[12.5px] text-secondary">Chronicle-Signature</code> header of the form{' '}
            <code className="font-mono text-[12.5px] text-secondary">t=&lt;unix seconds&gt;,v1=&lt;hex&gt;</code>, where the hex is the HMAC-SHA256 of{' '}
            <code className="font-mono text-[12.5px] text-secondary">&lt;t&gt;.&lt;body&gt;</code> with this secret.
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
