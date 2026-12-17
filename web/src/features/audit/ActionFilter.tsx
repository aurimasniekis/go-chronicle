import * as React from 'react'
import { Input } from '@/components/ui/input'

/** ActionFilter takes an exact action and suggests `known` ones. It applies on Enter, when a suggestion is picked and when left. */
export function ActionFilter({ value, known, onChange }: { value: string; known: string[]; onChange: (v?: string) => void }) {
  const id = React.useId()
  const [draft, setDraft] = React.useState(value)
  const apply = (v: string) => v.trim() !== value && onChange(v.trim() || undefined)
  return (
    <form
      className="w-56 max-sm:w-full"
      onSubmit={(e) => {
        e.preventDefault()
        apply(draft)
      }}
    >
      <Input
        aria-label="Action"
        placeholder="Action, such as user.update"
        list={id}
        autoCapitalize="none"
        spellCheck={false}
        value={draft}
        onChange={(e) => {
          setDraft(e.target.value)
          // Typing carries the typed text; picking from the list does not.
          if (known.includes(e.target.value) && !(e.nativeEvent as InputEvent).data) apply(e.target.value)
        }}
        onBlur={() => apply(draft)}
      />
      <datalist id={id}>
        {known.map((a) => (
          <option key={a} value={a} />
        ))}
      </datalist>
    </form>
  )
}
