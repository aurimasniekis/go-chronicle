import { describe, expect, it } from 'vitest'
import { addDays, addMonths, dateKey, dayStart, daysBetween, instantOf, isDateKey, keyAt, minuteOfDay, parseHHMM, startOfWeek, weekday } from './time'

describe('date keys', () => {
  it('adds days across months and years', () => {
    expect(addDays('2026-12-30', 3)).toBe('2027-01-02')
    expect(addDays('2024-03-01', -1)).toBe('2024-02-29')
    expect(daysBetween('2026-12-14', '2026-12-21')).toBe(7)
  })

  it('knows the weekday and the start of a week', () => {
    expect(weekday('2026-12-17')).toBe(4) // Thursday
    expect(startOfWeek('2026-12-17', 'monday')).toBe('2026-12-14')
    expect(startOfWeek('2026-12-17', 'sunday')).toBe('2026-12-13')
    expect(startOfWeek('2026-12-17', 'saturday')).toBe('2026-12-12')
    expect(startOfWeek('2026-12-14', 'monday')).toBe('2026-12-14')
  })

  it('adds months, keeping the day where it exists', () => {
    expect(addMonths('2026-01-31', 1)).toBe('2026-02-28')
    expect(addMonths('2026-12-17', 1)).toBe('2027-01-17')
    expect(addMonths('2026-01-15', -1)).toBe('2025-12-15')
  })

  it('checks keys', () => {
    expect(isDateKey('2026-12-17')).toBe(true)
    expect(isDateKey('2026-13-45')).toBe(false)
    expect(isDateKey('yesterday')).toBe(false)
    expect(dateKey(2026, 3, 9)).toBe('2026-03-09')
  })
})

describe('zones', () => {
  it('finds where a day starts', () => {
    expect(new Date(dayStart('2026-12-17', 'UTC')).toISOString()).toBe('2026-12-17T00:00:00.000Z')
    expect(new Date(dayStart('2026-12-17', 'Europe/Vilnius')).toISOString()).toBe('2026-12-16T22:00:00.000Z')
    expect(new Date(dayStart('2026-07-01', 'America/New_York')).toISOString()).toBe('2026-07-01T04:00:00.000Z')
  })

  it('reads the wall clock of an instant', () => {
    const t = Date.parse('2026-12-14T09:30:00+02:00')
    expect(keyAt(t, 'Europe/Vilnius')).toBe('2026-12-14')
    expect(minuteOfDay(t, 'Europe/Vilnius')).toBe(9 * 60 + 30)
    expect(minuteOfDay(t, 'UTC')).toBe(7 * 60 + 30)
    expect(keyAt(Date.parse('2026-12-14T23:30:00Z'), 'Europe/Vilnius')).toBe('2026-12-15')
  })

  it('handles changes to and from summer time', () => {
    // Europe/Vilnius skips 03:00–04:00 on 2026-03-29.
    expect(new Date(instantOf('2026-03-29', 5 * 60, 'Europe/Vilnius')).toISOString()).toBe('2026-03-29T02:00:00.000Z')
    expect(dayStart('2026-03-30', 'Europe/Vilnius') - dayStart('2026-03-29', 'Europe/Vilnius')).toBe(23 * 3_600_000)
    // and repeats 03:00–04:00 on 2026-10-25.
    expect(dayStart('2026-10-26', 'Europe/Vilnius') - dayStart('2026-10-25', 'Europe/Vilnius')).toBe(25 * 3_600_000)
    expect(new Date(instantOf('2026-10-25', 2 * 60, 'Europe/Vilnius')).toISOString()).toBe('2026-10-24T23:00:00.000Z')
  })

  it('reads HH:MM', () => {
    expect(parseHHMM('09:30', 0)).toBe(570)
    expect(parseHHMM('nine', 480)).toBe(480)
    expect(parseHHMM(undefined, 60)).toBe(60)
  })
})
