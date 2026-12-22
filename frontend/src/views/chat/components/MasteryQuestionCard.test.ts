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
  allow_free_text: true, path_id: 'path-1',
})
const free = question({
  question_id: 'q-2', prompt: 'Why does independence matter?', question_type: 'short',
  objective: { id: 'path-1_m0_kp0', name: 'Basis' }, options: [],
})
const [optionA, optionB] = choice.options

const call = (toolName: string, toolData: unknown, fields: Record<string, unknown> = {}) => ({
  type: 'tool_call', tool_name: toolName, pending: false, success: true, tool_data: toolData, ...fields,
})
const graded = (result: Record<string, unknown> = {}, questionId = 'q-1', payload: Record<string, unknown> = {}) => call('mastery_grade', {
  display_type: 'mastery_grade',
  mastery_grade: {
    knowledge_point_id: 'path-1_m0_kp0', question_id: questionId, mastery: 0.25, threshold: 0.8,
    gate: 'quantitative', mastered: false, ...payload,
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
  calls: Array<[kind: string, id: string, answer?: string | masteryCards.MasteryCardSubmission]>
  rulings: vue.Ref<masteryCards.MasteryRulings>
  busy: vue.Ref<boolean>
  pending: vue.Ref<Pending>
  submit: (id: string, answer: masteryCards.MasteryCardSubmission | string) => boolean
  skip: (id: string) => boolean
  say: (text: string) => boolean
}

// The chat view as far as a card is concerned: what was ruled, whether a turn
// is running, and what the card asked for.
function host(events: unknown[] = []): Host {
  const view: Host = {
    calls: [],
    rulings: vue.ref(masteryCards.collectMasteryRulings([{ agentEventStream: events }])),
    busy: vue.ref(false),
    pending: vue.ref<Pending>(null),
    submit: (id, answer) => { view.calls.push(['submit', id, answer]); return true },
    skip: (id) => { view.calls.push(['skip', id]); return true },
    say: (text) => { view.calls.push(['say', text]); return true },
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

// What the card built lives in its own realm; read it back as plain data
// before comparing.
const plain = (value: unknown): unknown => JSON.parse(JSON.stringify(value))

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
  assert.deepEqual(plain(card.answer), { text: '', choiceLabel: 'B', shown: 'B. Any spanning set', pathId: 'path-1' })
  assert.equal(card.optionState(optionB), 'picked')
  assert.equal(card.optionState(optionA), 'idle')
  card.submit()
  card.skip()
  assert.deepEqual(plain(view.calls), [
    ['submit', 'q-1', { text: '', choiceLabel: 'B', shown: 'B. Any spanning set', pathId: 'path-1' }],
    ['skip', 'q-1'],
  ])
})

test('a first attempt carries no attempt count, and an unknown difficulty no label', (t) => {
  const card = mount(t, question({
    question_id: 'q-3', prompt: 'p', objective: { name: '' }, difficulty: 'strange', attempt: 1, options: [],
  }))
  assert.deepEqual([...card.meta], [])
})

// What the dialogue showed, the other way round: the learner wrote the two
// right balances and the reason on a choice card. The words are no pick — an
// account named A is not option A — so the card asks which option they mean
// and sends nothing until they say; what they wrote stays as the reason.
test('words written on a choice confirm an option before anything is sent', (t) => {
  const view = host()
  const card = mount(t, choice, view)
  assert.equal(card.writing, false, 'the options come first')
  card.writing = true
  const words = 'A is left with 600 and B with 150: the whole transaction is rolled back.'
  card.text = words
  assert.equal(card.confirming, true)
  assert.equal(card.answer, '', 'words that name A and B name no option')
  assert.equal(card.note, 'agentStream.mastery.confirmHint')
  card.submit()
  assert.deepEqual(view.calls, [], 'nothing is sent for words alone')

  card.pick('B')
  assert.equal(card.writing, true, 'what they wrote stays')
  assert.equal(card.confirming, false)
  assert.deepEqual(plain(card.answer), {
    text: words, choiceLabel: 'B', pathId: 'path-1',
    shown: `B. Any spanning set\n\n${words}`,
  })
  card.submit()
  assert.deepEqual(plain(view.calls), [['submit', 'q-1', {
    text: words, choiceLabel: 'B', pathId: 'path-1', shown: `B. Any spanning set\n\n${words}`,
  }]])
})

// Words that are one option's full text, exactly, pick that option out for the
// learner; a letter mentioned in passing picks nothing.
test('words matching one option exactly are that option, for the learner to confirm', (t) => {
  const card = mount(t, choice, host())
  card.writing = true
  card.text = '  any   SPANNING set '
  assert.equal(card.picked, 'B', 'one exact match is offered as the pick')
  assert.equal(card.answer.choiceLabel, 'B')
  card.pick('A')
  assert.equal(card.picked, 'A', 'the learner may confirm another')

  const other = mount(t, choice, host())
  other.writing = true
  other.text = 'I think A, since B is too broad.'
  assert.equal(other.picked, '', 'a letter in a sentence is no option')
  assert.equal(other.answer, '')
})

test('a reason may be written beside a tapped option, and leaves the pick as it was', (t) => {
  const view = host()
  const card = mount(t, choice, view)
  card.pick('A')
  assert.equal(card.writing, false, 'nothing is written until asked for')
  card.writing = true
  assert.equal(card.picked, 'A', 'the pick stands')
  assert.equal(card.note, 'agentStream.mastery.pickedHint', 'the reason beside it is theirs to write or leave')
  card.text = '  because it spans and is independent  '
  assert.deepEqual(plain(card.answer), {
    text: 'because it spans and is independent', choiceLabel: 'A', pathId: 'path-1',
    shown: 'A. A linearly independent spanning set\n\nbecause it spans and is independent',
  })
  assert.equal(card.optionState(optionA), 'picked')
  card.submit()
  assert.deepEqual(plain(view.calls), [['submit', 'q-1', {
    text: 'because it spans and is independent', choiceLabel: 'A', pathId: 'path-1',
    shown: 'A. A linearly independent spanning set\n\nbecause it spans and is independent',
  }]])
})

test('a question without options is answered in writing', (t) => {
  const view = host()
  const card = mount(t, free, view)
  assert.equal(card.writing, true)
  assert.equal(card.note, 'agentStream.mastery.writeHint')
  card.text = 'It is what makes the representation unique.'
  card.submit()
  assert.deepEqual(plain(view.calls), [['submit', 'q-2', { text: 'It is what makes the representation unique.' }]])
})

// What a real tutor posed: the objective was named "what is judged: by what
// rule", and the rule was the answer ("…only when both steps succeed COMMIT,
// otherwise ROLLBACK"). Until the gate has ruled, the card names the objective
// by what is judged alone; the ruling names it in full.
test('an objective is named by what is judged until the gate has ruled', (t) => {
  const ruled = question({
    question_id: 'q-1', prompt: 'p', question_type: 'choice', objective: { name: '转账两步中任一步失败时的处置判断：只有两步都成功才 COMMIT，否则 ROLLBACK 回到转账前' },
    options: [{ label: 'A', body: 'COMMIT' }, { label: 'B', body: 'ROLLBACK' }],
  })
  const open = mount(t, ruled, host())
  assert.equal(open.meta[0], '转账两步中任一步失败时的处置判断')
  assert.ok(!open.meta.join(' ').includes('否则 ROLLBACK'), 'the rule the question asks for is not on the card')

  const judged = mount(t, ruled, host([graded({ learner_answer: 'B', correct_label: 'B', is_correct: true })]))
  assert.equal(judged.meta[0], '转账两步中任一步失败时的处置判断：只有两步都成功才 COMMIT，否则 ROLLBACK 回到转账前')

  // A name that is not split is shown as it is; one split at its very end by
  // what stands before the split.
  const whole = mount(t, question({ question_id: 'q-4', prompt: 'p', objective: { name: 'Basis' }, options: [] }))
  assert.equal(whole.meta[0], 'Basis')
  const trailing = mount(t, question({ question_id: 'q-5', prompt: 'p', objective: { name: 'Basis:' }, options: [] }))
  assert.equal(trailing.meta[0], 'Basis')
})

test('a picked option says the answer is ready, the reason beside it optional', (t) => {
  const card = mount(t, choice, host())
  assert.equal(card.note, 'agentStream.mastery.pickHint')
  card.pick('B')
  assert.equal(card.writing, false)
  assert.equal(card.note, 'agentStream.mastery.pickedHint')
  card.writing = true
  assert.equal(card.note, 'agentStream.mastery.pickedHint', 'with the reason open it is no more required')
  assert.equal(card.answer.choiceLabel, 'B')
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
  assert.deepEqual(plain(view.calls), [['submit', 'q-1', {
    text: '', choiceLabel: 'A', shown: 'A. A linearly independent spanning set', pathId: 'path-1',
  }]])
})

// The engine reading the words as no pick is told to the card by its reason:
// the card asks for an option, and nothing says the answer was wrong.
test('words the engine could not read as a pick ask for one to be confirmed', (t) => {
  const view = host([rejected('choice_confirmation_required')])
  const card = mount(t, choice, view)
  assert.equal(card.settled, false, 'no verdict was given: the card stays answerable')
  assert.equal(card.writing, true, 'and the learner is back at their words')
  assert.equal(card.note, 'agentStream.mastery.rejectedReason.choice_confirmation_required')
  assert.equal(card.confirming, true)
  card.text = 'A is left with 600, B with 150.'
  card.pick('B')
  assert.equal(card.note, 'agentStream.mastery.pickedHint', 'a confirmed option is an answer again')
  card.submit()
  assert.equal(view.calls[0][0], 'submit')
  assert.equal((view.calls[0][2] as masteryCards.MasteryCardSubmission).choiceLabel, 'B')
})

test('each reason the engine gives is said in its own words', (t) => {
  for (const [reason, key] of [
    ['invalid_choice', 'rejectedReason.invalid_choice'],
    ['save_failed', 'rejectedReason.save_failed'],
    ['grade_unavailable', 'rejectedReason.grade_unavailable'],
  ] as const) {
    const card = mount(t, choice, host([rejected(reason)]))
    assert.equal(card.settled, false, reason)
    assert.equal(card.note, `agentStream.mastery.${key}`)
  }
  // A reason this card does not know is still a rejection.
  const unknown = mount(t, choice, host([rejected('something_new')]))
  assert.equal(unknown.note, 'agentStream.mastery.rejected')
  assert.equal(unknown.rejection.reason, '')
})

test('a card completed elsewhere is closed, not reopened', (t) => {
  const view = host([rejected('stale_card')])
  const card = mount(t, choice, view)
  assert.equal(card.stale, true)
  assert.equal(card.settled, true)
  assert.equal(card.locked, true)
  assert.equal(card.rule, 'set-aside')
  assert.equal(card.writing, false, 'nothing is asked of the learner')
  card.pick('A')
  card.submit()
  assert.deepEqual(view.calls, [])
})

// A card answered again after the engine had ruled on it: nothing was graded
// a second time, the earlier result is the one shown, and the card says so —
// and offers a way on, a question of its own.
test('a card answered again after the ruling shows the earlier result, and says nothing was graded again', (t) => {
  const view = host([graded({ is_correct: true, learner_answer: 'A', correct_label: 'A' }, 'q-1', { replayed: true })])
  const card = mount(t, choice, view)
  assert.equal(card.replayed, true)
  assert.equal(card.settled, true)
  assert.equal(card.locked, true)
  assert.equal(card.grade?.result.isCorrect, true, 'the earlier result is the one that stands')
  card.pick('B')
  card.submit()
  card.skip()
  assert.deepEqual(view.calls, [], 'a card already answered sends nothing of its own')

  card.reissue()
  assert.deepEqual(plain(view.calls), [['say', 'agentStream.mastery.reissueMessage']])
  // A ruling that was not a repeat says nothing of being one.
  const once = mount(t, choice, host([graded({ is_correct: true, learner_answer: 'A', correct_label: 'A' })]))
  assert.equal(once.replayed, false)
  // A card the conversation has left offers the same way on.
  const stale = host([rejected('stale_card')])
  const left = mount(t, choice, stale)
  assert.equal(left.stale, true)
  left.reissue()
  assert.deepEqual(plain(stale.calls), [['say', 'agentStream.mastery.reissueMessage']])
  // While a turn runs nothing is asked for.
  const busy = host([rejected('stale_card')])
  busy.busy.value = true
  mount(t, choice, busy).reissue()
  assert.deepEqual(busy.calls, [])
})

// A right answer that did not show independent understanding: the verdict
// stands on the card, the card names what was not shown and what clears it,
// and its rule is neither the green of a cleared gate nor the red of a miss.
test('a right answer that showed no independent understanding says what clears the objective', (t) => {
  const card = mount(t, choice, host([graded({
    is_correct: true, learner_answer: 'A', correct_label: 'A',
    reasoning: 'contradicted', reasoning_feedback: 'A rollback never undoes a committed debit.',
    verification_required: true, verification_reason: 'contradicted_reasoning',
  })]))
  assert.equal(card.settled, true)
  assert.equal(card.rule, 'verify')
  assert.equal(card.verification, 'contradicted_reasoning')
  assert.equal(card.reasonNeedsFix, true)
  assert.equal(card.grade?.result.isCorrect, true, 'the option’s score stands')

  const guided = mount(t, choice, host([graded({
    is_correct: true, learner_answer: 'A', correct_label: 'A',
    verification_required: true, verification_reason: 'guided_question',
  })]))
  assert.equal(guided.rule, 'verify')
  assert.equal(guided.verification, 'guided_question')
  assert.equal(guided.reasonNeedsFix, false, 'nothing in their words is at fault')

  // A right answer with nothing against it, or a wrong one, is as it was.
  const plain = mount(t, choice, host([graded({ is_correct: true, learner_answer: 'A', correct_label: 'A' })]))
  assert.equal(plain.rule, 'correct')
  assert.equal(plain.verification, '')
  assert.equal(plain.reasonNeedsFix, false)
})

test('a ruling that is not final hands the card back with the attempt on it', (t) => {
  const view = host([graded({ final: false, needs_clarification: true })])
  const card = mount(t, choice, view)
  assert.equal(card.settled, false)
  assert.equal(card.locked, false)
  assert.equal(card.grade.result.final, false, 'the ruling is still shown')
  assert.equal(card.picked, 'B')
  assert.equal(card.answer.choiceLabel, 'B')
  const words = 'Because it removes redundancy'
  const written = mount(t, free, host([graded({ final: false, learner_answer: words }, 'q-2')]))
  assert.equal(written.writing, true)
  assert.deepEqual(plain(written.answer), { text: words })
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
