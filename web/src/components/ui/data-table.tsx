import * as React from 'react'
import { rowSortingFeature, tableFeatures, useTable, type ColumnDef, type RowData } from '@tanstack/react-table'
import { useVirtualizer } from '@tanstack/react-virtual'
import { ArrowDown, ArrowUp } from 'lucide-react'
import { cn } from '@/lib/utils'
import { Skeleton } from './feedback'

const features = tableFeatures({ rowSortingFeature })

export interface Column<T> {
  id: string
  header: string
  cell: (row: T) => React.ReactNode
  /** The server can sort by this column; the header becomes a button. */
  sortable?: boolean
  align?: 'left' | 'right'
  /** CSS width, such as '8rem'. Columns without one share the rest. */
  width?: string
  /** Hide below this screen width. */
  from?: 'sm' | 'md' | 'lg' | 'xl'
  className?: string
}

/** Sort is a column and direction; tables keep it in the URL and the server sorts. */
export interface Sort {
  id: string
  desc: boolean
}

interface DataTableProps<T> {
  /** Accessible name of the table. */
  label: string
  columns: Column<T>[]
  rows: T[] | undefined
  rowId: (row: T) => string
  /** Opens a row. Put a real link or button in the first column too, for the keyboard. */
  onRowClick?: (row: T) => void
  selectedId?: string
  sort?: Sort
  onSortChange?: (sort: Sort) => void
  /** Shown instead of rows when the list is empty. */
  empty?: React.ReactNode
  /** While other rows are on their way: the old ones are shown dimmed. */
  busy?: boolean
  /** Renders only visible rows, in a scroll area of this CSS height. For lists of hundreds. */
  virtualHeight?: string
  rowHeight?: number
  className?: string
}

const hidden = { sm: 'max-sm:hidden', md: 'max-md:hidden', lg: 'max-lg:hidden', xl: 'max-xl:hidden' }

/** DataTable is a dense table. Sorting, filtering and paging are the server's; `rows: undefined` shows a skeleton. */
export function DataTable<T extends RowData>({ label, columns, rows, rowId, onRowClick, selectedId, sort, onSortChange, empty, busy, virtualHeight, rowHeight = 36, className }: DataTableProps<T>) {
  const defs = React.useMemo<ColumnDef<typeof features, T, unknown>[]>(
    () => columns.map((c) => ({ id: c.id, accessorFn: (row: T) => row, header: c.header, enableSorting: !!c.sortable, cell: (x) => c.cell(x.row.original) })),
    [columns],
  )
  const table = useTable({
    features,
    columns: defs,
    data: rows ?? [],
    getRowId: rowId,
    manualSorting: true,
    enableSortingRemoval: false,
    state: { sorting: sort ? [sort] : [] },
    onSortingChange: (u) => {
      const next = (typeof u === 'function' ? u(sort ? [sort] : []) : u)[0]
      if (next) onSortChange?.(next)
    },
  })
  const meta = new Map(columns.map((c) => [c.id, c]))
  const scroll = React.useRef<HTMLDivElement>(null)
  const all = table.getRowModel().rows
  const virtual = useVirtualizer({ count: virtualHeight ? all.length : 0, getScrollElement: () => scroll.current, estimateSize: () => rowHeight, overscan: 12 })
  const items = virtual.getVirtualItems()
  const shown = virtualHeight ? items.map((i) => all[i.index]!) : all
  const before = items[0]?.start ?? 0
  const after = virtualHeight ? virtual.getTotalSize() - (items.at(-1)?.end ?? 0) : 0
  const cellClass = (c: Column<T>) => cn(c.align === 'right' && 'text-right', c.from && hidden[c.from], c.className)

  return (
    <div ref={scroll} style={virtualHeight ? { height: virtualHeight } : undefined} className={cn('overflow-auto rounded-lg border border-subtle bg-surface', className)}>
      <table aria-label={label} aria-busy={busy || !rows || undefined} aria-rowcount={virtualHeight ? all.length + 1 : undefined} className="w-full border-separate border-spacing-0 text-[13px]">
        <thead className="sticky top-0 z-10 bg-surface">
          <tr>
            {table.getHeaderGroups()[0]?.headers.map((h) => {
              const c = meta.get(h.column.id)!
              const dir = h.column.getIsSorted()
              return (
                <th
                  key={h.id}
                  scope="col"
                  style={{ width: c.width }}
                  aria-sort={dir ? (dir === 'desc' ? 'descending' : 'ascending') : undefined}
                  className={cn('h-8 border-b border-subtle px-3 text-left text-micro whitespace-nowrap text-muted', cellClass(c))}
                >
                  {c.sortable && onSortChange ? (
                    <button type="button" onClick={h.column.getToggleSortingHandler()} className={cn('-mx-1 inline-flex h-6 items-center gap-1 rounded-xs px-1 hover:text-primary', dir && 'text-primary')}>
                      {c.header}
                      {dir === 'desc' ? <ArrowDown className="size-3" aria-hidden="true" /> : dir === 'asc' ? <ArrowUp className="size-3" aria-hidden="true" /> : null}
                    </button>
                  ) : (
                    c.header
                  )}
                </th>
              )
            })}
          </tr>
        </thead>
        <tbody className={cn('transition-opacity', busy && 'opacity-60')}>
          {before > 0 && <Spacer height={before} span={columns.length} />}
          {!rows &&
            Array.from({ length: 6 }, (_, i) => (
              <tr key={i}>
                {columns.map((c) => (
                  <td key={c.id} className={cn('border-b border-subtle px-3', cellClass(c))} style={{ height: rowHeight }}>
                    <Skeleton className="h-3 w-3/5" />
                  </td>
                ))}
              </tr>
            ))}
          {shown.map((r) => (
            // The first column holds the control for the keyboard; the row is a larger target for the mouse.
             
            <tr
              key={r.id}
              data-selected={r.id === selectedId || undefined}
              onClick={
                onRowClick &&
                ((e) => {
                  if (!(e.target as HTMLElement).closest('a, button, input, label') && !window.getSelection()?.toString()) onRowClick(r.original)
                })
              }
              className={cn('group data-selected:bg-accent-soft', onRowClick && 'cursor-pointer hover:bg-surface-hover')}
            >
              {columns.map((c) => (
                <td key={c.id} style={{ height: rowHeight }} className={cn('border-b border-subtle px-3 py-1 text-secondary group-last:border-b-0', cellClass(c))}>
                  {c.cell(r.original)}
                </td>
              ))}
            </tr>
          ))}
          {after > 0 && <Spacer height={after} span={columns.length} />}
        </tbody>
      </table>
      {rows?.length === 0 && empty}
    </div>
  )
}

function Spacer({ height, span }: { height: number; span: number }) {
  return (
    <tr aria-hidden="true">
      <td colSpan={span} style={{ height, padding: 0 }} />
    </tr>
  )
}
