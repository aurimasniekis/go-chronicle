/** secondFactorBody tells a 6-digit code from a recovery code, so one field takes both. */
export function secondFactorBody(input: string): { code: string } | { recovery_code: string } {
  const digits = input.replace(/\s/g, '')
  return /^\d{6}$/.test(digits) ? { code: digits } : { recovery_code: input.trim() }
}
