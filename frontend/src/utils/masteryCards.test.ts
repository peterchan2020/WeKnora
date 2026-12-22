import assert from 'node:assert/strict'
import test from 'node:test'
import {
  collectMasteryRulings, collectMasteryRoutes, masteryRouteCardOf, masteryRulingsOf, masteryRoutesOf,
  masteryStartedRoute, masteryTagStateOf,
  parseMasteryGrade, parseMasteryQuestion, parseMasteryRoute, parseMasteryStatus, readMasteryGrade,
  readMasteryQuestion, readMasteryRejection, readMasteryRoute, readMasteryRouteConfirmation,
  readMasteryRouteFailure, readMasteryRepair, readMasterySkip, readMasteryStatus,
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

test('the card names the route it was posed on, where the server said so', () => {
  const event = call('mastery_quiz', { display_type: 'mastery_question', mastery_question: card({ path_id: ' path-9 ' }) })
  assert.equal(readMasteryQuestion(event)?.pathId, 'path-9')
  // A card from a server that says nothing of the route carries nothing.
  assert.equal(Object.hasOwn(parseMasteryQuestion(card())!, 'pathId'), false)
})

test('a rejection says why, where the server said a reason the card knows', () => {
  const rejected = (reason: unknown) => call('mastery_grade', {
    mastery_answer_rejected: { question_id: 'q-1', reason, message: 'm' },
  }, { success: false, error: '' })
  for (const reason of ['stale_card', 'choice_confirmation_required', 'invalid_choice', 'save_failed', 'grade_unavailable']) {
    assert.equal(readMasteryRejection(rejected(reason))?.reason, reason, String(reason))
  }
  assert.equal(readMasteryRejection(rejected('something_new'))?.reason, '', 'a reason it does not know is no reason')
  assert.equal(readMasteryRejection(rejected(undefined))?.reason, '')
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
  // A ruling the engine had already made — the card sent the answer again —
  // says so: nothing was graded a second time.
  assert.equal(parseMasteryGrade(gradePayload({ replayed: true }))?.replayed, true)
  assert.equal(Object.hasOwn(parseMasteryGrade(gradePayload())!, 'replayed'), false)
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

test('a repair is the latest word on its question: voided shows no verdict, corrected shows the new one', () => {
  const graded = call('mastery_grade', { display_type: 'mastery_grade', mastery_grade: gradePayload() })
  const repair = (fields: Record<string, unknown>) => call('mastery_repair_question', {
    mastery_repair_question: {
      status: 'repaired', question_id: 'q-1', knowledge_point_id: 'path-1_m0_kp0', path_revision: 8,
      mastery: 0.5, mastered: false, next: { action: 'practice' }, ...fields,
    },
  })
  // A void takes the verdict off the record.
  const voided = collectMasteryRulings([
    { agentEventStream: [graded] },
    { agentEventStream: [repair({ action: 'void', is_correct: null })] },
  ])
  assert.deepEqual([...voided.voided], ['q-1'])
  assert.equal(voided.grades.has('q-1'), false)

  // A correction keeps the card's verdict, under the corrected key: what the
  // key decides is the re-grade's, and what was written for the old key —
  // its explanation, and what the old verdict made of the reasoning — is not
  // kept beside it. A correction that brought no explanation leaves none.
  const corrected = collectMasteryRulings([
    { agentEventStream: [graded] },
    { agentEventStream: [repair({ action: 'correct', is_correct: true, result: 'correct', feedback: 'It does hold.' })] },
  ])
  assert.equal(corrected.voided.size, 0)
  const verdict = parseMasteryGrade(gradePayload())
  if (!verdict) throw new Error('the fixture is a grade')
  assert.deepEqual(corrected.grades.get('q-1')?.result, {
    ...verdict.result, isCorrect: true, result: 'correct', feedback: 'It does hold.',
    explanation: '', verificationRequired: undefined, verificationReason: undefined,
    reasoning: undefined, reasoningFeedback: undefined,
  })
  assert.equal(corrected.grades.get('q-1')?.mastery, 0.5, 'the objective stands where the correction left it')
  assert.equal(corrected.grades.get('q-1')?.mastered, false)

  // The standard a correction brings is the one the card shows.
  const restated = collectMasteryRulings([
    { agentEventStream: [graded] },
    { agentEventStream: [repair({
      action: 'correct', is_correct: true, result: 'correct', feedback: 'It does hold.',
      explanation: 'Independence is what makes it a basis.',
    })] },
  ])
  assert.equal(restated.grades.get('q-1')?.result.explanation, 'Independence is what makes it a basis.')

  // A grade given after the key was corrected is its own verdict, and shows
  // the standard the correction brought — not the one the card was posed with.
  const gradedLater = collectMasteryRulings([
    { agentEventStream: [repair({ action: 'correct', is_correct: null })] },
    { agentEventStream: [graded] },
  ])
  assert.equal(gradedLater.grades.get('q-1')?.result.isCorrect, false, "the verdict is the grade's own")
  assert.equal(gradedLater.grades.get('q-1')?.result.explanation, '')

  // A refused repair, one that names no question, or one that repairs nothing is no repair.
  assert.equal(readMasteryRepair(repair({ question_id: ' ' })), null)
  assert.equal(readMasteryRepair(call('mastery_repair_question', null, { success: false })), null)
  assert.equal(readMasteryRepair(call('mastery_repair_question', {
    mastery_repair_question: { action: 'forget', question_id: 'q-1' },
  })), null)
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
  assert.equal(rulings.voided.size, 0)
  assert.equal(rulings.questions.size, 0)
  assert.equal(rulings.openQuestionId, '')
  assert.deepEqual(collectMasteryRulings([{ agentEventStream: 'not a list' }, {}]), {
    grades: new Map(), skipped: new Set(), voided: new Set(), rejections: new Map(),
    questions: new Map(), openQuestionId: '', repeatedQuestionCalls: new Set(),
  })
})

// One question is one card. A call that shows again a question the learner
// still has open is not a second card to answer; a question that was closed
// and put again is a new card, not a repeat.
test('a card shown again for a question still open is no second card', () => {
  const posed = (callId: string) => call('mastery_quiz', { mastery_question: card() }, { tool_call_id: callId })
  const graded = call('mastery_grade', { display_type: 'mastery_grade', mastery_grade: gradePayload() })

  const repeated = collectMasteryRulings([
    { agentEventStream: [posed('call-1')] },
    { agentEventStream: [posed('call-2')] },
  ])
  assert.deepEqual([...repeated.repeatedQuestionCalls], ['call-2'])
  assert.equal(repeated.openQuestionId, 'q-1')

  const reopened = collectMasteryRulings([
    { agentEventStream: [posed('call-1')] },
    { agentEventStream: [graded] },
    { agentEventStream: [posed('call-3')] },
  ])
  assert.equal(reopened.repeatedQuestionCalls.size, 0)
})

// The question the learner can still answer is the newest one nothing has
// closed: a final ruling, a skip, a repair or a card completed elsewhere
// closes its question; a ruling that is not final hands the card back.
test('the question still open is named, whatever closed the ones before it', () => {
  const posed = (questionId: string) => call('mastery_quiz', { mastery_question: card({ question_id: questionId }) })
  const graded = (questionId: string, final = true) => call('mastery_grade', {
    display_type: 'mastery_grade', mastery_grade: gradePayload({
      question_id: questionId, result: { ...gradePayload().result, question_id: questionId, final },
    }),
  })
  const rejected = (questionId: string, reason: string) => call('mastery_grade', {
    mastery_answer_rejected: { question_id: questionId, reason, message: 'm' },
  }, { success: false, error: 'm' })
  const open = (messages: { agentEventStream?: unknown }[]) => collectMasteryRulings(messages).openQuestionId

  // Posed and unanswered; a reply sent back for an option leaves it open.
  assert.equal(open([{ agentEventStream: [posed('q-1')] }]), 'q-1')
  assert.equal(open([{ agentEventStream: [posed('q-1'), rejected('q-1', 'choice_confirmation_required')] }]), 'q-1')
  // A ruling that is not final hands the card back; a final one closes it.
  assert.equal(open([{ agentEventStream: [posed('q-1')] }, { agentEventStream: [graded('q-1', false)] }]), 'q-1')
  assert.equal(open([{ agentEventStream: [posed('q-1')] }, { agentEventStream: [graded('q-1')] }]), '')
  // Skipped, voided, or completed somewhere the card was not.
  assert.equal(open([{ agentEventStream: [posed('q-1'), call('mastery_skip_question', {
    mastery_skip_question: { skipped: true, question_id: 'q-1' },
  })] }]), '')
  assert.equal(open([{ agentEventStream: [posed('q-1')] }, { agentEventStream: [call('mastery_repair_question', {
    mastery_repair_question: { action: 'void', question_id: 'q-1' },
  })] }]), '')
  assert.equal(open([{ agentEventStream: [posed('q-1'), rejected('q-1', 'stale_card')] }]), '')
  // The newest open question is the one named, an earlier one still open behind it.
  const two = collectMasteryRulings([
    { agentEventStream: [posed('q-1')] },
    { agentEventStream: [posed('q-2')] },
  ])
  assert.equal(two.openQuestionId, 'q-2')
  assert.deepEqual([...two.questions.keys()], ['q-1', 'q-2'])
  assert.equal(two.questions.get('q-2')?.questionId, 'q-2')
  // An older question that opens again after the newer one was closed.
  assert.equal(open([
    { agentEventStream: [posed('q-1')] },
    { agentEventStream: [posed('q-2')] },
    { agentEventStream: [graded('q-2')] },
  ]), 'q-1')
})

// A right answer that did not show independent understanding says so on its
// verdict: the reason the judge made of the learner's words, and what clears it.
test('a verdict carries what the judge made of the reason, and what clears the objective', () => {
  const verified = parseMasteryGrade(gradePayload({
    is_correct: true, mastered: false,
    result: {
      ...gradePayload().result, is_correct: true, reasoning: 'contradicted',
      reasoning_feedback: 'A rollback never undoes a committed debit.',
      verification_required: true, verification_reason: 'contradicted_reasoning',
    },
  }))
  assert.equal(verified?.result.reasoning, 'contradicted')
  assert.equal(verified?.result.reasoningFeedback, 'A rollback never undoes a committed debit.')
  assert.equal(verified?.result.verificationRequired, true)
  assert.equal(verified?.result.verificationReason, 'contradicted_reasoning')
  assert.equal(verified?.mastered, false, 'the score stands and the gate stays shut')

  // A verdict that says nothing of either carries neither.
  const plain = parseMasteryGrade(gradePayload())!
  assert.equal(Object.hasOwn(plain.result, 'reasoning'), false)
  assert.equal(Object.hasOwn(plain.result, 'verificationRequired'), false)
  // Words the card does not know are not read as a standing or a reason.
  const unknown = parseMasteryGrade(gradePayload({
    result: { ...gradePayload().result, reasoning: 'probably', verification_reason: 'something_new' },
  }))!
  assert.equal(Object.hasOwn(unknown.result, 'reasoning'), false)
  assert.equal(Object.hasOwn(unknown.result, 'verificationReason'), false)
})

// The shape is the service's own (types.MasteryPathDesign, as
// MasteryDesignResult puts it on the card).
const route = (fields: Record<string, unknown> = {}) => ({
  id: 'path-1', name: 'Linear algebra', goal: 'Diagonalise a matrix', description: 'From vectors to eigenvalues.',
  status: 'draft', knowledge_base_id: 'kb-1',
  sources: [{ kind: 'knowledge_base', id: 'kb-1', label: 'Notes' }, { kind: 'attachment', label: 'notes.pdf' }],
  modules: [{
    id: 'path-1_m0', name: 'Vectors', order: 1, objective: 'Read a vector space',
    knowledge_points: [
      { id: 'path-1_m0_kp0', name: 'Basis', type: 'memory' },
      { id: 'path-1_m0_kp1', name: 'Span', type: 'concept' },
    ],
  }],
  unplaced_themes: ['Limits'], revision: 1, created_at: '2026-12-08T09:00:00Z', updated_at: '2026-12-08T09:00:00Z',
  ...fields,
})

const designed = (callId: string, payload: unknown = route(), fields: Record<string, unknown> = {}) => call(
  'mastery_design_path', { display_type: 'mastery_route', mastery_route: payload },
  { tool_call_id: callId, arguments: { goal: 'Diagonalise a matrix' }, ...fields },
)
const confirmed = (pathId = 'path-1') => call('mastery_confirm_path', {
  mastery_confirm_path: { path_id: pathId, status: 'active', path_revision: 2 },
}, { tool_call_id: `confirm-${pathId}`, arguments: { action: 'start', path_id: pathId } })
const failed = (reason: string, args: Record<string, unknown>, toolName = 'mastery_design_path') => call(toolName, {
  mastery_route_failure: { reason }, display_type: 'mastery_route',
}, { success: false, error: 'The tutor is told why.', arguments: args })
const activeStatus = (pathId = 'path-1') => call('mastery_status', {
  display_type: 'mastery_status',
  mastery_status: {
    status: 'active', path_id: pathId, path_name: 'Linear algebra', goal: 'Diagonalise a matrix',
    next: { action: 'probe', module_name: 'Vectors', knowledge_point_name: 'Basis' },
    map: { counts: { mastered: 1, learning: 2, new: 9, total: 12 } },
  },
})

test('a route is read off the design its result carries', () => {
  assert.deepEqual(readMasteryRoute(designed('call-1')), {
    pathId: 'path-1', name: 'Linear algebra', goal: 'Diagonalise a matrix', description: 'From vectors to eigenvalues.',
    status: 'draft',
    sources: [
      { kind: 'knowledge_base', id: 'kb-1', label: 'Notes' },
      { kind: 'attachment', id: '', label: 'notes.pdf' },
    ],
    modules: [{
      id: 'path-1_m0', name: 'Vectors', objective: 'Read a vector space',
      knowledgePoints: [
        { id: 'path-1_m0_kp0', name: 'Basis', type: 'memory' },
        { id: 'path-1_m0_kp1', name: 'Span', type: 'concept' },
      ],
    }],
    unplacedThemes: ['Limits'], revision: 1,
  })
})

test('a design still running, a failed one or another tool puts no route on the card', () => {
  assert.equal(readMasteryRoute(designed('call-1', route(), { pending: true })), null)
  assert.equal(readMasteryRoute(designed('call-1', route(), { success: false })), null)
  assert.equal(readMasteryRoute(call('mastery_status', { mastery_route: route() })), null)
  assert.equal(readMasteryRoute(designed('call-1', null)), null)
  assert.equal(readMasteryRoute(null), null)
})

test('a route without its id or name is none; the rest falls back', () => {
  assert.equal(parseMasteryRoute(route({ id: ' ' })), null)
  assert.equal(parseMasteryRoute(route({ name: '' })), null)
  assert.equal(parseMasteryRoute('mastery_route'), null)
  // A source that says no kind it is known by is read by whether it has an id.
  assert.deepEqual(parseMasteryRoute(route({
    status: 'archived', revision: 'x',
    sources: [{ id: 'kb-9' }, { label: 'scan.png' }, { id: '', label: '' }, 'x'],
    modules: [{ name: 'Vectors', knowledge_points: [{ name: 'Basis' }, { name: ' ' }, 'x'] }, { name: '' }, 'x'],
    unplaced_themes: ['Limits', ' ', 4],
  })), {
    pathId: 'path-1', name: 'Linear algebra', goal: 'Diagonalise a matrix', description: 'From vectors to eigenvalues.',
    status: 'archived',
    sources: [{ kind: 'knowledge_base', id: 'kb-9', label: '' }, { kind: 'attachment', id: '', label: 'scan.png' }],
    modules: [{ id: '', name: 'Vectors', objective: '', knowledgePoints: [{ id: '', name: 'Basis', type: '' }] }],
    unplacedThemes: ['Limits'], revision: 0,
  })
  assert.equal(parseMasteryRoute(route({ status: 'retired' }))?.status, 'draft', 'a status not known is a draft: nothing is studied on it')
})

test('a route names the material that could not be read, and which files it left out', () => {
  const gap = { label: 'Notes', document: 'Lecture 2' }
  const parsed = parseMasteryRoute(route({
    sources: [
      { kind: 'attachment', label: 'scan.pdf', unavailable: true },
      { kind: 'knowledge_base', id: 'kb-1', label: 'Notes', unavailable: false },
    ],
    coverage: { documents: 3, covered: 1, reported: true, missing: [gap, { document: ' ' }, 'x'] },
  }))
  assert.deepEqual(parsed?.sources, [
    { kind: 'attachment', id: '', label: 'scan.pdf', unavailable: true },
    { kind: 'knowledge_base', id: 'kb-1', label: 'Notes' },
  ], 'said only of the material it is true of')
  assert.deepEqual(parsed?.coverage, { documents: 3, covered: 1, reported: true, missing: [gap] })
  // A route the server said nothing of carries nothing; one that named no
  // material reports nothing, and calls no file missed.
  assert.equal('coverage' in (parseMasteryRoute(route()) ?? {}), false)
  assert.equal('coverage' in (parseMasteryRoute(route({ coverage: null })) ?? {}), false)
  assert.deepEqual(parseMasteryRoute(route({ coverage: { documents: 3, reported: false } }))?.coverage,
    { documents: 3, covered: 0, reported: false, missing: [] })
})

// The shape is the service's own for a route cut from a learning graph — a
// types.MasteryPathDesign that carries `learning` — with two modules that
// stand one stage apart.
const graphRoute = (fields: Record<string, unknown> = {}) => route({
  sources: [{ kind: 'knowledge_base', id: 'kb-1', label: 'Notes' }],
  modules: [
    {
      id: 'path-1_m0', name: 'Vector spaces', order: 0, objective: 'Recognise a vector space', layer: 0,
      pages: [{ slug: 'algebra-0', title: 'Vector spaces' }],
      knowledge_points: [{
        id: 'path-1_m0_kp0', name: 'Vector space axioms', type: 'concept',
        page: { slug: 'algebra-0', title: 'Vector spaces', idea: 'Vector space axioms' },
      }],
    },
    {
      id: 'path-1_m1', name: 'Bases', order: 1, objective: 'Judge independence', layer: 1,
      pages: [{ slug: 'algebra-2', title: 'Basis' }],
      knowledge_points: [{
        id: 'path-1_m1_kp0', name: 'Linear independence', type: 'concept',
        page: { slug: 'algebra-2', title: 'Basis', idea: 'Linear independence' },
        prerequisites: ['path-1_m0_kp0'],
      }],
    },
  ],
  unplaced_themes: [],
  learning: {
    targets: [{ slug: 'algebra-4', title: 'Eigenvalues' }, { slug: ' ' }],
    layers: { 'algebra-0': 0, 'algebra-2': 1, 'algebra-4': 'x' },
    relations: [
      { source: 'algebra-2', target: 'algebra-0', rationale: 'A basis is a set of vectors in a space' },
      { source: 'algebra-2', target: '', rationale: 'a relation to nowhere' },
    ],
    omitted: [{ slug: 'algebra-3', title: 'Dimension' }],
  },
  learning_graph: 'stale',
  ...fields,
})

test('a route cut from a learning graph carries its stages, its pages and what each needs first', () => {
  const parsed = readMasteryRoute(designed('call-1', graphRoute()))
  assert.deepEqual(parsed?.learning, {
    targets: [{ slug: 'algebra-4', title: 'Eigenvalues' }],
    layers: { 'algebra-0': 0, 'algebra-2': 1 },
    relations: [{ source: 'algebra-2', target: 'algebra-0', rationale: 'A basis is a set of vectors in a space' }],
    omitted: [{ slug: 'algebra-3', title: 'Dimension' }],
  })
  assert.equal(parsed?.learningGraph, 'stale')
  assert.deepEqual(parsed?.modules.map((module) => [module.layer, module.pages]), [
    [0, [{ slug: 'algebra-0', title: 'Vector spaces' }]],
    [1, [{ slug: 'algebra-2', title: 'Basis' }]],
  ])
  assert.deepEqual(parsed?.modules[0].knowledgePoints, [{
    id: 'path-1_m0_kp0', name: 'Vector space axioms', type: 'concept',
    page: { slug: 'algebra-0', title: 'Vector spaces', idea: 'Vector space axioms' },
  }])
  assert.deepEqual(parsed?.modules[1].knowledgePoints[0].prerequisites, ['path-1_m0_kp0'])

  // A graph still being built is said as that; a state not known is not said.
  assert.equal(parseMasteryRoute(graphRoute({ learning_graph: 'pending' }))?.learningGraph, 'pending')
  assert.equal('learningGraph' in (parseMasteryRoute(graphRoute({ learning_graph: 'building' })) ?? {}), false)
  // A page is opened by its slug when the server titled it by none; a page
  // with no slug is no page, and a layer that is no number is none.
  assert.deepEqual(parseMasteryRoute(route({
    modules: [{
      name: 'M', layer: '2',
      pages: [{ title: 'No slug' }, { slug: 'a/b' }],
      knowledge_points: [{ name: 'P', page: { slug: ' ' }, prerequisites: [] }, { name: 'Q', prerequisites: 'x' }],
    }],
  }))?.modules[0], {
    id: '', name: 'M', objective: '',
    knowledgePoints: [{ id: '', name: 'P', type: '' }, { id: '', name: 'Q', type: '' }],
    pages: [{ slug: 'a/b', title: 'a/b' }],
  })
  // A route a model designed carries none of it.
  const plain = parseMasteryRoute(route())
  assert.equal('learning' in (plain ?? {}), false)
  assert.equal('layer' in (plain?.modules[0] ?? {}), false)
  assert.equal('prerequisites' in (plain?.modules[0].knowledgePoints[0] ?? {}), false)
  // A route planned by milestones names the milestone each module is a series
  // of, and what it is done by; a blank name is no milestone.
  assert.deepEqual((() => {
    const parsed = parseMasteryRoute(graphRoute({
      modules: [{ ...graphRoute().modules[0], stage: '  The toolchain  ', stage_goal: ' Can build it ' }],
    }))
    const { stage, stageGoal } = parsed?.modules[0] ?? {}
    return [stage, stageGoal]
  })(), ['The toolchain', 'Can build it'])
  const unnamed = parseMasteryRoute(route({ modules: [{ name: 'M', stage: ' ', stage_goal: ' ' }] }))?.modules[0] ?? {}
  assert.equal('stage' in unnamed, false)
  assert.equal('stageGoal' in unnamed, false)
})

test('a status says which page the next objective teaches, and when the learner steps back', () => {
  const back = parseMasteryStatus({
    status: 'active', path_id: 'path-1',
    next: {
      action: 'practice', module_name: 'Bases', knowledge_point_name: 'Linear independence',
      page: { slug: 'algebra-2', title: 'Basis', idea: 'Linear independence' },
      unblocks: { id: 'path-1_m3_kp0', name: 'Diagonalisation' },
    },
  })
  assert.deepEqual(back?.next.page, { slug: 'algebra-2', title: 'Basis', idea: 'Linear independence' })
  assert.deepEqual(back?.next.unblocks, { id: 'path-1_m3_kp0', name: 'Diagonalisation' })
  // Nothing is stepped back to, and no page, is carried as nothing.
  const plain = parseMasteryStatus({ status: 'active', next: { action: 'probe', unblocks: { id: 'x' }, page: { title: 'No slug' } } })
  assert.equal('unblocks' in (plain?.next ?? {}), false)
  assert.equal('page' in (plain?.next ?? {}), false)
})

test('what an objective asks is read where it is not mastery, and nothing is said of one to master', () => {
  const classified = parseMasteryRoute(route({
    modules: [{
      id: 'path-1_m0', name: 'Vectors', order: 1, objective: 'Read a vector space',
      knowledge_points: [
        { id: 'path-1_m0_kp0', name: 'Basis', type: 'memory' },
        { id: 'path-1_m0_kp1', name: 'Norms', type: 'concept', requirement: 'understand' },
        { id: 'path-1_m0_kp2', name: 'How the book is organised', type: 'memory', requirement: 'familiar' },
        { id: 'path-1_m0_kp3', name: 'Acknowledgements', type: 'memory', requirement: 'none' },
        { id: 'path-1_m0_kp4', name: 'Limits', type: 'memory', requirement: 'whenever' },
      ],
    }],
  }))
  assert.deepEqual(classified?.modules[0].knowledgePoints.map((point) => point.requirement ?? 'master'),
    ['master', 'understand', 'familiar', 'none', 'master'],
    'an objective to master carries no key, and one that says nothing known is read as one')
  assert.equal('requirement' in (classified?.modules[0].knowledgePoints[0] ?? {}), false)

  const status = parseMasteryStatus({
    status: 'active', path_id: 'path-1',
    next: { action: 'teach', module_name: 'Overview', knowledge_point_name: 'How the book is organised', requirement: 'familiar' },
    map: { counts: { mastered: 3, learning: 1, new: 4, total: 8, not_required: 2 } },
  })
  assert.equal(status?.next.requirement, 'familiar')
  assert.equal(status?.counts.notRequired, 2)
  // A route that requires all of its objectives says nothing of the rest.
  const all = parseMasteryStatus({ status: 'active', next: { action: 'probe' }, map: { counts: { mastered: 1, total: 4 } } })
  assert.equal('requirement' in (all?.next ?? {}), false)
  assert.equal('notRequired' in (all?.counts ?? {}), false)

  const cleared = parseMasteryGrade(gradePayload({ mastery: 1, threshold: 0.5, mastered: true, requirement: 'understand' }))
  assert.equal(cleared?.requirement, 'understand')
  assert.equal('requirement' in (parseMasteryGrade(gradePayload()) ?? {}), false)
})

test('a cover the engine could not do is read off the call, as the learner\'s request', () => {
  assert.deepEqual(
    readMasteryRouteFailure(failed('action_failed', { action: 'cover', must_cover: ['Lecture 2'], path_id: 'path-1' })),
    { reason: 'action_failed', action: 'cover', pathId: 'path-1' })
})

test('a route that could not be designed or started is read off the failed call itself', () => {
  assert.deepEqual(
    readMasteryRouteFailure(failed('sources_missing', { goal: 'Diagonalise a matrix' })),
    { reason: 'sources_missing', action: '', pathId: '' },
    'a first design was no card\'s request')
  assert.deepEqual(
    readMasteryRouteFailure(failed('outline_unavailable', { action: 'redesign', restart: true, path_id: 'path-1' })),
    { reason: 'outline_unavailable', action: 'redesign', pathId: 'path-1' })
  assert.deepEqual(
    readMasteryRouteFailure(failed('not_found', { action: 'start', path_id: 'path-1' }, 'mastery_confirm_path')),
    { reason: 'not_found', action: 'start', pathId: 'path-1' })
  assert.deepEqual(readMasteryRouteFailure(failed('something new', {})), { reason: '', action: '', pathId: '' })
  // A call that failed for a reason the card does not know is no route failure.
  assert.equal(readMasteryRouteFailure(call('mastery_design_path', {}, { success: false })), null)
  assert.equal(readMasteryRouteFailure(failed('sources_missing', {}, 'mastery_quiz')), null)
  assert.equal(readMasteryRouteFailure(call('mastery_design_path', {
    mastery_route_failure: { reason: 'sources_missing' },
  }, { arguments: { action: 'start' } })), null, 'a call that did not fail')
  assert.equal(readMasteryRouteFailure(null), null)
})

test('the route the learner started is read off the confirm result', () => {
  assert.deepEqual(readMasteryRouteConfirmation(confirmed()), { pathId: 'path-1', revision: 2 })
  assert.equal(readMasteryRouteConfirmation(confirmed(' ')), null)
  assert.equal(readMasteryRouteConfirmation(call('mastery_confirm_path', {
    mastery_confirm_path: { path_id: 'path-1' },
  }, { success: false })), null, 'a route that did not start was not started')
  assert.equal(readMasteryRouteConfirmation(call('mastery_status', { mastery_confirm_path: { path_id: 'path-1' } })), null)
})

test('routes are collected across the conversation: numbered, replaced and started', () => {
  const messages = [
    // The learner's goal, designed; adjusted in place before a word was said.
    { role: 'assistant', agentEventStream: [designed('call-1')] },
    { role: 'assistant', agentEventStream: [designed('call-2', route({ revision: 2 }), { arguments: { instructions: 'Fewer modules' } })] },
    { role: 'user', content: '开始学习这条路线' },
    // Started on the card, then reported.
    { role: 'assistant', agentEventStream: [confirmed(), activeStatus()] },
    // Studied for a while, then designed again from the card: a new draft.
    { role: 'assistant', agentEventStream: [
      designed('call-3', route({ id: 'path-2', name: 'Linear algebra again', revision: 1 }),
        { arguments: { action: 'redesign', restart: true, path_id: 'path-1' } }),
    ] },
  ]
  const routes = collectMasteryRoutes(messages)
  assert.deepEqual(routes.cards.map((card) => [card.version, card.route.pathId, card.supersededBy, card.started, card.restart]), [
    [1, 'path-1', 3, true, false],
    [2, 'path-1', 3, true, false],
    [3, 'path-2', 0, false, true],
  ])
  assert.equal(routes.pending, routes.cards[2], 'the newest design awaits a word')
  assert.equal(routes.cards[1].status?.next.knowledgePointName, 'Basis', 'a started route is told where it stands')
  assert.equal(routes.cards[2].status, null, 'a draft has nothing to stand at')
  assert.equal(routes.byCall.get('call-3'), routes.cards[2])
  assert.equal(routes.designing, false)

  // Started in the conversation rather than on the card: the same word.
  const byWord = collectMasteryRoutes([
    { agentEventStream: [designed('call-1'), confirmed(), activeStatus()] },
  ])
  assert.equal(byWord.pending, null)
  assert.equal(byWord.cards[0].started, true)
})

// A route designed to go on from the route before it, as the service shapes it
// (types.MasteryContinuation): which route that was, and how many pages the
// routes before this one already put on a route.
const goingOn = (callId: string, from: string, fields: Record<string, unknown> = {}) => designed(callId, route({
  id: 'path-2', name: 'Linear algebra, continued', revision: 1,
  continuation: { from_path_id: from, from_name: 'Linear algebra', covered_pages: 6 }, ...fields,
}), { arguments: { action: 'continue', continue_route: true, path_id: from } })

test('a route says which route it goes on from, and how many pages were covered before it', () => {
  assert.deepEqual(readMasteryRoute(goingOn('call-2', 'path-1'))?.continuation,
    { fromPathId: 'path-1', fromName: 'Linear algebra', coveredPages: 6 })
  // A route that goes on from none carries no word of it — nor one whose word names no route.
  assert.equal('continuation' in (readMasteryRoute(designed('call-1')) ?? {}), false)
  assert.equal(readMasteryRoute(designed('call-1', route({ continuation: { covered_pages: 6 } })))?.continuation, undefined)
})

test('going on from a route with nothing after it is read off the failed call, as the learner\'s request', () => {
  assert.deepEqual(
    readMasteryRouteFailure(failed('nothing_to_continue', { action: 'continue', continue_route: true, path_id: 'path-1' })),
    { reason: 'nothing_to_continue', action: 'continue', pathId: 'path-1' })
})

test('a route gone on from stands: it is told what follows it, not that it was replaced', () => {
  // Skipped once, then again: every route stands, and names the one after it.
  const twice = collectMasteryRoutes([
    { agentEventStream: [designed('call-1')] },
    { agentEventStream: [goingOn('call-2', 'path-1')] },
    { agentEventStream: [goingOn('call-3', 'path-2', { id: 'path-3', name: 'Linear algebra, farther on' })] },
  ])
  assert.deepEqual(twice.cards.map((card) => [card.version, card.route.pathId, card.supersededBy, card.continuedBy]), [
    [1, 'path-1', 0, 'Linear algebra, continued'],
    [2, 'path-2', 0, 'Linear algebra, farther on'],
    [3, 'path-3', 0, undefined],
  ])
  assert.equal(twice.pending, twice.cards[2], 'the newest route awaits a word')

  // The route gone on to is adjusted afterwards: it is still what follows, by its latest name,
  // and the design before that is replaced as any other.
  const adjusted = collectMasteryRoutes([
    { agentEventStream: [designed('call-1')] },
    { agentEventStream: [goingOn('call-2', 'path-1')] },
    { agentEventStream: [goingOn('call-3', 'path-1', { name: 'Linear algebra, continued, shorter', revision: 2 })] },
  ])
  assert.deepEqual(adjusted.cards.map((card) => [card.supersededBy, card.continuedBy]), [
    [0, 'Linear algebra, continued, shorter'], [3, undefined], [0, undefined],
  ])

  // The route gone on from was adjusted first: the design before that is replaced as ever.
  const revised = collectMasteryRoutes([
    { agentEventStream: [designed('call-1')] },
    { agentEventStream: [designed('call-2', route({ revision: 2 }), { arguments: { instructions: 'Fewer modules' } })] },
    { agentEventStream: [goingOn('call-3', 'path-1')] },
  ])
  assert.deepEqual(revised.cards.map((card) => [card.supersededBy, card.continuedBy]), [
    [3, undefined], [0, 'Linear algebra, continued'], [0, undefined],
  ])
})

test('one call is one design, however many times its event is met', () => {
  const event = designed('call-1')
  const routes = collectMasteryRoutes([{ agentEventStream: [event] }, { agentEventStream: [event] }])
  assert.deepEqual(routes.cards.map((card) => card.version), [1])
  // A call that lost its id is still told apart from another by its order.
  const unnamed = { ...event, tool_call_id: '' }
  assert.deepEqual(
    collectMasteryRoutes([{ agentEventStream: [unnamed, { ...unnamed }] }]).cards.map((card) => card.callId),
    ['route-1', 'route-2'])
})

test('the conversation is designing a route while its last message holds a design still running', () => {
  const running = designed('call-1', route(), { pending: true })
  const interrupted = [{ agentEventStream: [running] }, {}, {}]
  assert.equal(collectMasteryRoutes([{ agentEventStream: [running] }]).designing, true)
  assert.equal(collectMasteryRoutes(interrupted).designing, false,
    'a message since with no events ends the wait')
  assert.equal(collectMasteryRoutes([
    { agentEventStream: [running] },
    { agentEventStream: [confirmed()] },
  ]).designing, false, 'a later message with no design running ends it too')
})

test('a view that offers no collection shows a route as it arrived', () => {
  const routes = masteryRoutesOf(undefined)
  assert.equal(routes.cards.length, 0)
  assert.equal(routes.pending, null)
  const card = masteryRouteCardOf(routes, designed('call-1'))
  assert.deepEqual([card?.version, card?.supersededBy, card?.started], [1, 0, false])
  const active = masteryRouteCardOf(routes, designed('call-1', route({ status: 'active' })))
  assert.equal(active?.started, true, 'a route recorded as started reads as started')
  assert.equal(masteryRouteCardOf(routes, confirmed()), null)
  const collected = collectMasteryRoutes([{ agentEventStream: [designed('call-1')] }])
  assert.equal(masteryRouteCardOf(collected, designed('call-1')), collected.cards[0])
})

test('the chat\'s heading follows the route it is on: in progress, then finished as its latest status said', () => {
  const collected = (events: unknown[]) => collectMasteryRoutes([{ agentEventStream: events }])
  // What the turn that finished the route closes with: every objective mastered.
  const wholeStatus = (pathId = 'path-1') => call('mastery_status', {
    display_type: 'mastery_status',
    mastery_status: {
      status: 'active', path_id: pathId, path_name: 'Linear algebra', goal: 'Diagonalise a matrix',
      next: { action: 'complete' },
      map: { counts: { mastered: 12, learning: 0, new: 0, total: 12 }, complete: true },
    },
  })

  // Nothing yet, then a route awaiting a word.
  assert.equal(masteryTagStateOf(collected([])), '')
  assert.equal(masteryTagStateOf(collected([designed('call-1')])), 'draft')
  assert.equal(masteryStartedRoute(collected([designed('call-1')])), null, 'no route was started')

  // Started: in progress, before any status and after one that goes on.
  const started = collected([designed('call-1'), confirmed()])
  assert.equal(masteryTagStateOf(started), 'active')
  assert.equal(masteryStartedRoute(started), started.cards[0])
  assert.equal(masteryTagStateOf(collected([designed('call-1'), confirmed(), activeStatus()])), 'active')

  // Finished — and the latest word is the one kept.
  const finished = collected([designed('call-1'), confirmed(), activeStatus(), wholeStatus()])
  assert.equal(finished.cards[0].status?.complete, true)
  assert.equal(masteryTagStateOf(finished), 'complete')
  assert.equal(masteryTagStateOf(collected([designed('call-1'), confirmed(), wholeStatus(), activeStatus()])), 'active',
    'a status that says the route is not whole puts it back in progress')

  // A route designed after one was finished awaits a word first; the chat is
  // on the newest route it started.
  const again = collected([
    designed('call-1'), confirmed(), wholeStatus(),
    designed('call-2', route({ id: 'path-2' }), { arguments: { action: 'redesign', restart: true } }),
  ])
  assert.equal(masteryTagStateOf(again), 'draft')
  assert.equal(masteryStartedRoute(again), again.cards[0], 'the newest route that was started')
  // A design still running is being designed, whatever came before.
  assert.equal(masteryTagStateOf(collected([confirmed(), designed('call-2', route(), { pending: true })])), 'designing')
  assert.equal(masteryTagStateOf(masteryRoutesOf(undefined)), '')

  // A long conversation reopens on its newest page: the route's card is on an
  // earlier one, but the status a turn closed with is loaded, and says where
  // the route stands.
  const tail = collected([wholeStatus()])
  assert.equal(tail.cards.length, 0, 'no design on this page')
  assert.equal(tail.latest?.complete, true)
  assert.equal(masteryTagStateOf(tail), 'complete')
  assert.equal(masteryTagStateOf(collected([activeStatus()])), 'active',
    'the tutor\'s own read says as well that the chat is on a route')
  // A route with nothing to practise is none being studied.
  assert.equal(masteryTagStateOf(collected([call('mastery_status', {
    mastery_status: { status: 'empty', path_id: 'path-1' },
  })])), '')
})

test('a status says what it says of the open question until something moves the route on', () => {
  const pendingStatus = call('mastery_status', {
    display_type: 'mastery_status',
    mastery_status: {
      status: 'active', path_id: 'path-1', path_name: 'Linear algebra',
      next: {
        action: 'answer_pending', knowledge_point_id: 'path-1_m0_kp0', pending_prompt: 'What is a basis?',
        pending_question: { question_id: 'q-4', prompt: 'What is a basis?' },
      },
      map: { counts: { mastered: 1, learning: 0, new: 0, total: 1 }, complete: true },
    },
  })
  const read = readMasteryStatus(pendingStatus)
  assert.equal(read?.next.action, 'answer_pending')
  assert.equal(read?.next.pendingQuestionId, 'q-4')
  // A status that says nothing of the question's id carries none.
  assert.equal(parseMasteryStatus({
    status: 'active', path_id: 'path-1', next: { action: 'answer_pending' },
  })?.next.pendingQuestionId, undefined)

  const collected = (events: unknown[]) => collectMasteryRoutes([{ agentEventStream: events }])
  // The turn that finished the route closes with its status, after the question it posed.
  assert.equal(collected([call('mastery_quiz', { mastery_question: card() }), pendingStatus]).statusSuperseded, false)
  // A question posed, ruled on or dropped after the status makes it no longer the latest word.
  assert.equal(collected([pendingStatus, call('mastery_quiz', { mastery_question: card() })]).statusSuperseded, true)
  assert.equal(collected([pendingStatus, call('mastery_grade', { mastery_grade: gradePayload() })]).statusSuperseded, true)
  assert.equal(collected([pendingStatus, call('mastery_skip_question', {
    mastery_skip_question: { skipped: true, question_id: 'q-4' },
  })]).statusSuperseded, true)
  assert.equal(collected([pendingStatus, confirmed()]).statusSuperseded, true, 'a route started is a route moved on')
  // A call that failed, or one still running, did nothing yet.
  assert.equal(collected([pendingStatus, call('mastery_grade', { mastery_grade: gradePayload() }, { success: false })]).statusSuperseded, false)
  assert.equal(collected([pendingStatus, call('mastery_quiz', { mastery_question: card() }, { pending: true })]).statusSuperseded, false)
  // A later status is the latest word again.
  assert.equal(collected([pendingStatus, call('mastery_grade', { mastery_grade: gradePayload() }), activeStatus()]).statusSuperseded, false)
  assert.equal(masteryRoutesOf(undefined).statusSuperseded, false)
})
