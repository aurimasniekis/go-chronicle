import * as React from 'react'
import { Field } from '@/components/ui/field'
import { NativeSelect } from '@/components/ui/input'
import { Notice } from '@/components/ui/notice'
import type { Restrictions } from '@/lib/api/types'
import { CheckboxGroup, RadioCards, SheetSection, SwitchRow } from './controls'
import { CONFLICT_OPTIONS, HIDDEN_FIELDS, POLICIES, RESTRICTION_FLAGS, type Policy } from './policy'

/** PolicyValue is what MCP clients may do: the policy level and its restrictions. */
export interface PolicyValue {
  policy: Policy
  restrictions: Restrictions
}

/**
 * PolicyFields edits an MCP policy and its restrictions, of a calendar or of
 * an account; `lead` comes first in the policy section.
 */
export function PolicyFields({
  value,
  onChange,
  disabled,
  readOnlyAccess,
  description,
  lead,
}: {
  value: PolicyValue
  onChange: (v: PolicyValue) => void
  disabled?: boolean
  /** Chronicle cannot write to the calendar, so approved changes cannot be applied. */
  readOnlyAccess?: boolean
  description: string
  lead?: React.ReactNode
}) {
  const { policy, restrictions } = value
  const proposes = policy === 'approval_required' || policy === 'auto_approve'
  const reads = proposes || policy === 'read_only'
  const setR = <K extends keyof Restrictions>(key: K, v: Restrictions[K]) => onChange({ policy, restrictions: { ...restrictions, [key]: v } })
  return (
    <>
      <SheetSection title="MCP policy" description={description}>
        {lead}
        {readOnlyAccess && proposes && <Notice tone="warning">Chronicle has read-only access to this calendar, so approved changes cannot be applied. Grant write access at the provider first.</Notice>}
        <RadioCards legend="MCP policy" value={policy} onChange={(p) => onChange({ policy: p, restrictions })} disabled={disabled} options={POLICIES} />
      </SheetSection>

      <SheetSection title="Restrictions" description="Limits on the changes MCP clients may propose or make.">
        {!proposes && <Notice>These apply once clients may propose changes: choose “Approval required” or “Auto-approve”.</Notice>}
        <div className="grid gap-x-5 gap-y-3.5 sm:grid-cols-2">
          {RESTRICTION_FLAGS.map((f) => (
            <SwitchRow key={f.key} label={f.label} hint={f.hint} checked={restrictions[f.key]} onChange={(v) => setR(f.key, v)} disabled={disabled || !proposes} />
          ))}
        </div>
        <Field label="Overlapping events" hint={CONFLICT_OPTIONS.find((o) => o.value === restrictions.conflicts)?.hint}>
          {(p) => (
            <NativeSelect {...p} disabled={disabled || !proposes} value={restrictions.conflicts} onChange={(e) => setR('conflicts', e.target.value as Restrictions['conflicts'])}>
              {CONFLICT_OPTIONS.map((o) => (
                <option key={o.value} value={o.value}>
                  {o.label}
                </option>
              ))}
            </NativeSelect>
          )}
        </Field>
        <CheckboxGroup
          legend="Hidden from MCP clients"
          hint={reads ? 'Clients read events without these details.' : 'Apply once clients may read events.'}
          options={HIDDEN_FIELDS}
          value={restrictions.hidden_fields ?? []}
          onChange={(v) => setR('hidden_fields', v)}
          disabled={disabled || !reads}
          cols={3}
        />
      </SheetSection>
    </>
  )
}
