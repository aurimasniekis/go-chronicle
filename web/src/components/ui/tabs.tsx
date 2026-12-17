import * as React from 'react'
import { Tabs as T } from 'radix-ui'
import { cn } from '@/lib/utils'

export const Tabs = T.Root

export function TabsList({ className, ...props }: React.ComponentProps<typeof T.List>) {
  return <T.List className={cn('no-scrollbar flex gap-4 overflow-x-auto border-b border-subtle', className)} {...props} />
}

export function TabsTrigger({ className, ...props }: React.ComponentProps<typeof T.Trigger>) {
  return (
    <T.Trigger
      className={cn(
        'relative -mb-px inline-flex h-9 items-center gap-2 border-b-2 border-transparent text-[13px] font-medium whitespace-nowrap text-muted transition-colors duration-150 ease-standard',
        'hover:text-primary data-[state=active]:border-accent data-[state=active]:text-primary [&_svg]:size-4',
        className,
      )}
      {...props}
    />
  )
}

export function TabsContent({ className, ...props }: React.ComponentProps<typeof T.Content>) {
  return <T.Content className={cn('pt-4 outline-none', className)} {...props} />
}
