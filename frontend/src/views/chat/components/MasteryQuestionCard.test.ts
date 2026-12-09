import assert from 'node:assert/strict'
import test, { type TestContext } from 'node:test'
import * as vue from 'vue'
import * as masteryCards from '../../../utils/masteryCards.ts'
import { fixture } from '../../../test-utils/vueFixture.ts'

// The fixtures are questions; one that does not parse is a broken test.
function question(raw: unknown): masteryCards.MasteryQuestion {
  const parsed = masteryCards.parseMasteryQuestion(raw)
  assert.ok(parsed, 'the fixture is a mastery question')
  return parsed
}

const choice = question({
  question_id: 'q-1', prompt: 'What is a basis?', question_type: 'choice',
  objective: { id: 'path-1_m0_kp0', name: 'Basis' }, difficulty: 'medium', attempt: 2,
  options: [{ label: 'A', body: 'A linearly independent spanning set' }, { label: 'B', body: 'Any spanning set' }],
  allow_free_text: true,
})
const free = question({
  question_id: 'q-2', prompt: 'Why does independence matter?', question_type: 'short',
  objective: { id: 'path-1_m0_kp0', name: 'Basis' }, options: [],
})
const [optionA, optionB] = choice.options

const call = (toolName: string, toolData: unknown, fields: Record<string, unknown> = {}) => ({
  type: 'tool_call', tool_name: toolName, pending: false, success: true, tool_data: toolData, ...fields,
})
const graded = (result: Record<string, unknown> = {}, questionId = 'q-1') => call('mastery_grade', {
  display_type: 'mastery_grade',
  mastery_grade: {
    knowledge_point_id: 'path-1_m0_kp0', question_id: questionId, mastery: 0.25, threshold: 0.8,
    gate: 'quantitative', mastered: false,
    result: {
      question_id: questionId, is_correct: false, final: true, learner_answer: 'B', learner_body: 'Any spanning set',
      correct_label: 'A', explanation: 'A spanning set can be dependent.', feedback: '', ...result,
    },
  },
})
const rejected = (reason = '') => call('mastery_grade', {
  mastery_answer_rejected: { question_id: 'q-1', message: 'no', ...(reason ? { reason } : {}) },
}, { success: false, error: reason ? 'This question was already completed.' : 'These answers could not be submitted.' })
const skippedCall = () => call('mastery_skip_question', {
  mastery_skip_question: { status: 'skipped', skipped: true, question_id: 'q-1' },
})
const repaired = (fields: Record<string, unknown>) => call('mastery_repair_question', {
  mastery_repair_question: { status: 'repaired', question_id: 'q-1', ...fields },
})

type Pending = { questionId: string; kind: 'answer' | 'skip' } | null

interface Host {
  calls: Array<[string, string, string?]>
  rulings: vue.Ref<masteryCards.MasteryRulings>
  busy: vue.Ref<boolean>
  pending: vue.Ref<Pending>
  submit: (id: string, text: string) => boolean
  skip: (id: string) => boolean
}

// The chat view as far as a card is concerned: what was ruled, whether a turn
// is running, and what the card asked for.
function host(events: unknown[] = []): Host {
  const view: Host = {
    calls: [],
    rulings: vue.ref(masteryCards.collectMasteryRulings([{ agentEventStream: events }])),
    busy: vue.ref(false),
    pending: vue.ref<Pending>(null),
    submit: (id, text) => { view.calls.push(['submit', id, text]); return true },
    skip: (id) => { view.calls.push(['skip', id]); return true },
  }
  return view
}

const fixtures = new WeakMap<TestContext, ReturnType<typeof fixture>>()

function mount(t: TestContext, question: masteryCards.MasteryQuestion, hostValue?: Host) {
  const f = fixtures.get(t) ?? fixture(t)
  fixtures.set(t, f)
  return f.component(new URL('./MasteryQuestionCard.vue', import.meta.url), {
    // The card finds its host the way any injected service is found; a view
    // without one passes none.
    vue: {
      ...vue,
      inject: (key: unknown, fallback?: unknown) => key === masteryCards.masteryCardHostKey ? hostValue : fallback,
    },
    'vue-i18n': { useI18n: () => ({ t: (key: string) => key }) },
    '@/utils/masteryCards': masteryCards,
    '@/utils/masteryText': { renderMasteryText: (text: unknown) => String(text ?? '') },
  }, { question }).vm
}

