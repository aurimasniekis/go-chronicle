import { Badge } from '@/components/ui/badge'

const tones = { success: 'neutral', failure: 'danger', denied: 'warning' } as const

export function OutcomeBadge({ outcome = 'unknown' }: { outcome?: string }) {
  return <Badge tone={tones[outcome as keyof typeof tones] ?? 'neutral'}>{outcome}</Badge>
}
