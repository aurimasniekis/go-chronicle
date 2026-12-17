/**
 * Where events go in the week view. Pure functions, so they are tested on
 * their own (layout.test.ts).
 */

/** A timed event within one day, in minutes after midnight. */
export interface Span {
  id: string
  start: number
  end: number
}

export interface Placed extends Span {
  /** Column of the event within its group of overlapping events, from 0. */
  column: number
  /** Columns of that group. */
  columns: number
  /** Columns the event may take, from its own: free ones to its right widen it. */
  span: number
}

/**
 * layoutDay places overlapping events side by side. Events that overlap form
 * a group; each takes the first column free at its start, and every event of
 * a group shares the group's number of columns. An event then widens into
 * columns to its right that nothing overlapping it uses.
 *
 * `minLength` is the shortest an event is drawn, so that two short events
 * whose blocks would touch are placed side by side rather than on top of
 * each other.
 */
export function layoutDay(spans: readonly Span[], minLength = 0): Placed[] {
  const items = spans
    .map((s) => ({ ...s, drawnEnd: Math.max(s.end, s.start + minLength) }))
    .sort((a, b) => a.start - b.start || b.drawnEnd - a.drawnEnd || a.id.localeCompare(b.id))
  const out: Placed[] = []
  let group: (typeof items)[number][] = []
  let cols: number[] = [] // drawn end of the last event in each column
  let groupEnd = -Infinity
  let place: number[] = []

  const flush = () => {
    const n = cols.length
    group.forEach((e, i) => {
      const column = place[i]!
      let span = 1
      for (let c = column + 1; c < n; c++) {
        if (group.some((o, j) => place[j] === c && o.start < e.drawnEnd && e.start < o.drawnEnd)) break
        span++
      }
      out.push({ id: e.id, start: e.start, end: e.end, column, columns: n, span })
    })
    group = []
    cols = []
    place = []
  }

  for (const e of items) {
    if (e.start >= groupEnd && group.length) flush()
    let c = cols.findIndex((end) => end <= e.start)
    if (c < 0) {
      c = cols.length
      cols.push(e.drawnEnd)
    } else cols[c] = e.drawnEnd
    group.push(e)
    place.push(c)
    groupEnd = group.length === 1 ? e.drawnEnd : Math.max(groupEnd, e.drawnEnd)
  }
  if (group.length) flush()
  return out
}

/** An event in the all-day lane, by day columns: [start, end). */
export interface Bar {
  id: string
  start: number
  end: number
}

/**
 * layoutBars stacks all-day events in rows: longer ones first, each in the
 * top row where it fits. Returns the row of each event and the rows used.
 */
export function layoutBars(bars: readonly Bar[]): { rows: Map<string, number>; count: number } {
  const sorted = [...bars].sort((a, b) => a.start - b.start || b.end - b.start - (a.end - a.start) || a.id.localeCompare(b.id))
  const taken: Bar[][] = []
  const rows = new Map<string, number>()
  for (const b of sorted) {
    let r = taken.findIndex((row) => row.every((o) => o.end <= b.start || b.end <= o.start))
    if (r < 0) {
      r = taken.length
      taken.push([])
    }
    taken[r]!.push(b)
    rows.set(b.id, r)
  }
  return { rows, count: taken.length }
}
