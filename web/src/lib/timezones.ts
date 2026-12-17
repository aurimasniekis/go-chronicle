let cached: string[] | undefined

/** timeZones lists the IANA zones this browser knows, UTC first. */
export function timeZones(): string[] {
  if (cached) return cached
  let zones: string[]
  try {
    zones = Intl.supportedValuesOf('timeZone')
  } catch {
    // Older browsers: the zone of this browser is still a choice.
    zones = [Intl.DateTimeFormat().resolvedOptions().timeZone]
  }
  cached = ['UTC', ...zones.filter((z) => z !== 'UTC')]
  return cached
}
