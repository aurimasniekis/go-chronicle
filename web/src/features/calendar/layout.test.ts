import { describe, expect, it } from 'vitest'
import { layoutBars, layoutDay, type Placed } from './layout'

const byId = (p: Placed[]) => Object.fromEntries(p.map((x) => [x.id, { column: x.column, columns: x.columns, span: x.span }]))

describe('layoutDay', () => {
  it('gives events that do not overlap the full width', () => {
    expect(byId(layoutDay([{ id: 'a', start: 540, end: 600 }, { id: 'b', start: 600, end: 660 }]))).toEqual({
      a: { column: 0, columns: 1, span: 1 },
      b: { column: 0, columns: 1, span: 1 },
    })
  })

  it('places overlapping events side by side', () => {
    expect(
      byId(
        layoutDay([
          { id: 'a', start: 540, end: 660 },
          { id: 'b', start: 570, end: 630 },
          { id: 'c', start: 600, end: 720 },
        ]),
      ),
    ).toEqual({
      a: { column: 0, columns: 3, span: 1 },
      b: { column: 1, columns: 3, span: 1 },
      c: { column: 2, columns: 3, span: 1 },
    })
  })

  it('reuses a column once it is free', () => {
    const p = byId(
      layoutDay([
        { id: 'a', start: 540, end: 600 },
        { id: 'b', start: 540, end: 720 },
        { id: 'c', start: 600, end: 660 },
      ]),
    )
    expect(p.b).toEqual({ column: 0, columns: 2, span: 1 })
    expect(p.a).toEqual({ column: 1, columns: 2, span: 1 })
    expect(p.c).toEqual({ column: 1, columns: 2, span: 1 })
  })

  it('widens an event into free columns to its right', () => {
    // a overlaps b and c; b and c overlap each other, d only overlaps a.
    const p = byId(
      layoutDay([
        { id: 'a', start: 0, end: 300 },
        { id: 'b', start: 0, end: 60 },
        { id: 'c', start: 30, end: 90 },
        { id: 'd', start: 120, end: 180 },
      ]),
    )
    expect(p.a).toEqual({ column: 0, columns: 3, span: 1 })
    expect(p.b).toEqual({ column: 1, columns: 3, span: 1 })
    expect(p.c).toEqual({ column: 2, columns: 3, span: 1 })
    expect(p.d).toEqual({ column: 1, columns: 3, span: 2 })
  })

  it('keeps separate groups apart', () => {
    const p = byId(
      layoutDay([
        { id: 'a', start: 0, end: 60 },
        { id: 'b', start: 30, end: 60 },
        { id: 'c', start: 120, end: 180 },
      ]),
    )
    expect(p.c).toEqual({ column: 0, columns: 1, span: 1 })
    expect(p.a!.columns).toBe(2)
  })

  it('draws short events at their minimum length', () => {
    const spans = [
      { id: 'a', start: 600, end: 600 },
      { id: 'b', start: 610, end: 615 },
    ]
    expect(byId(layoutDay(spans)).b!.columns).toBe(1)
    expect(byId(layoutDay(spans, 20)).b).toEqual({ column: 1, columns: 2, span: 1 })
  })

  it('is stable for equal events', () => {
    const p = layoutDay([
      { id: 'b', start: 60, end: 120 },
      { id: 'a', start: 60, end: 120 },
    ])
    expect(p.map((x) => [x.id, x.column])).toEqual([
      ['a', 0],
      ['b', 1],
    ])
  })

  it('handles nothing', () => expect(layoutDay([])).toEqual([]))
})

describe('layoutBars', () => {
  it('stacks overlapping all-day events', () => {
    const { rows, count } = layoutBars([
      { id: 'week', start: 0, end: 7 },
      { id: 'mon', start: 0, end: 1 },
      { id: 'tue', start: 1, end: 2 },
      { id: 'trip', start: 1, end: 4 },
    ])
    expect(count).toBe(3)
    expect(rows.get('week')).toBe(0)
    expect(rows.get('mon')).toBe(1)
    expect(rows.get('trip')).toBe(1)
    expect(rows.get('tue')).toBe(2)
  })

  it('puts events that do not overlap in one row', () => {
    const { rows, count } = layoutBars([
      { id: 'a', start: 0, end: 2 },
      { id: 'b', start: 2, end: 4 },
    ])
    expect(count).toBe(1)
    expect(rows.get('b')).toBe(0)
  })
})
