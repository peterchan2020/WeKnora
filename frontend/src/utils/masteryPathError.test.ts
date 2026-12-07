import assert from 'node:assert/strict'
import test from 'node:test'
import { masteryPathErrorMessage } from './masteryPathError.ts'

const t = (key: string) => key

test('a missing knowledge base or path, and a route no model designed, are said in the learner\'s language', () => {
  assert.equal(masteryPathErrorMessage({ status: 404, message: 'mastery knowledge base not found' }, t),
    'chat.mastery.errors.notFound')
  assert.equal(masteryPathErrorMessage({ status: 503, message: 'no learning route could be designed' }, t),
    'chat.mastery.errors.noRoute')
})

test('anything else is reported as it arrived, and silence gets a fallback', () => {
  assert.equal(masteryPathErrorMessage({ status: 409, message: 'mastery path is not active' }, t),
    'mastery path is not active')
  assert.equal(masteryPathErrorMessage({ message: '请求超时' }, t), '请求超时')
  assert.equal(masteryPathErrorMessage({ status: 500, message: '  ' }, t), 'chat.mastery.errors.failed')
  assert.equal(masteryPathErrorMessage(new Error('x'), t), 'x')
  assert.equal(masteryPathErrorMessage(undefined, t), 'chat.mastery.errors.failed')
})
