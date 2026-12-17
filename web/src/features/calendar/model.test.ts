import { describe, expect, it } from 'vitest'
import type { Occurrence, Proposal } from '@/lib/api/types'
import { covers, fromOccurrence, fromProposal } from './model'
import { dayStart } from './time'

const occ = (o: Partial<Occurrence>): Occurrence =>
  ({
    ref: 'evt_1',
    event_id: 'evt_1',
    calendar_id: 'cal_1',
    status: 'confirmed',
    busy: true,
    recurring: false,
    all_day: false,
    origin: {},
    event: { uid: 'u', title: 'Standup', status: 'confirmed', start: {}, end: {} },
    start: {},
    end: {},
    start_at: '2026-12-14T07:30:00Z',
    end_at: '2026-12-14T07:45:00Z',
    ...o,
  }) as Occurrence

describe('fromOccurrence', () => {
  it('reads a timed event', () => {
    const i = fromOccurrence(occ({}), 'Europe/Vilnius')
    expect(i).toMatchObject({ allDay: false, title: 'Standup', free: false, private: false })
    expect(i.endAt - i.startAt).toBe(15 * 60_000)
  })

  it('reads an all-day event by its days', () => {
    const i = fromOccurrence(occ({ all_day: true, start: { date: '2026-12-19' }, end: { date: '2026-12-20' } }), 'UTC')
    expect(i).toMatchObject({ allDay: true, startDate: '2026-12-19', endDate: '2026-12-20' })
    expect(covers(i, '2026-12-19', dayStart('2026-12-19', 'UTC'), dayStart('2026-12-20', 'UTC'))).toBe(true)
    expect(covers(i, '2026-12-20', dayStart('2026-12-20', 'UTC'), dayStart('2026-12-21', 'UTC'))).toBe(false)
  })

  it('puts timed events of a day or more in the all-day lane', () => {
    const i = fromOccurrence(occ({ start_at: '2026-12-14T10:00:00Z', end_at: '2026-12-16T09:00:00Z' }), 'UTC')
    expect(i).toMatchObject({ allDay: true, startDate: '2026-12-14', endDate: '2026-12-17' })
  })

  it('marks private and free events', () => {
    const i = fromOccurrence(occ({ busy: false, event: { uid: 'u', title: 'Busy', status: 'confirmed', start: {}, end: {}, visibility: 'private' } }), 'UTC')
    expect(i).toMatchObject({ private: true, free: true })
  })
})

describe('fromProposal', () => {
  const base = {
    id: 'prp_1',
    number: 3,
    operation: 'create',
    calendar_id: 'cal_1',
    calendar: 'work',
    status: 'pending',
    title: 'Vendor call',
    start_at: '2026-12-18T07:30:00Z',
    end_at: '2026-12-18T08:15:00Z',
    all_day: false,
    requester: { kind: 'client', name: 'Test assistant' },
  } as Proposal

  it('draws a pending proposal as a ghost', () => {
    expect(fromProposal(base, 'UTC')).toMatchObject({ key: 'proposal:prp_1', ghost: { proposalId: 'prp_1', action: 'create', client: 'Test assistant' }, allDay: false })
  })

  it('names deletions and skips answers', () => {
    expect(fromProposal({ ...base, operation: 'delete' }, 'UTC')?.title).toBe('Delete: Vendor call')
    expect(fromProposal({ ...base, operation: 'respond' }, 'UTC')).toBeUndefined()
  })

  it('draws into the target calendar of a move', () => {
    expect(fromProposal({ ...base, operation: 'move', target_calendar_id: 'cal_2' }, 'UTC')?.calendarId).toBe('cal_2')
  })
})
