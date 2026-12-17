import { describe, expect, it } from 'vitest'
import { BYTES_PER_MB, Checker, MB_PER_GIB, lines, parseNumber, shown } from './units'

describe('settings numbers', () => {
  it('shows stored numbers in the typed unit, and 0 as empty', () => {
    expect(shown(2000, 1000)).toBe('2')
    expect(shown(500, 1000)).toBe('0.5')
    expect(shown(4096, MB_PER_GIB)).toBe('4')
    expect(shown(64, MB_PER_GIB)).toBe('0.0625')
    expect(shown(50 * BYTES_PER_MB, BYTES_PER_MB)).toBe('50')
    expect(shown(0)).toBe('')
    expect(shown(undefined)).toBe('')
  })

  it('parses fields back without losing whole stored numbers', () => {
    for (const mb of [64, 256, 300, 512, 4096, 5120, 12345]) expect(parseNumber(shown(mb, MB_PER_GIB), { scale: MB_PER_GIB }).value).toBe(mb)
    expect(parseNumber('1.5', { scale: 1000 }).value).toBe(1500)
    expect(parseNumber('').value).toBe(0)
    expect(parseNumber(' 12 ').value).toBe(12)
  })

  it('refuses what breaks the rules', () => {
    expect(parseNumber('', { required: true }).error).toBe('Required')
    expect(parseNumber('abc').error).toBe('Enter a number')
    expect(parseNumber('-1').error).toBe('Enter a number')
    expect(parseNumber('1.5', { whole: true }).error).toBe('Enter a whole number')
    expect(parseNumber('11', { max: 10, message: 'From 0 to 10' }).error).toBe('From 0 to 10')
    expect(parseNumber('0.05', { min: 0.1, message: 'At least 0.1' }).error).toBe('At least 0.1')
  })

  it('splits lists on lines, commas and spaces', () => {
    expect(lines('ghcr.io/acme/\n\n  docker.io/library/ , quay.io/x/')).toEqual(['ghcr.io/acme/', 'docker.io/library/', 'quay.io/x/'])
    expect(lines('  ')).toEqual([])
  })

  it('collects the first problem per field', () => {
    const c = new Checker()
    expect(c.number('a', 'x')).toBe(0)
    c.check(false, 'a', 'second')
    c.check(false, 'b', 'other')
    c.check(true, 'c', 'never')
    expect(c.errors).toEqual({ a: 'Enter a number', b: 'other' })
    expect(c.ok).toBe(false)
  })
})
