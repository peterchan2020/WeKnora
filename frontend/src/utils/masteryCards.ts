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
 *
 * A learning route is this repository's own, not the port's. It is designed
 * inside the conversation and travels on `mastery_route`; what the learner did
 * on its card arrives as the engine's own results, a turn later — the route
 * started (`mastery_confirm_path`), or not (`mastery_route_failure`). A route
 * is therefore read across all messages, the way a ruling is: the card that
 * showed the first design folds away once a second one replaces it.
 */

import type { ComputedRef, InjectionKey, Ref } from 'vue'

/** Tool-metadata keys the tutor's results travel under. */
export const MASTERY_QUESTION_KEY = 'mastery_question'
export const MASTERY_GRADE_KEY = 'mastery_grade'
export const MASTERY_STATUS_KEY = 'mastery_status'
export const MASTERY_SKIP_KEY = 'mastery_skip_question'
export const MASTERY_REPAIR_KEY = 'mastery_repair_question'
export const MASTERY_REJECTED_KEY = 'mastery_answer_rejected'
export const MASTERY_ROUTE_KEY = 'mastery_route'
export const MASTERY_ROUTE_FAILURE_KEY = 'mastery_route_failure'
export const MASTERY_CONFIRM_KEY = 'mastery_confirm_path'

/** The tutor's tools: the only calls a card or a ruling can arrive on. */
export const MASTERY_TOOLS: ReadonlySet<string> = new Set([
  'mastery_design_path',
  'mastery_confirm_path',
  'mastery_status',
  'mastery_quiz',
  'mastery_grade',
  'mastery_assess',
  'mastery_skip_question',
  'mastery_defer_objective',
  'mastery_repair_question',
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

export type MasterySourceKind = 'knowledge_base' | 'knowledge' | 'attachment' | 'image'

/** One of the materials a route was designed from, as the learner bound it. */
export interface MasteryRouteSource {
  kind: MasterySourceKind
  /** Empty for an upload: there is nothing to read it by again. */
  id: string
  /** What the learner knows it by; empty when only its id was recorded. */
  label: string
  /** The material could not be read when the route was designed, so the route
   * is not built from what it holds. Said only when it is so. */
  unavailable?: true
}

/** One file a route gave no region to, by the material that holds it. */
export interface MasteryRouteGap {
  label: string
  document: string
}

/** Whether a route accounted for the files it was shown: a design's coverage. */
export interface MasteryRouteCoverage {
  /** How many files the route was shown. */
  documents: number
  /** How many of them a region says it is built from. */
  covered: number
  /** Each file left out. Empty when the route named no material at all. */
  missing: MasteryRouteGap[]
  /** False when the route named no material at all: it told nothing, and no
   * file is called missed. */
  reported: boolean
}

export interface MasteryRoutePoint {
  id: string
  name: string
  type: string
}

export interface MasteryRouteModule {
  id: string
  name: string
  objective: string
  knowledgePoints: MasteryRoutePoint[]
}

/** A learning route as its design left it: the path and its outline. */
export interface MasteryRoute {
  pathId: string
  name: string
  goal: string
  description: string
  status: 'draft' | 'active' | 'archived'
  sources: MasteryRouteSource[]
  modules: MasteryRouteModule[]
  /** Topics of the material that no module says it is built from. */
  unplacedThemes: string[]
  /** Which files the route was shown and left out. Absent when the server said
   * nothing of it. */
  coverage?: MasteryRouteCoverage
  revision: number
}

/** Why a route could not be designed or started, as its card reads it. */
export type MasteryRouteFailureReason =
  | 'sources_missing'
  | 'source_not_found'
  | 'sources_unreadable'
  | 'outline_unavailable'
  | 'no_outline_model'
  | 'stale_route'
  | 'not_found'
  | 'no_outline'
  | 'action_failed'

export interface MasteryRouteFailure {
  reason: MasteryRouteFailureReason | ''
  /** What the learner asked of a card — "start", "redesign" or "cover" — or ""
   * when the tutor designed a route on its own. */
  action: 'start' | 'redesign' | 'cover' | ''
  /** The route the learner acted on, when they acted on one. */
  pathId: string
}

/** One designed route as the conversation holds it. */
export interface MasteryRouteCard {
  /** The call that carried the route: what the card is found by. */
  callId: string
  route: MasteryRoute
  /** Which design of the conversation this is, counted from one. */
  version: number
  /** The version that replaced it; 0 while it is the newest. */
  supersededBy: number
  /** Designed again from scratch, so there is no change to speak of. */
  restart: boolean
  /** The learner started it — on its card, or by agreeing in the chat. */
  started: boolean
  /** Where the started route stands, as its latest status said. */
  status: MasteryStatus | null
}

/** The routes of a conversation, read across all of its messages. */
export interface MasteryRoutes {
  byCall: Map<string, MasteryRouteCard>
  /** The designs in the order they arrived; the last is the newest. */
  cards: MasteryRouteCard[]
  /** The newest route while it awaits the learner's confirmation. */
  pending: MasteryRouteCard | null
  /** A turn is designing a route now. */
  designing: boolean
}

/** Every ruling the conversation holds on a mastery card, by question id. */
export interface MasteryRulings {
  grades: Map<string, MasteryGrade>
  skipped: Set<string>
  /** The questions a repair voided: whatever was ruled on them no longer counts. */
  voided: Set<string>
  rejections: Map<string, MasteryAnswerRejection>
}

/** What a mastery_repair_question call did to one question. */
export interface MasteryRepair {
  questionId: string
  /** "void" takes the question off the record; "correct" re-grades it under a new key. */
  action: 'void' | 'correct'
  /** True or false under the corrected key; null when it issued no verdict. */
  isCorrect: boolean | null
  /** The engine's own word for the re-graded attempt, such as "partial". */
  result: string
  feedback: string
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
  /** The routes the conversation holds, read across all of its messages. */
  routes?: Ref<MasteryRoutes> | ComputedRef<MasteryRoutes>
  /** Starts the route on its card: a turn the engine opens by starting it. */
  start?: (pathId: string) => boolean
  /** Designs the route on its card again, from its goal and material. */
  redesign?: (pathId: string) => boolean
  /** Designs the route on its card again so that the files it left out get a
   * region: a turn the engine opens by designing, as a redesign is. */
  cover?: (pathId: string, documents: string[]) => boolean
  /** Sends what the learner clicked on a card as their own message. */
  say?: (text: string) => boolean
  /** Puts text in the composer without sending it. */
  refill?: (text: string) => void
  /** Opens one of the composer's own ways to bind material to the chat. */
  bind?: (how: 'mention' | 'attachment' | 'image') => void
}

export const masteryCardHostKey: InjectionKey<MasteryCardHost> = Symbol('masteryCardHost')

/** The slice of a chat event the readers look at. */
export interface MasteryEventLike {
  type?: unknown
  tool_name?: unknown
  tool_call_id?: unknown
  arguments?: unknown
  pending?: unknown
  success?: unknown
  error?: unknown
  tool_data?: unknown
}

const EMPTY_RULINGS: MasteryRulings = {
  grades: new Map(), skipped: new Set(), voided: new Set(), rejections: new Map(),
}
const EMPTY_ROUTES: MasteryRoutes = { byCall: new Map(), cards: [], pending: null, designing: false }
const ROUTE_FAILURE_REASONS: ReadonlySet<string> = new Set([
  'sources_missing',
  'source_not_found',
  'sources_unreadable',
  'outline_unavailable',
  'no_outline_model',
  'stale_route',
  'not_found',
  'no_outline',
  'action_failed',
])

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

/** The repair an event made to a question, or null if it made none. */
export function readMasteryRepair(event: MasteryEventLike | null | undefined): MasteryRepair | null {
  const raw = asRecord(settledCall(event, 'mastery_repair_question')?.[MASTERY_REPAIR_KEY])
  if (!raw || (raw.action !== 'void' && raw.action !== 'correct')) return null
  const questionId = text(raw.question_id).trim()
  if (!questionId) return null
  return {
    questionId,
    action: raw.action,
    isCorrect: typeof raw.is_correct === 'boolean' ? raw.is_correct : null,
    result: text(raw.result),
    feedback: text(raw.feedback),
  }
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

/** The route an event put on the learner's card, or null if it put none. */
export function readMasteryRoute(event: MasteryEventLike | null | undefined): MasteryRoute | null {
  return parseMasteryRoute(settledCall(event, 'mastery_design_path')?.[MASTERY_ROUTE_KEY])
}

/** The route an event says the learner started, or null if it says none. */
export function readMasteryRouteConfirmation(
  event: MasteryEventLike | null | undefined,
): { pathId: string; revision: number } | null {
  const payload = asRecord(settledCall(event, 'mastery_confirm_path')?.[MASTERY_CONFIRM_KEY])
  const pathId = text(payload?.path_id).trim()
  return pathId ? { pathId, revision: count(payload?.path_revision) } : null
}

/**
 * The route an event could not design or start, or null if it failed none. A
 * failed call has no card of its own making, so — like a rejected answer —
 * it is read off the failure itself, and the card says what went wrong.
 */
export function readMasteryRouteFailure(
  event: MasteryEventLike | null | undefined,
): MasteryRouteFailure | null {
  if (!event || event.type !== 'tool_call') return null
  if (event.tool_name !== 'mastery_design_path' && event.tool_name !== 'mastery_confirm_path') return null
  if (event.pending === true || event.success !== false) return null
  const reason = text(asRecord(asRecord(event.tool_data)?.[MASTERY_ROUTE_FAILURE_KEY])?.reason).trim()
  if (!reason) return null
  // What the learner asked is on the call the engine made of their click; a
  // route the tutor designed on its own was no one's request.
  const args = asRecord(event.arguments)
  const action = text(args?.action)
  return {
    reason: ROUTE_FAILURE_REASONS.has(reason) ? (reason as MasteryRouteFailureReason) : '',
    action: action === 'start' || action === 'redesign' || action === 'cover' ? action : '',
    pathId: text(args?.path_id).trim(),
  }
}

function parseRouteSource(value: unknown): MasteryRouteSource | null {
  const raw = asRecord(value)
  if (!raw) return null
  const id = text(raw.id).trim()
  const label = text(raw.label).trim()
  if (!id && !label) return null
  const kind = text(raw.kind)
  const source: MasteryRouteSource = {
    kind: kind === 'knowledge_base' || kind === 'knowledge' || kind === 'attachment' || kind === 'image'
      ? kind
      // A source that says no kind it is known by is read as a knowledge
      // base when it has an id to be read by, and as an upload otherwise.
      : (id ? 'knowledge_base' : 'attachment'),
    id,
    label,
  }
  if (raw.unavailable === true) source.unavailable = true
  return source
}

/** A `coverage` payload: what the route left out of the files it was shown.
 * Null when there is none to read. */
function parseRouteCoverage(value: unknown): MasteryRouteCoverage | null {
  const raw = asRecord(value)
  if (!raw) return null
  const missing = (Array.isArray(raw.missing) ? raw.missing : [])
    .map((gap) => {
      const item = asRecord(gap)
      const document = text(item?.document).trim()
      return item && document ? { label: text(item.label).trim(), document } : null
    })
    .filter((gap): gap is MasteryRouteGap => gap !== null)
  return { documents: count(raw.documents), covered: count(raw.covered), missing, reported: raw.reported === true }
}

function parseRoutePoint(value: unknown): MasteryRoutePoint | null {
  const raw = asRecord(value)
  if (!raw) return null
  const name = text(raw.name).trim()
  return name ? { id: text(raw.id).trim(), name, type: text(raw.type).trim() } : null
}

function parseRouteModule(value: unknown): MasteryRouteModule | null {
  const raw = asRecord(value)
  if (!raw) return null
  const name = text(raw.name).trim()
  if (!name) return null
  return {
    id: text(raw.id).trim(),
    name,
    objective: text(raw.objective).trim(),
    knowledgePoints: (Array.isArray(raw.knowledge_points) ? raw.knowledge_points : [])
      .map(parseRoutePoint)
      .filter((point): point is MasteryRoutePoint => point !== null),
  }
}

/** A `mastery_route` payload: the route a design put on the learner's card. */
export function parseMasteryRoute(value: unknown): MasteryRoute | null {
  const raw = asRecord(value)
  if (!raw) return null
  const pathId = text(raw.id).trim()
  const name = text(raw.name).trim()
  if (!pathId || !name) return null
  const status = text(raw.status)
  const coverage = parseRouteCoverage(raw.coverage)
  return {
    pathId,
    name,
    goal: text(raw.goal).trim(),
    description: text(raw.description).trim(),
    status: status === 'active' || status === 'archived' ? status : 'draft',
    sources: (Array.isArray(raw.sources) ? raw.sources : [])
      .map(parseRouteSource)
      .filter((source): source is MasteryRouteSource => source !== null),
    modules: (Array.isArray(raw.modules) ? raw.modules : [])
      .map(parseRouteModule)
      .filter((module): module is MasteryRouteModule => module !== null),
    unplacedThemes: (Array.isArray(raw.unplaced_themes) ? raw.unplaced_themes : [])
      .map((theme) => text(theme).trim())
      .filter(Boolean),
    ...(coverage ? { coverage } : {}),
    revision: count(raw.revision),
  }
}

/**
 * Every ruling in this conversation, by question id.
 *
 * Built across all messages rather than per message: the ruling lands in the
 * turn the learner's answer opened, which is never the turn that posed the
 * question, and the card that asked should show the answer either way. A
 * grade clears an earlier rejection of the same question, and a later
 * rejection is kept: the card reads the latest word on it. A repair is a
 * later word too: a voided question shows no verdict at all, and a corrected
 * one the verdict the corrected key gave.
 */
export function collectMasteryRulings(
  messages: ReadonlyArray<{ agentEventStream?: unknown }>,
): MasteryRulings {
  const rulings: MasteryRulings = {
    grades: new Map(), skipped: new Set(), voided: new Set(), rejections: new Map(),
  }
  for (const message of messages) {
    const events = message?.agentEventStream
    if (!Array.isArray(events)) continue
    for (const event of events as MasteryEventLike[]) {
      if (!event || typeof event !== 'object' || !MASTERY_TOOLS.has(String(event.tool_name ?? ''))) continue
      const repair = readMasteryRepair(event)
      if (repair?.action === 'void') {
        rulings.voided.add(repair.questionId)
        rulings.grades.delete(repair.questionId)
        rulings.rejections.delete(repair.questionId)
        continue
      }
      if (repair) {
        rulings.voided.delete(repair.questionId)
        const graded = rulings.grades.get(repair.questionId)
        if (graded) {
          rulings.grades.set(repair.questionId, {
            ...graded,
            result: {
              ...graded.result,
              isCorrect: repair.isCorrect,
              ...(repair.result ? { result: repair.result } : {}),
              feedback: repair.feedback || graded.result.feedback,
            },
          })
        }
        continue
      }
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

/**
 * The routes of a conversation, in the order they were designed.
 *
 * Read across all messages, since what became of a route arrives later than
 * the card that showed it: the learner starts it a turn or ten later, on its
 * card or by agreeing in the chat, and a route adjusted in place arrives as a
 * second design under the same path. Every design is numbered, each is told
 * which version replaced it, and the newest is the one awaiting a word.
 */
export function collectMasteryRoutes(
  messages: ReadonlyArray<{ agentEventStream?: unknown }>,
): MasteryRoutes {
  const byCall = new Map<string, MasteryRouteCard>()
  const cards: MasteryRouteCard[] = []
  const started = new Set<string>()
  const statuses = new Map<string, MasteryStatus>()
  // Whether the conversation's last message is still designing a route.
  let designing = false
  for (const message of messages) {
    // A message that came since — a question just sent, an answer with no
    // events yet — ends whatever wait the last one was in.
    designing = false
    const events = message?.agentEventStream
    if (!Array.isArray(events)) continue
    for (const event of events as MasteryEventLike[]) {
      if (!event || typeof event !== 'object') continue
      const route = readMasteryRoute(event)
      if (route) {
        const callId = text(event.tool_call_id).trim() || `route-${cards.length + 1}`
        // One call is one design, however many times its event is met.
        if (byCall.has(callId)) continue
        const card: MasteryRouteCard = {
          callId,
          route,
          version: cards.length + 1,
          supersededBy: 0,
          restart: asRecord(event.arguments)?.restart === true,
          started: false,
          status: null,
        }
        cards.push(card)
        byCall.set(callId, card)
        continue
      }
      const confirmation = readMasteryRouteConfirmation(event)
      if (confirmation) {
        started.add(confirmation.pathId)
        continue
      }
      const status = readMasteryStatus(event)
      if (status?.status === 'active' && status.pathId) statuses.set(status.pathId, status)
      if (event.tool_name === 'mastery_design_path' && event.pending === true) designing = true
    }
  }
  const newest = cards[cards.length - 1] ?? null
  for (const card of cards) {
    card.started = started.has(card.route.pathId)
    card.status = statuses.get(card.route.pathId) ?? null
    card.supersededBy = card === newest ? 0 : newest.version
  }
  return {
    byCall,
    cards,
    pending: newest && !newest.started ? newest : null,
    designing,
  }
}

/** The routes of a host that offers none: no route was replaced or started. */
export function masteryRoutesOf(host: MasteryCardHost | undefined): MasteryRoutes {
  return host?.routes?.value ?? EMPTY_ROUTES
}

/**
 * The card an event's route is drawn as. The conversation's collection knows
 * what became of it — which design it is, whether a later one replaced it,
 * whether the learner started it. A view that offers none (an embedded chat,
 * a child agent's trace) shows the route as it arrived, to be read and not
 * acted on.
 */
export function masteryRouteCardOf(
  routes: MasteryRoutes,
  event: MasteryEventLike | null | undefined,
): MasteryRouteCard | null {
  const route = readMasteryRoute(event)
  if (!route) return null
  const callId = text(event?.tool_call_id).trim()
  const known = callId ? routes.byCall.get(callId) : undefined
  if (known) return known
  return {
    callId,
    route,
    version: routes.cards.length + 1,
    supersededBy: 0,
    restart: false,
    started: route.status === 'active',
    status: null,
  }
}