test('a fresh card answers with the letter picked, or is skipped', (t) => {
  const view = host()
  const card = mount(t, choice, view)
  assert.equal(card.settled, false)
  assert.equal(card.note, 'agentStream.mastery.pickHint')
  // A list the card built lives in its own realm: spread it before comparing.
  assert.deepEqual([...card.meta], ['Basis', 'agentStream.mastery.difficulty.medium', 'agentStream.mastery.attempt'])
  assert.equal(card.optionState(optionB), 'idle')
  card.submit()
  assert.deepEqual(view.calls, [], 'nothing is sent without an answer')
  card.pick('B')
  assert.equal(card.answer, 'B')
  assert.equal(card.optionState(optionB), 'picked')
  assert.equal(card.optionState(optionA), 'idle')
  card.submit()
  card.skip()
  assert.deepEqual(view.calls, [['submit', 'q-1', 'B'], ['skip', 'q-1']])
})

test('a first attempt carries no attempt count, and an unknown difficulty no label', (t) => {
  const card = mount(t, question({
    question_id: 'q-3', prompt: 'p', objective: { name: '' }, difficulty: 'strange', attempt: 1, options: [],
  }))
  assert.deepEqual([...card.meta], [])
})

test('a choice may be answered in the learner\'s own words', (t) => {
  const view = host()
  const card = mount(t, choice, view)
  assert.equal(card.writing, false, 'the options come first')
  card.pick('A')
  card.ownWords = true
  assert.equal(card.writing, true)
  assert.equal(card.answer, '', 'picking an option is not an answer once the learner writes')
  assert.equal(card.note, 'agentStream.mastery.writeHint')
  card.text = '  because it spans and is independent  '
  assert.equal(card.answer, 'because it spans and is independent')
  card.submit()
  assert.deepEqual(view.calls, [['submit', 'q-1', 'because it spans and is independent']])
  card.pick('B')
  assert.equal(card.writing, false, 'picking an option again puts the options back')
  assert.equal(card.answer, 'B')
})

test('a question without options is answered in writing', (t) => {
  const view = host()
  const card = mount(t, free, view)
  assert.equal(card.writing, true)
  assert.equal(card.note, 'agentStream.mastery.writeHint')
  card.text = 'It is what makes the representation unique.'
  card.submit()
  assert.deepEqual(view.calls, [['submit', 'q-2', 'It is what makes the representation unique.']])
})

test('a view that takes no answer shows the question and nothing to click', (t) => {
  const card = mount(t, choice)
  assert.equal(card.host, undefined)
  assert.equal(card.locked, true)
  card.pick('A')
  card.submit()
  card.skip()
  assert.equal(card.answer, '')
})

test('while a turn runs no card can be answered', (t) => {
  const view = host()
  const card = mount(t, choice, view)
  view.busy.value = true
  assert.equal(card.locked, true)
  card.pick('A')
  card.submit()
  assert.equal(card.answer, '')
  assert.deepEqual(view.calls, [])
})

test('the card whose answer the turn carries waits for the ruling', (t) => {
  const view = host()
  const card = mount(t, choice, view)
  const other = mount(t, question({ question_id: 'q-9', prompt: 'p', options: [] }), view)
  view.busy.value = true
  view.pending.value = { questionId: 'q-1', kind: 'answer' }
  assert.equal(card.checking, true)
  assert.equal(card.note, 'agentStream.mastery.checking')
  assert.equal(card.locked, true)
  assert.equal(other.checking, false)
  assert.equal(other.note, 'agentStream.mastery.writeHint', 'another card only waits its turn')
})

test('a final ruling settles the card and marks the options', (t) => {
  const view = host([graded()])
  const card = mount(t, choice, view)
  assert.equal(card.settled, true)
  assert.equal(card.locked, true)
  assert.equal(card.rule, 'wrong')
  assert.equal(card.optionState(optionA), 'correct')
  assert.equal(card.optionState(optionB), 'wrong')
  card.submit()
  card.skip()
  assert.deepEqual(view.calls, [], 'a settled card sends nothing')
  const right = mount(t, choice, host([graded({ is_correct: true, learner_answer: 'A', correct_label: 'A' })]))
  assert.equal(right.rule, 'correct')
  assert.equal(right.optionState(optionA), 'correct')
  assert.equal(right.optionState(optionB), 'idle')
})

