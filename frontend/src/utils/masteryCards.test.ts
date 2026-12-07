import assert from 'node:assert/strict'
import test from 'node:test'
import {
  collectMasteryRulings, masteryRulingsOf, parseMasteryGrade, parseMasteryQuestion, parseMasteryStatus,
  readMasteryGrade, readMasteryQuestion, readMasteryRejection, readMasterySkip, readMasteryStatus,
} from './masteryCards'

// The shapes are the engine's own (internal/mastery: BuildQuestionCard,
// GradeToolPayload, StatusPayload, SkipToolPayload).
const card = (fields: Record<string, unknown> = {}) => ({
  question_id: 'q-1', prompt: 'What is a basis?', question_type: 'choice',
  objective: { id: 'path-1_m0_kp0', name: 'Basis' }, difficulty: 'medium', attempt: 2,
  options: [
    { label: 'A', body: 'A linearly independent spanning set' },
    { label: 'B', body: 'Any spanning set' },
  ],
  allow_free_text: true, ...fields,
})

const call = (toolName: string, toolData: unknown, fields: Record<string, unknown> = {}) => ({
  type: 'tool_call', tool_call_id: `call-${toolName}`, tool_name: toolName,
  pending: false, success: true, tool_data: toolData, ...fields,
})

const gradePayload = (fields: Record<string, unknown> = {}) => ({
  is_correct: false, replayed: false, path_revision: 7, knowledge_point_id: 'path-1_m0_kp0', question_id: 'q-1',
  mastery: 0.25, threshold: 0.8, gate: 'quantitative', mastered: false,
  next: { action: 'practice', knowledge_point_id: 'path-1_m0_kp0' },
  result: {
    question_id: 'q-1', is_correct: false, final: true, needs_clarification: false,
    feedback: 'Independence is the part that failed.', confidence: 0.93,
    learner_answer: 'B', learner_body: 'Any spanning set', correct_label: 'A',
    correct_body: 'A linearly independent spanning set', explanation: 'A spanning set can be dependent.',
  },
  instruction: 'Say what this attempt tells you.',
  ...fields,
})

test('a posed question is read off the card its result carries', () => {
  const event = call('mastery_quiz', {
    display_type: 'mastery_question',
    mastery_quiz: { status: 'registered', question_id: 'q-1', pending_question: { question_id: 'q-1', expected_answer: 'A' } },
    mastery_question: card(),
  })
  assert.deepEqual(readMasteryQuestion(event), {
    questionId: 'q-1', prompt: 'What is a basis?', questionType: 'choice',
    objectiveId: 'path-1_m0_kp0', objectiveName: 'Basis', difficulty: 'medium', attempt: 2,
    options: [{ label: 'A', body: 'A linearly independent spanning set' }, { label: 'B', body: 'Any spanning set' }],
    allowFreeText: true,
  })
})

test('a call still running, a failed call or another tool poses nothing', () => {
  const data = { display_type: 'mastery_question', mastery_question: card() }
  assert.equal(readMasteryQuestion(call('mastery_quiz', data, { pending: true })), null)
  assert.equal(readMasteryQuestion(call('mastery_quiz', data, { success: false })), null)
  assert.equal(readMasteryQuestion(call('mastery_grade', data)), null)
  assert.equal(readMasteryQuestion(call('mastery_quiz', null)), null)
  assert.equal(readMasteryQuestion(null), null)
})

test('a card missing what identifies it is no card; the rest falls back', () => {
  assert.equal(parseMasteryQuestion(card({ question_id: '  ' })), null)
  assert.equal(parseMasteryQuestion('mastery_question'), null)
  assert.deepEqual(parseMasteryQuestion({ question_id: 'q-2', options: [{ label: '', body: 'x' }, { body: 'y' }, 'z'] }), {
    questionId: 'q-2', prompt: '', questionType: 'short', objectiveId: '', objectiveName: '', difficulty: '',
    attempt: 1, options: [], allowFreeText: true,
  })
  assert.equal(parseMasteryQuestion(card({ allow_free_text: false, attempt: 3.9 }))?.allowFreeText, false)
  assert.equal(parseMasteryQuestion(card({ attempt: 3.9 }))?.attempt, 3)
})

test('a grade carries its verdict and where the objective stands', () => {
  assert.deepEqual(parseMasteryGrade(gradePayload()), {
    result: {
      questionId: 'q-1', isCorrect: false, learnerAnswer: 'B', learnerBody: 'Any spanning set',
      correctLabel: 'A', correctBody: 'A linearly independent spanning set', explanation: 'A spanning set can be dependent.',
      final: true, needsClarification: false, feedback: 'Independence is the part that failed.', confidence: 0.93,
    },
    knowledgePointId: 'path-1_m0_kp0', mastery: 0.25, threshold: 0.8, gate: 'quantitative', mastered: false,
  })
})

test('a gate that issued no verdict says so, and an ungraded attempt names itself', () => {
  const ungraded = parseMasteryGrade(gradePayload({
    is_correct: null,
    result: {
      question_id: 'q-1', is_correct: null, final: true, needs_clarification: true, result: 'ungraded',
      feedback: 'Could not tell which option this picks.', learner_answer: 'I think the second one',
    },
  }))
  assert.equal(ungraded?.result.isCorrect, null, 'no verdict is neither correct nor wrong')
  assert.equal(ungraded?.result.result, 'ungraded')
  assert.equal(ungraded?.result.needsClarification, true)
  assert.equal(ungraded?.result.confidence, null)
  assert.equal(parseMasteryGrade({ ...gradePayload(), result: { feedback: 'x' } }), null, 'no verdict, no grade')
})

