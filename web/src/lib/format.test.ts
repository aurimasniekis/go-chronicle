import { describe, expect, it } from 'vitest'
import { clientName, formatBytes, formatCount, formatDate, formatDateTime, formatDuration, formatMoney, formatTokens, relativeTime } from './format'

describe('format', () => {
  it.each([
    [null, '–'],
    [-1, '–'],
    [0, '0 ms'],
    [999, '999 ms'],
    [1000, '1.0 s'],
    [9999, '9.9 s'],
    [59_999, '59 s'],
    [60_000, '1m 00s'],
    [185_000, '3m 05s'],
    [7_800_000, '2h 10m'],
    [356_400_000, '4d 3h'],
  ])('duration %s', (ms, want) => expect(formatDuration(ms)).toBe(want))

  it.each([
    [undefined, '–'],
    [0, '0 B'],
    [1023, '1023 B'],
    [1536, '1.5 KiB'],
    [20 * 1024 ** 2, '20 MiB'],
    [1024 ** 2 - 1, '1 MiB'],
    [5 * 1024 ** 4, '5 TiB'],
  ])('bytes %s', (n, want) => expect(formatBytes(n)).toBe(want))

  it.each([
    [null, '–'],
    [0, '0'],
    [999, '999'],
    [1000, '1k'],
    [12_345, '12.3k'],
    [100_000, '100k'],
    [999_949, '999.9k'],
    [999_950, '1M'],
    [1_250_000, '1.25M'],
  ])('tokens %s', (n, want) => expect(formatTokens(n)).toBe(want))

  it.each([
    [undefined, '–'],
    ['abc', '–'],
    ['0', '$0.00'],
    ['0.000', '$0.00'],
    ['2', '$2.00'],
    ['12.345', '$12.35'],
    ['1203.995', '$1,204.00'],
    ['0.5', '$0.50'],
    ['0.0042', '$0.0042'],
    ['0.00419999', '$0.0042'],
    ['0.09999', '$0.10'],
    ['0.000000129', '$0.00000013'],
    ['-1.5', '-$1.50'],
    ['9007199254740993.01', '$9,007,199,254,740,993.01'],
  ])('money %s', (v, want) => expect(formatMoney(v)).toBe(want))

  it('counts', () => expect(formatCount(1234567)).toBe('1,234,567'))

  it('times', () => {
    const now = Date.parse('2026-12-17T12:00:00Z')
    expect(relativeTime('2026-12-17T11:59:58Z', now)).toBe('just now')
    expect(relativeTime('2026-12-17T11:57:00Z', now)).toBe('3 min ago')
    expect(relativeTime('2026-12-17T14:00:30Z', now)).toBe('in 2 h')
    expect(relativeTime('2026-12-01T12:00:00Z', now)).toBe('16 d ago')
    expect(formatDate('2026-11-15T12:00:00Z')).toBe('15 Nov 2026')
    for (const none of [null, '', 'nonsense', '0001-01-01T00:00:00Z']) {
      expect(formatDateTime(none)).toBe('–')
      expect(relativeTime(none)).toBe('–')
    }
  })

  it('names clients', () => {
    expect(clientName('Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/130 Safari/537.36')).toBe('Chrome on macOS')
    expect(clientName('curl/8.7.1')).toBe('Script')
    expect(clientName()).toBe('Unknown client')
  })
})