test('an ungraded ruling settles the card and marks no option', (t) => {
  const card = mount(t, choice, host([graded({
    is_correct: null, final: true, result: 'ungraded', learner_answer: 'I cannot tell', correct_label: '',
  })]))
  assert.equal(card.settled, true)
  assert.equal(card.ungraded, true)
  assert.equal(card.rule, 'none')
  assert.equal(card.optionState(optionA), 'idle')
  assert.equal(card.optionState(optionB), 'idle')
})

test('a skip sets the card aside without a verdict', (t) => {
  const view = host([skippedCall()])
  const card = mount(t, choice, view)
  assert.equal(card.skipped, true)
  assert.equal(card.settled, true)
  assert.equal(card.rule, 'set-aside')
  card.submit()
  assert.deepEqual(view.calls, [])
})

test('a voided question is closed with no verdict; a corrected one shows the verdict the new key gave', (t) => {
  const voided = mount(t, choice, host([graded(), repaired({ action: 'void', is_correct: null })]))
  assert.equal(voided.voided, true)
  assert.equal(voided.settled, true)
  assert.equal(voided.grade, null, 'what was ruled on it no longer counts')
  assert.equal(voided.rule, 'set-aside')
  assert.equal(voided.optionState(optionA), 'idle')
  voided.submit()
  voided.skip()

  const corrected = mount(t, choice, host([
    graded(), repaired({ action: 'correct', is_correct: true, result: 'correct', feedback: 'It holds.' }),
  ]))
  assert.equal(corrected.voided, false)
  assert.equal(corrected.settled, true)
  assert.equal(corrected.rule, 'correct')
  assert.equal(corrected.grade?.result.isCorrect, true)
  assert.equal(corrected.grade?.result.feedback, 'It holds.')
})

test('a reply the engine could not take reopens the card and says so', (t) => {
  const view = host([rejected()])
  const card = mount(t, choice, view)
  assert.equal(card.settled, false)
  assert.equal(card.locked, false)
  assert.equal(card.note, 'agentStream.mastery.rejected')
  assert.equal(card.rejection.message, 'These answers could not be submitted.')
  card.pick('A')
  card.submit()
  assert.deepEqual(view.calls, [['submit', 'q-1', 'A']])
})

test('a card completed elsewhere is closed, not reopened', (t) => {
  const view = host([rejected('stale_card')])
  const card = mount(t, choice, view)
  assert.equal(card.stale, true)
  assert.equal(card.settled, true)
  assert.equal(card.locked, true)
  assert.equal(card.rule, 'set-aside')
  card.pick('A')
  card.submit()
  assert.deepEqual(view.calls, [])
})

test('a ruling that is not final hands the card back with the attempt on it', (t) => {
  const view = host([graded({ final: false, needs_clarification: true })])
  const card = mount(t, choice, view)
  assert.equal(card.settled, false)
  assert.equal(card.locked, false)
  assert.equal(card.grade.result.final, false, 'the ruling is still shown')
  assert.equal(card.picked, 'B')
  assert.equal(card.answer, 'B')
  const written = mount(t, free, host([graded({ final: false, learner_answer: 'Because it removes redundancy' }, 'q-2')]))
  assert.equal(written.writing, true)
  assert.equal(written.answer, 'Because it removes redundancy')
})

test('the card follows the conversation as rulings arrive', async (t) => {
  const view = host()
  const card = mount(t, choice, view)
  card.pick('B')
  view.busy.value = true
  view.pending.value = { questionId: 'q-1', kind: 'answer' }
  assert.equal(card.checking, true)
  view.rulings.value = masteryCards.collectMasteryRulings([{ agentEventStream: [graded()] }])
  view.busy.value = false
  view.pending.value = null
  await vue.nextTick()
  assert.equal(card.settled, true)
  assert.equal(card.checking, false)
  assert.equal(card.optionState(optionB), 'wrong')
})
