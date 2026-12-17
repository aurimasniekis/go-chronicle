import { expect, it } from 'vitest'
import { ApiError } from './api/client'
import { firstError, serverErrors, submitTo } from './form'

const refused = new ApiError(422, 'validation_failed', 'two problems', {
  fields: [
    { field: 'password', message: 'password: shorter than 12 characters' },
    { field: 'secret', message: 'unknown' },
  ],
})

it('puts server errors next to their fields and the rest above the form', async () => {
  expect(serverErrors(refused, ['password'])).toEqual({ fields: { password: 'shorter than 12 characters' }, form: 'secret: unknown' })
  expect(serverErrors(new ApiError(409, 'conflict', 'taken'), ['password'])).toEqual({ fields: {}, form: 'taken' })
  await expect(submitTo(() => Promise.resolve(1), [])).resolves.toBeUndefined()
})

it('finds the text of an error', () => {
  expect(firstError([undefined, 'a', 'b'])).toBe('a')
  expect(firstError([{ form: 'f', fields: {} }])).toBe('f')
  expect(firstError([{ fields: {} }])).toBeUndefined()
})
