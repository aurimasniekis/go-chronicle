import { render } from '@testing-library/react'
import { expect, it } from 'vitest'
import { Markdown } from './markdown'

it('renders hostile Markdown without scripts, raw HTML or remote content', () => {
  const { container } = render(
    <Markdown
      source={[
        '# Title',
        '<script>alert(1)</script><img src=x onerror=alert(1)><iframe src="https://evil.example"></iframe>',
        '[click](javascript:alert(1)) ![pixel](https://evil.example/p.gif)',
        '- [x] done',
        '| a |\n| - |\n| b |',
      ].join('\n\n')}
    />,
  )
  expect(container.querySelector('h1')).toHaveTextContent('Title')
  expect(container.querySelector('script, img, iframe, [onerror]')).toBeNull()
  expect([...container.querySelectorAll('a')].map((a) => a.getAttribute('href') ?? '')).toEqual([expect.not.stringContaining('javascript'), 'https://evil.example/p.gif'])
  for (const a of container.querySelectorAll('a')) expect(a.rel).toContain('noopener')
  expect(container.querySelector('input')).toBeDisabled()
  expect(container.querySelector('td')).toHaveTextContent('b')
})