test('rulings are collected across the whole conversation, the latest word kept', () => {
  const messages = [
    // The turn that posed the question.
    { role: 'assistant', agentEventStream: [call('mastery_quiz', { mastery_question: card() })] },
    // A reply that never reached the gate, then the learner's answer ruled on.
    { role: 'assistant', agentEventStream: [
      call('mastery_grade', { mastery_answer_rejected: { question_id: 'q-1', message: 'These answers could not be submitted.' } },
        { success: false, error: 'These answers could not be submitted. Please review or retry.' }),
      call('mastery_grade', { display_type: 'mastery_grade', mastery_grade: gradePayload({ is_correct: false }) }),
    ] },
    // A later turn grades the same card again (a replay): it replaces the earlier ruling.
    { role: 'assistant', agentEventStream: [
      call('mastery_grade', { display_type: 'mastery_grade', mastery_grade: gradePayload({
        is_correct: true, mastered: true, mastery: 1, result: { ...gradePayload().result, is_correct: true },
      }) }),
    ] },
    // Another question is declined, and a third is rejected as already completed.
    { role: 'assistant', agentEventStream: [
      call('mastery_quiz', { mastery_question: card({ question_id: 'q-2', options: [] }) }),
      call('mastery_skip_question', { mastery_skip_question: { status: 'skipped', skipped: true, question_id: 'q-2' } }),
      call('mastery_skip_question', { mastery_skip_question: { status: 'no_pending_question', skipped: false, question_id: 'q-9' } }),
      call('mastery_grade', { mastery_answer_rejected: { question_id: 'q-3', reason: 'stale_card', message: 'completed' } },
        { success: false, error: 'This question was already completed.' }),
    ] },
    { role: 'user', content: 'B' },
  ]
  const rulings = collectMasteryRulings(messages)
  assert.deepEqual([...rulings.grades.keys()], ['q-1'])
  assert.equal(rulings.grades.get('q-1')?.result.isCorrect, true)
  assert.equal(rulings.grades.get('q-1')?.mastered, true)
  assert.equal(rulings.rejections.has('q-1'), false, 'a grade clears the rejection that came before it')
  assert.deepEqual([...rulings.skipped], ['q-2'], 'only a skip that dropped something is a verdict')
  assert.deepEqual(rulings.rejections.get('q-3'), {
    questionId: 'q-3', message: 'This question was already completed.', reason: 'stale_card',
  })
})

test('each reader sees only its own event', () => {
  const rejected = call('mastery_grade', { mastery_answer_rejected: { question_id: 'q-1', message: 'm' } }, { success: false, error: '' })
  assert.deepEqual(readMasteryRejection(rejected), { questionId: 'q-1', message: 'm', reason: '' })
  assert.equal(readMasteryGrade(rejected), null, 'a rejection is not a grade')
  assert.equal(readMasteryRejection(call('mastery_grade', { mastery_grade: gradePayload() })), null)
  assert.equal(readMasterySkip(call('mastery_skip_question', { mastery_skip_question: { skipped: true, question_id: ' ' } })), null)
  assert.equal(readMasterySkip(call('mastery_skip_question', { mastery_skip_question: { skipped: true, question_id: 'q-2' } }, { success: false })), null)
})

test('a status is read with the defaults its compact form leaves out', () => {
  const status = readMasteryStatus(call('mastery_status', {
    display_type: 'mastery_status',
    mastery_status: {
      status: 'active', path_revision: 7, path_id: 'path-1', path_name: 'Linear algebra', goal: 'Diagonalise a matrix',
      sources: [{ id: 'kb-1', kind: 'knowledge_base', label: 'Notes', available: true }, { id: 'x' }],
      mode: 'study',
      next: {
        action: 'probe', module_id: 'path-1_m0', module_name: 'Vectors', knowledge_point_id: 'path-1_m0_kp0',
        knowledge_point_name: 'Basis', knowledge_point_type: 'memory', gate: 'quantitative', mastery: 0, threshold: 0.8,
        reason: 'Untouched objective.',
      },
      map: {
        name: 'Linear algebra', counts: { mastered: 1, learning: 2, new: 9, total: 12 }, due_reviews: 0, complete: false,
        modules: [{ id: 'path-1_m0', name: 'Vectors', order: 1, mastered: 1, total: 4, knowledge_points: [] }],
      },
      learning_stages: {},
    },
  }))
  assert.deepEqual(status, {
    status: 'active', pathId: 'path-1', pathName: 'Linear algebra', goal: 'Diagonalise a matrix', sourceLabel: 'Notes',
    counts: { mastered: 1, learning: 2, new: 9, total: 12 }, complete: false, dueReviews: 0,
    next: {
      action: 'probe', moduleName: 'Vectors', knowledgePointId: 'path-1_m0_kp0', knowledgePointName: 'Basis',
      knowledgePointType: 'memory', gate: 'quantitative', mastery: 0, threshold: 0.8,
      reason: 'Untouched objective.', pendingPrompt: '',
    },
  })
  const empty = parseMasteryStatus({ status: 'empty', path_id: 'path-1', next: { action: 'complete' } })
  assert.equal(empty?.status, 'empty')
  assert.equal(empty?.counts.total, 0)
  assert.equal(empty?.next.action, 'complete')
})

test('a view that offers no rulings leaves every card unanswered', () => {
  const rulings = masteryRulingsOf(undefined)
  assert.equal(rulings.grades.size, 0)
  assert.equal(rulings.skipped.size, 0)
  assert.equal(rulings.rejections.size, 0)
  assert.deepEqual(collectMasteryRulings([{ agentEventStream: 'not a list' }, {}]),
    { grades: new Map(), skipped: new Set(), rejections: new Map() })
})
