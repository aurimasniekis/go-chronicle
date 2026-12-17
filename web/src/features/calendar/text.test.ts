import { expect, it } from 'vitest'
import { plainText, safeURL } from './text'

it('reads HTML descriptions as text', () => {
  expect(plainText('Agenda:<br>1. Intro<p>Notes</p><script>alert(1)</script><img src=x onerror=alert(1)>')).toBe('Agenda:\n1. Intro\nNotes')
  expect(plainText('a < b and c > d')).toBe('a < b and c > d')
  expect(plainText('<ul><li>One</li><li>Two</li></ul>')).toBe('One\n\nTwo')
  expect(plainText(undefined)).toBe('')
})

it('offers only web links', () => {
  expect(safeURL('https://meet.example.com/abc')).toBe('https://meet.example.com/abc')
  expect(safeURL('javascript:alert(1)')).toBeUndefined()
  expect(safeURL('not a url')).toBeUndefined()
})
