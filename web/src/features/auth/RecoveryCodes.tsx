import * as React from 'react'
import { Download } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { CopyButton } from '@/components/ui/code-block'

/** RecoveryCodes shows new recovery codes once, with ways to keep them. */
export function RecoveryCodes({ codes, onDone }: { codes: string[]; onDone: () => void }) {
  const [saved, setSaved] = React.useState(false)
  const id = React.useId()
  const download = () => {
    const a = document.createElement('a')
    a.href = URL.createObjectURL(new Blob([`Chronicle recovery codes for ${location.host}\n\n${codes.join('\n')}\n`], { type: 'text/plain' }))
    a.download = 'chronicle-recovery-codes.txt'
    a.click()
    setTimeout(() => URL.revokeObjectURL(a.href), 1000)
  }
  return (
    <div className="flex flex-col gap-4">
      <p className="text-[13px] leading-5 text-secondary">
        These codes are shown <strong className="font-semibold text-primary">only once</strong>. Each one signs you in once when you do not have your authenticator app.
      </p>
      <ul className="grid grid-cols-2 gap-x-4 gap-y-1.5 rounded-lg border border-subtle bg-canvas p-4 font-mono text-[13px] text-primary" aria-label="Recovery codes">
        {codes.map((c) => (
          <li key={c}>{c}</li>
        ))}
      </ul>
      <div className="flex flex-wrap gap-2">
        <CopyButton text={codes.join('\n')} label="Copy" done="Recovery codes copied" />
        <Button size="sm" className="pointer-coarse:h-10" onClick={download}>
          <Download aria-hidden="true" /> Download
        </Button>
      </div>
      <div className="flex items-center gap-2.5 text-[13px] text-secondary">
        <Checkbox id={id} checked={saved} onCheckedChange={(v) => setSaved(v === true)} />
        <label htmlFor={id}>I have saved these codes</label>
      </div>
      <Button variant="primary" disabled={!saved} onClick={onDone} className="self-start max-sm:w-full">
        Done
      </Button>
    </div>
  )
}
