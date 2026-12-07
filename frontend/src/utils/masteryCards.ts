/*
Ported from DeepTutor (https://github.com/HKUDS/DeepTutor), commit a3bbcc70
(v1.7.5): web/lib/mastery-question.ts. The readers work on WeKnora's own
tool-call events, where a tool's payloads sit at the top of `tool_data`, and
the ruling on a learner's card arrives as a tool result the engine published
before the tutor was asked anything. Question groups and visual questions
are not read: this port does not pose them.

Copyright The DeepTutor Authors (HKUDS)

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

/**
 * Reading a mastery question — and its verdict — out of a chat's events.
 *
 * A mastery question is graded work, not a clarifying question: it names the
 * objective it is testing, it is the Nth attempt at that objective, it has a
 * difficulty, and it ends in a ruling with an explanation. So it travels on
 * its own tool-metadata key, `mastery_question`, and this module is the only
 * place that knows its shape — the generic `ask_user` card and everything
 * written against it are a different thing entirely.
 *
 * The verdict arrives separately, on the `mastery_grade` tool result — usually
 * a turn later than the question, since it is the learner's answer that opens
 * the turn it is ruled in. Indexing it by question id here is what lets the
 * card that asked show the answer, rather than leaving the learner to find it
 * in the prose below.
 */

import type { ComputedRef, InjectionKey, Ref } from 'vue'

/** Tool-metadata keys the tutor's results travel under. */
export const MASTERY_QUESTION_KEY = 'mastery_question'
export const MASTERY_GRADE_KEY = 'mastery_grade'
export const MASTERY_STATUS_KEY = 'mastery_status'
export const MASTERY_SKIP_KEY = 'mastery_skip_question'
export const MASTERY_REJECTED_KEY = 'mastery_answer_rejected'

/** The tutor's tools: the only calls a card or a ruling can arrive on. */
export const MASTERY_TOOLS: ReadonlySet<string> = new Set([
  'mastery_status',
  'mastery_quiz',
  'mastery_grade',
  'mastery_assess',
  'mastery_skip_question',
  'mastery_defer_objective',
])

export interface MasteryQuestionOption {
  label: string
  body: string
}

export interface MasteryQuestion {
  questionId: string
  prompt: string
  questionType: 'choice' | 'short' | 'open'
  objectiveId: string
  objectiveName: string
  difficulty: string
  attempt: number
  options: MasteryQuestionOption[]
  allowFreeText: boolean
}

export interface MasteryGradeResult {
  questionId: string
  /** True or false once the gate ruled; null when it issued no verdict. */
  isCorrect: boolean | null
  learnerAnswer: string
  /** The option text behind the letter the learner picked. */
  learnerBody: string
  correctLabel: string
  correctBody: string
  explanation: string
  /** The engine's own word for the attempt, such as "ungraded" or "partial". */
  result?: string
  final: boolean
  needsClarification: boolean
  feedback: string
  confidence: number | null
  independent?: boolean
}

/** One ruling on a card: the verdict, and where the objective stands after it. */
export interface MasteryGrade {
  result: MasteryGradeResult
  knowledgePointId: string
  mastery: number
  threshold: number
  /** "quantitative" or "qualitative": which gate the mastery is read against. */
  gate: string
  mastered: boolean
}

export interface MasteryCounts {
  mastered: number
  learning: number
  new: number
  total: number
}

export interface MasteryNext {
  action: string
  moduleName: string
  knowledgePointId: string
  knowledgePointName: string
  knowledgePointType: string
  gate: string
  mastery: number
  threshold: number
  reason: string
  pendingPrompt: string
}

export interface MasteryStatus {
  status: 'active' | 'empty'
  pathId: string
  pathName: string
  goal: string
  /** The knowledge base the path draws on, as the learner knows it. */
  sourceLabel: string
  counts: MasteryCounts
  complete: boolean
  dueReviews: number
  next: MasteryNext
}

export interface MasteryAnswerRejection {
  questionId: string
  message: string
  /** "stale_card" when the question was already completed; "" otherwise. */
  reason: string
}

/** Every ruling the conversation holds on a mastery card, by question id. */
export interface MasteryRulings {
  grades: Map<string, MasteryGrade>
  skipped: Set<string>
  rejections: Map<string, MasteryAnswerRejection>
}

