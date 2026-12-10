import assert from 'node:assert/strict'
import test, { type TestContext } from 'node:test'
import * as masteryCards from '../../../utils/masteryCards.ts'
import { fixture } from '../../../test-utils/vueFixture.ts'

// The fixtures are statuses; one that does not parse is a broken test.
function status(fields: Record<string, unknown> = {}, next: Record<string, unknown> = {}): masteryCards.MasteryStatus {
  const parsed = masteryCards.parseMasteryStatus({
    status: 'active', path_id: 'path-1', path_name: 'Linear algebra', goal: 'Diagonalise a matrix',
    sources: [{ id: 'kb-1', kind: 'knowledge_base', label: 'Notes', available: true }],
    map: { counts: { mastered: 1, learning: 2, new: 9, total: 12 }, due_reviews: 0, complete: false },
    next: { action: 'practice', module_name: 'Vectors', knowledge_point_name: 'Basis', ...next },
    ...fields,
  })
  assert.ok(parsed, 'the fixture is a mastery status')
  return parsed
}

// One fixture per test: it owns the mock timers, and mounts as many cards as
// the test asks for.
const fixtures = new WeakMap<TestContext, ReturnType<typeof fixture>>()

function mount(t: TestContext, statusValue: masteryCards.MasteryStatus) {
  const f = fixtures.get(t) ?? fixture(t)
  fixtures.set(t, f)
  return f.component(new URL('./MasteryStatusCard.vue', import.meta.url), {
    'vue-i18n': { useI18n: () => ({ t: (key: string, params?: Record<string, unknown>) => (params ? `${key} ${JSON.stringify(params)}` : key) }) },
    '@/utils/masteryCards': masteryCards,
  }, { status: statusValue }).vm
}

test('the path is read by how far it has got and what comes next', (t) => {
  const card = mount(t, status())
  assert.equal(card.percent, 8)
  assert.equal(card.nextText, 'agentStream.mastery.action.practice · Vectors · Basis')
})

test('every step the tutor can take has a label of its own', (t) => {
  const labels: Record<string, string> = {}
  for (const action of ['answer_pending', 'probe', 'teach', 'practice', 'assess', 'review']) {
    labels[action] = mount(t, status({}, { action })).nextText
  }
  assert.deepEqual(labels, {
    answer_pending: 'agentStream.mastery.action.answer_pending · Vectors · Basis',
    probe: 'agentStream.mastery.action.probe · Vectors · Basis',
    teach: 'agentStream.mastery.action.teach · Vectors · Basis',
    practice: 'agentStream.mastery.action.practice · Vectors · Basis',
    assess: 'agentStream.mastery.action.assess · Vectors · Basis',
    review: 'agentStream.mastery.action.review · Vectors · Basis',
  })
})

test('a finished path says so, and an objective without a name is still a step', (t) => {
  const finished = mount(t, status({ map: { counts: { mastered: 4, total: 4 }, complete: true } }, { action: 'complete' }))
  assert.equal(finished.percent, 100)
  assert.equal(finished.nextText, 'agentStream.mastery.complete')
  assert.equal(mount(t, status({}, { module_name: '', knowledge_point_name: '' })).nextText,
    'agentStream.mastery.action.practice')
})

test('a path with no outline has nothing to practise, and no meter', (t) => {
  const empty = masteryCards.parseMasteryStatus({ status: 'empty', path_id: 'path-1' })
  assert.ok(empty, 'the fixture is a mastery status')
  const card = mount(t, empty)
  assert.equal(card.nextText, 'agentStream.mastery.emptyPath')
  assert.equal(card.percent, 0)
})

test('an unknown step is shown by its objective alone', (t) => {
  assert.equal(mount(t, status({}, { action: 'something_new' })).nextText, 'Vectors · Basis')
})

test('a step back to a prerequisite says which objective it is for', (t) => {
  const unblocks = { id: 'path-1_m3_kp0', name: 'Diagonalisation' }
  const back = mount(t, status({}, { unblocks }))
  assert.equal(back.stepBack,
    'agentStream.mastery.route.stepBack {"where":"Vectors · Basis","aim":"Diagonalisation"}')
  assert.equal(mount(t, status({}, { unblocks: { id: 'x', name: '' } })).stepBack, '',
    'nothing is stepped back for unless it is named')
  assert.equal(mount(t, status({ status: 'empty' }, { unblocks })).stepBack, '')
})

test('the next objective says what it asks where that is not mastery; what is not required is not counted', (t) => {
  const counts = { mastered: 1, learning: 2, new: 5, total: 8, not_required: 4 }
  const card = mount(t, status({ map: { counts, complete: false } }, { action: 'teach', requirement: 'familiar' }))
  assert.equal(card.nextRequirement, 'agentStream.mastery.requirements.familiar')
  assert.equal(card.nextText, 'agentStream.mastery.action.teach · Vectors · Basis', 'the step itself is as it was')
  assert.equal(card.percent, 13, 'one of the eight the route requires, not of all twelve')
  assert.equal(mount(t, status({}, { requirement: 'understand' })).nextRequirement, 'agentStream.mastery.requirements.understand')
  assert.equal(mount(t, status()).nextRequirement, '', 'an objective to master says nothing')
  assert.equal(mount(t, status({}, { action: 'complete' })).nextRequirement, '')
})
