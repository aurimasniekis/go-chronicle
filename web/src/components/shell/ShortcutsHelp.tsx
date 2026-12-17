import { useSelector } from '@tanstack/react-store'
import { Dialog, DialogContent } from '@/components/ui/dialog'
import { KbdCombo } from '@/components/ui/kbd'
import { closeShortcutsHelp, openShortcutsHelp, shortcutsHelpStore, useShortcutList } from '@/lib/shortcuts'

const SCOPE_ORDER = ['General', 'Navigation']

/** ShortcutsHelp lists every registered shortcut, grouped by scope. Opened with `?`. */
export function ShortcutsHelp() {
  const open = useSelector(shortcutsHelpStore)
  const list = useShortcutList()
  const scopes = [...new Set(list.map((s) => s.scope))].sort((a, b) => {
    const ra = SCOPE_ORDER.indexOf(a)
    const rb = SCOPE_ORDER.indexOf(b)
    return (ra === -1 ? 99 : ra) - (rb === -1 ? 99 : rb)
  })
  return (
    <Dialog open={open} onOpenChange={(o) => (o ? openShortcutsHelp() : closeShortcutsHelp())}>
      <DialogContent title="Keyboard shortcuts" description="Plain keys work when you are not typing in a field." size="lg">
        <div className="grid gap-x-8 gap-y-6 sm:grid-cols-2">
          {scopes.map((scope) => (
            <section key={scope} aria-label={scope}>
              <h3 className="mb-2 text-micro text-muted">{scope}</h3>
              <ul className="flex flex-col">
                {list
                  .filter((s) => s.scope === scope)
                  .map((s) => (
                    <li key={s.combo} className="flex h-9 items-center justify-between gap-4 border-b border-subtle text-[13px] text-secondary last:border-b-0">
                      <span>{s.description}</span>
                      <KbdCombo combo={s.combo} />
                    </li>
                  ))}
              </ul>
            </section>
          ))}
        </div>
      </DialogContent>
    </Dialog>
  )
}