/** What a chat view offers its mastery cards: what was ruled, and how to answer. */
export interface MasteryCardHost {
  rulings: Ref<MasteryRulings> | ComputedRef<MasteryRulings>
  /** A turn is running, or the composer is locked: no card can be answered now. */
  busy: Ref<boolean> | ComputedRef<boolean>
  /** The card the running turn answers, if any: its question and how. */
  pending: Ref<{ questionId: string; kind: 'answer' | 'skip' } | null>
  submit: (questionId: string, text: string) => boolean
  skip: (questionId: string) => boolean
}

export const masteryCardHostKey: InjectionKey<MasteryCardHost> = Symbol('masteryCardHost')

/** The slice of a chat event the readers look at. */
export interface MasteryEventLike {
  type?: unknown
  tool_name?: unknown
  pending?: unknown
  success?: unknown
  error?: unknown
  tool_data?: unknown
}

const EMPTY_RULINGS: MasteryRulings = { grades: new Map(), skipped: new Set(), rejections: new Map() }

function asRecord(value: unknown): Record<string, unknown> | null {
  return value && typeof value === 'object' && !Array.isArray(value)
    ? (value as Record<string, unknown>)
    : null
}

function text(value: unknown): string {
  return typeof value === 'string' ? value : ''
}

function count(value: unknown): number {
  return typeof value === 'number' && Number.isFinite(value) ? value : 0
}

/** A finished, successful call of `tool`, and the data it carried; null otherwise. */
function settledCall(event: MasteryEventLike | null | undefined, tool: string): Record<string, unknown> | null {
  if (!event || event.type !== 'tool_call' || event.tool_name !== tool) return null
  // A call still running has no card yet, and a failed one has no ruling.
  if (event.pending === true || event.success === false) return null
  return asRecord(event.tool_data)
}

function parseOption(value: unknown): MasteryQuestionOption | null {
  const raw = asRecord(value)
  if (!raw) return null
  const label = text(raw.label).trim()
  return label ? { label, body: text(raw.body) } : null
}

export function parseMasteryQuestion(value: unknown): MasteryQuestion | null {
  const raw = asRecord(value)
  if (!raw) return null
  const questionId = text(raw.question_id).trim()
  if (!questionId) return null
  const objective = asRecord(raw.objective)
  const attempt = Number(raw.attempt)
  const type = text(raw.question_type)
  return {
    questionId,
    prompt: text(raw.prompt),
    questionType: type === 'choice' || type === 'open' ? type : 'short',
    objectiveId: text(objective?.id).trim(),
    objectiveName: text(objective?.name).trim(),
    difficulty: text(raw.difficulty).trim(),
    attempt: Number.isFinite(attempt) && attempt > 0 ? Math.floor(attempt) : 1,
    options: (Array.isArray(raw.options) ? raw.options : [])
      .map(parseOption)
      .filter((option): option is MasteryQuestionOption => option !== null),
    allowFreeText: raw.allow_free_text !== false,
  }
}

export function parseMasteryVerdict(value: unknown): MasteryGradeResult | null {
  const raw = asRecord(value)
  if (!raw) return null
  const questionId = text(raw.question_id).trim()
  if (!questionId) return null
  const result = text(raw.result)
  return {
    questionId,
    isCorrect: typeof raw.is_correct === 'boolean' ? raw.is_correct : null,
    learnerAnswer: text(raw.learner_answer),
    learnerBody: text(raw.learner_body),
    correctLabel: text(raw.correct_label),
    correctBody: text(raw.correct_body),
    explanation: text(raw.explanation),
    ...(result ? { result } : {}),
    final: raw.final !== false,
    needsClarification: raw.needs_clarification === true,
    feedback: text(raw.feedback),
    confidence: typeof raw.confidence === 'number' ? raw.confidence : null,
    ...(typeof raw.independent === 'boolean' ? { independent: raw.independent } : {}),
  }
}

/** A mastery_grade payload: its verdict, and the objective it was ruled against. */
export function parseMasteryGrade(value: unknown): MasteryGrade | null {
  const raw = asRecord(value)
  if (!raw) return null
  const result = parseMasteryVerdict(raw.result)
  if (!result) return null
  return {
    result,
    knowledgePointId: text(raw.knowledge_point_id).trim(),
    mastery: count(raw.mastery),
    threshold: count(raw.threshold),
    gate: text(raw.gate),
    mastered: raw.mastered === true,
  }
}

