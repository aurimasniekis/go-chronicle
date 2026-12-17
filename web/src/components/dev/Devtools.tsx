import { TanStackDevtools } from '@tanstack/react-devtools'
import { formDevtoolsPlugin } from '@tanstack/react-form-devtools'
import { ReactQueryDevtoolsPanel } from '@tanstack/react-query-devtools'
import { TanStackRouterDevtoolsPanel } from '@tanstack/react-router-devtools'

/**
 * Devtools is lazy-loaded from the root route in development only: one
 * TanStack Devtools panel with Query, Router and Form, its button at the
 * bottom right, clear of the sidebar's user menu.
 */
export default function Devtools() {
  return (
    <TanStackDevtools
      config={{ position: 'bottom-right', hideUntilHover: false }}
      plugins={[
        { id: 'query', name: 'TanStack Query', render: <ReactQueryDevtoolsPanel /> },
        { id: 'router', name: 'TanStack Router', render: <TanStackRouterDevtoolsPanel /> },
        formDevtoolsPlugin(),
      ]}
    />
  )
}
