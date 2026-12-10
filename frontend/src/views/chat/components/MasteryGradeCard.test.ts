import assert from 'node:assert/strict'
import test, { type TestContext } from 'node:test'
import * as masteryCards from '../../../utils/masteryCards.ts'
import { fixture } from '../../../test-utils/vueFixture.ts'

const options = [
  { label: 'A', body: 'A linearly independent spanning set' },
  { label: 'B', body: 'Any spanning set' },
]

const grade = (fields: Record<string, unknown> = {}, result: Record<string, unknown> = {}) => masteryCards.parseMasteryGrade({
  is_correct: false, knowledge_point_id: 'path-1_m0_kp0', question_id: 'q-1',
  mastery: 0.25, threshold: 0.8, gate: 'quantitative', mastered: false,
  result: {
    question_id: 'q-1', is_correct: false, final: true, feedback: '',
    learner_answer: 'B', learner_body: 'Any spanning set', correct_label: 'A',
    correct_body: 'A linearly independent spanning set', explanation: 'A spanning set can be dependent.',
    ...result,
  },
  ...fields,
})

const question = masteryCards.parseMasteryQuestion({
  question_id: 'q-1', prompt: '', question_type: 'choice', objective: { id: 'path-1_m0_kp0', name: 'Basis' },
  options,
})

// One fixture per test: it owns the mock timers, and mounts as many cards as
// the test asks for.
const fixtures = new WeakMap<TestContext, ReturnType<typeof fixture>>()

function mount(t: TestContext, props: Record<string, unknown>) {
  const f = fixtures.get(t) ?? fixture(t)
  fixtures.set(t, f)
  // Card text is rendered by its own module; here it is passed through, since
  // DOM sanitization has its own tests.
  return f.component(new URL('./MasteryGradeCard.vue', import.meta.url), {
    'vue-i18n': { useI18n: () => ({ t: (key: string) => key }) },
    '@/utils/masteryCards': masteryCards,
    '@/utils/masteryText': { renderMasteryText: (text: unknown) => String(text ?? '') },
  }, props).vm
}

test('a wrong pick names what was picked, what was right, and where the objective stands', (t) => {
  const card = mount(t, { grade: grade(), question })
  assert.equal(card.tone, 'wrong')
  assert.equal(card.verdict, 'agentStream.mastery.wrong')
  assert.equal(card.learnerAnswer, 'B. Any spanning set')
  assert.equal(card.correctAnswer, 'A. A linearly independent spanning set')
  assert.equal(card.explanationHtml, 'A spanning set can be dependent.')
  assert.equal(card.standing, true)
  assert.equal(card.metered, true)
  assert.equal(card.objectiveName, 'Basis')
})

test('without the question, the ruling reads the letters off its own payload', (t) => {
  const card = mount(t, { grade: grade() })
  assert.equal(card.learnerAnswer, 'B. Any spanning set')
  assert.equal(card.correctAnswer, 'A. A linearly independent spanning set')
  assert.equal(card.objectiveName, 'agentStream.mastery.mastery')
})

test('a correct answer is not restated as the key, and a mastered objective says so', (t) => {
  const card = mount(t, {
    grade: grade({ is_correct: true, mastery: 0.9, mastered: true },
      { is_correct: true, learner_answer: 'A', learner_body: 'A linearly independent spanning set' }),
  })
  assert.equal(card.tone, 'correct')
  assert.equal(card.verdict, 'agentStream.mastery.correct')
  assert.equal(card.icon, 'check-circle')
  assert.equal(card.correctAnswer, '')
  assert.equal(card.learnerAnswer, 'A. A linearly independent spanning set')
})

test('a partial attempt is read as not right yet', (t) => {
  const card = mount(t, { grade: grade({}, { result: 'partial' }) })
  assert.equal(card.tone, 'wrong')
  assert.equal(card.verdict, 'agentStream.mastery.partial')
})

test('an ungraded attempt claims no verdict and releases no key', (t) => {
  const card = mount(t, {
    grade: grade({ is_correct: null, mastery: 0, threshold: 0.8 }, {
      is_correct: null, result: 'ungraded', correct_label: '', correct_body: '',
      learner_answer: 'I think it is the second one', learner_body: '',
      explanation: 'Could not tell which option that picks.', feedback: 'Could not tell which option that picks.',
    }),
  })
  assert.equal(card.ungraded, true)
  assert.equal(card.tone, 'none')
  assert.equal(card.icon, 'help-circle')
  assert.equal(card.verdict, 'agentStream.mastery.ungraded')
  assert.equal(card.correctAnswer, '')
  assert.equal(card.learnerAnswer, 'I think it is the second one')
  assert.equal(card.feedbackHtml, '', 'feedback that only repeats the explanation is not shown twice')
  assert.equal(card.metered, true)
})

test('a wrong free-text answer is shown as written, with the key when one was stored', (t) => {
  const written = mount(t, {
    grade: grade({}, { learner_answer: 'Any spanning set', learner_body: '', correct_body: 'A linearly independent spanning set' }),
  })
  assert.equal(written.learnerAnswer, 'Any spanning set')
  assert.equal(written.correctAnswer, 'A. A linearly independent spanning set')
  const unlabelled = mount(t, {
    grade: grade({}, { learner_answer: 'x', learner_body: '', correct_label: '', correct_body: 'The least such set' }),
  })
  assert.equal(unlabelled.correctAnswer, '', 'a key with no label is left to the explanation')
})

test('feedback is shown when it says more than the explanation does', (t) => {
  const card = mount(t, { grade: grade({}, { feedback: '  Independence is the part that failed.  ' }) })
  assert.equal(card.feedbackHtml, 'Independence is the part that failed.', 'trimmed, as it is rendered')
})

test('a qualitative gate is a judgement, not a meter', (t) => {
  const card = mount(t, { grade: grade({ gate: 'qualitative', mastery: 1, threshold: 1 }) })
  assert.equal(card.standing, true)
  assert.equal(card.metered, false)
})

test('the question card hides the answer rows it marks itself', (t) => {
  const card = mount(t, { grade: grade(), question, showAnswers: false })
  assert.equal(card.learnerAnswer, 'B. Any spanning set', 'the text is still resolved for the template')
})

test('a cleared objective is named by what cleared it', (t) => {
  const right = { is_correct: true, learner_answer: 'A', learner_body: 'A linearly independent spanning set' }
  const mastered = mount(t, { grade: grade({ is_correct: true, mastery: 0.9, mastered: true }, right) })
  assert.equal(mastered.cleared, 'agentStream.mastery.mastered')
  const understood = mount(t, {
    grade: grade({ is_correct: true, mastery: 1, threshold: 0.5, mastered: true, requirement: 'understand' }, right),
  })
  assert.equal(understood.cleared, 'agentStream.mastery.requirements.understood')
  assert.equal(understood.metered, true, 'the meter still shows, read against the lower gate')
  assert.equal(mount(t, { grade: grade() }).cleared, '', 'an objective not yet cleared wears no tag')
})