export function parseMasteryStatus(value: unknown): MasteryStatus | null {
  const raw = asRecord(value)
  if (!raw) return null
  const map = asRecord(raw.map)
  const counts = asRecord(map?.counts)
  const next = asRecord(raw.next)
  const source = (Array.isArray(raw.sources) ? raw.sources : []).map(asRecord)
    .find((entry) => entry !== null && text(entry.label))
  return {
    status: raw.status === 'active' ? 'active' : 'empty',
    pathId: text(raw.path_id),
    pathName: text(raw.path_name),
    goal: text(raw.goal),
    sourceLabel: text(source?.label),
    counts: {
      mastered: count(counts?.mastered),
      learning: count(counts?.learning),
      new: count(counts?.new),
      total: count(counts?.total),
    },
    complete: map?.complete === true,
    dueReviews: count(map?.due_reviews),
    next: {
      action: text(next?.action),
      moduleName: text(next?.module_name),
      knowledgePointId: text(next?.knowledge_point_id),
      knowledgePointName: text(next?.knowledge_point_name),
      knowledgePointType: text(next?.knowledge_point_type),
      gate: text(next?.gate),
      mastery: count(next?.mastery),
      threshold: count(next?.threshold),
      reason: text(next?.reason),
      pendingPrompt: text(next?.pending_prompt),
    },
  }
}

/** The mastery question an event posed, or null if it posed none. */
export function readMasteryQuestion(event: MasteryEventLike | null | undefined): MasteryQuestion | null {
  return parseMasteryQuestion(settledCall(event, 'mastery_quiz')?.[MASTERY_QUESTION_KEY])
}

/** The ruling an event published on a question, or null if it published none. */
export function readMasteryGrade(event: MasteryEventLike | null | undefined): MasteryGrade | null {
  return parseMasteryGrade(settledCall(event, 'mastery_grade')?.[MASTERY_GRADE_KEY])
}

/** The path status an event reported, or null if it reported none. */
export function readMasteryStatus(event: MasteryEventLike | null | undefined): MasteryStatus | null {
  return parseMasteryStatus(settledCall(event, 'mastery_status')?.[MASTERY_STATUS_KEY])
}

/** The question an event dropped, or null if it dropped none. */
export function readMasterySkip(event: MasteryEventLike | null | undefined): string | null {
  const payload = settledCall(event, 'mastery_skip_question')?.[MASTERY_SKIP_KEY]
  const skipped = asRecord(payload)
  if (!skipped || skipped.skipped !== true) return null
  return text(skipped.question_id).trim() || null
}

/**
 * The reply an event rejected, or null if it rejected none. A rejection is
 * not a grade: the answer never reached the gate, so the card it came from
 * is told why and left as it was.
 */
export function readMasteryRejection(event: MasteryEventLike | null | undefined): MasteryAnswerRejection | null {
  if (!event || event.type !== 'tool_call' || event.tool_name !== 'mastery_grade') return null
  if (event.pending === true || event.success !== false) return null
  const detail = asRecord(asRecord(event.tool_data)?.[MASTERY_REJECTED_KEY])
  const questionId = text(detail?.question_id).trim()
  if (!questionId) return null
  return {
    questionId,
    message: text(event.error) || text(detail?.message),
    reason: text(detail?.reason),
  }
}

/**
 * Every ruling in this conversation, by question id.
 *
 * Built across all messages rather than per message: the ruling lands in the
 * turn the learner's answer opened, which is never the turn that posed the
 * question, and the card that asked should show the answer either way. A
 * grade clears an earlier rejection of the same question, and a later
 * rejection is kept: the card reads the latest word on it.
 */
export function collectMasteryRulings(
  messages: ReadonlyArray<{ agentEventStream?: unknown }>,
): MasteryRulings {
  const rulings: MasteryRulings = { grades: new Map(), skipped: new Set(), rejections: new Map() }
  for (const message of messages) {
    const events = message?.agentEventStream
    if (!Array.isArray(events)) continue
    for (const event of events as MasteryEventLike[]) {
      if (!event || typeof event !== 'object' || !MASTERY_TOOLS.has(String(event.tool_name ?? ''))) continue
      const grade = readMasteryGrade(event)
      if (grade) {
        rulings.grades.set(grade.result.questionId, grade)
        rulings.rejections.delete(grade.result.questionId)
        continue
      }
      const skipped = readMasterySkip(event)
      if (skipped) rulings.skipped.add(skipped)
      const rejection = readMasteryRejection(event)
      if (rejection) rulings.rejections.set(rejection.questionId, rejection)
    }
  }
  return rulings
}

/** The rulings of a host that offers none: every card reads as unanswered. */
export function masteryRulingsOf(host: MasteryCardHost | undefined): MasteryRulings {
  return host?.rulings.value ?? EMPTY_RULINGS
}
