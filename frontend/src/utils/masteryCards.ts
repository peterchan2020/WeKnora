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
  /** The route the question was posed on, where the server said so. It goes
   * back with the answer, so the card of a route the conversation has left is
   * refused rather than graded on the wrong one. */
  pathId?: string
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
  /** What the judge made of the reason the learner gave with the option they
   * confirmed: 'sound', 'contradicted' or 'unclear'; absent when no reason
   * was read. reasoningFeedback says what does not hold. */
  reasoning?: 'sound' | 'contradicted' | 'unclear'
  reasoningFeedback?: string
  /** A right answer that did not show independent understanding: the score
   * stands and the objective is not mastered until an independent right
   * answer clears it. verificationReason says why. */
  verificationRequired?: boolean
  verificationReason?: MasteryVerificationReason
}

/** Why a right answer left the objective waiting to be verified. */
export type MasteryVerificationReason =
  | 'contradicted_reasoning'
  | 'guided_question'
  | 'answer_seen'

/**
 * What a route asks of the learner for one objective, where it is not mastery.
 * "understand" is cleared by one right answer and "familiar" by being taught;
 * "none" asks nothing of them. An objective to master carries no key — nor does
 * one on a route designed before objectives were classified, where all of them
 * are to master.
 */
export type MasteryRequirement = 'understand' | 'familiar' | 'none'

/** One ruling on a card: the verdict, and where the objective stands after it. */
export interface MasteryGrade {
  result: MasteryGradeResult
  knowledgePointId: string
  mastery: number
  threshold: number
  /** "quantitative" or "qualitative": which gate the mastery is read against. */
  gate: string
  mastered: boolean
  /** The engine had already ruled on this answer: the card sent it again — a
   * second tab, a double tap, a retry — and the result shown is the one it
   * already had. Nothing was graded a second time. */
  replayed?: boolean
  /** What the objective asked, where it was not mastery: a cleared objective
   * is named by what cleared it. */
  requirement?: MasteryRequirement
}

export interface MasteryCounts {
  mastered: number
  learning: number
  new: number
  total: number
  /** How many objectives the route does not require; absent when none. They
   * are in no other count: nothing is asked of the learner for them. */
  notRequired?: number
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
  /** What the objective asks, where it is not mastery. */
  requirement?: MasteryRequirement
  reason: string
  pendingPrompt: string
  /** The id of the question the route holds open, where the status says so. */
  pendingQuestionId?: string
  /** The wiki page the objective teaches, and the idea of it the objective is;
   * on a route cut from a learning graph only. */
  page?: MasteryRoutePointPage
  /** The objective this one is next for: set when the learner is sent back to
   * a prerequisite because that objective keeps missing its gate. */
  unblocks?: { id: string; name: string }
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

/**
 * Why a card's reply was not graded, as the server says. A rejection is not a
 * verdict: nothing reached the gate, the attempt count and mastery stand as
 * they were.
 */
export type MasteryRejectionReason =
  /** The question was completed before this reply came: nothing is left to answer. */
  | 'stale_card'
  /** Words on a choice that named no single option. Nothing was read as a
   * pick; the learner confirms one on the same card, their words kept. */
  | 'choice_confirmation_required'
  /** The option confirmed is not one the question offers. */
  | 'invalid_choice'
  /** The reply could not be written on the question; it may be sent again. */
  | 'save_failed'
  /** The reply was written but could not be ruled on just now; it may be sent again. */
  | 'grade_unavailable'

const REJECTION_REASONS: ReadonlySet<string> = new Set([
  'stale_card', 'choice_confirmation_required', 'invalid_choice', 'save_failed', 'grade_unavailable',
])

export interface MasteryAnswerRejection {
  questionId: string
  message: string
  /** Why the reply was not graded, "" when the server said no reason it knows. */
  reason: MasteryRejectionReason | ''
}

/**
 * What a card sends as its answer. On a choice the option the learner
 * confirmed is what is graded — never a letter inferred from their words —
 * and the words are their reason. A server that knows only `text` still reads
 * a choice off it, so `text` carries the confirmed label.
 */
export interface MasteryCardSubmission {
  /** The confirmed option's label, as the card shows it. */
  choiceLabel?: string
  /** The learner's own words: the answer where there are no options, the
   * reason beside a confirmed choice. */
  text: string
  /** The route the card was read on (see MasteryQuestion.pathId). */
  pathId?: string
  /** What the chat shows as the learner's message: their words, with the
   * option they confirmed named where there is one. */
  shown?: string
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

/** A wiki page a route was cut from, as its card names it. */
export interface MasteryRoutePage {
  slug: string
  title: string
}

/** A page as an objective's `page` carries it: the page, and the idea of it the objective is. */
export interface MasteryRoutePointPage extends MasteryRoutePage {
  idea: string
}

export interface MasteryRoutePoint {
  id: string
  name: string
  type: string
  /** What the objective asks of the learner, where it is not mastery. */
  requirement?: MasteryRequirement
  /** The wiki page the objective teaches, on a route cut from a learning graph. */
  page?: MasteryRoutePointPage
  /** The ids of the objectives this one needs first. */
  prerequisites?: string[]
}

export interface MasteryRouteModule {
  id: string
  name: string
  objective: string
  knowledgePoints: MasteryRoutePoint[]
  /** How many generations of prerequisites stand before the module's pages, on
   * a route cut from a learning graph. */
  layer?: number
  /** The milestone the module is a series of, as a model named it, on a route
   * so large it was planned by milestones, and what the learner can do once
   * that milestone is done. */
  stage?: string
  stageGoal?: string
  /** The wiki pages the module teaches, on a route cut from a learning graph. */
  pages?: MasteryRoutePage[]
}

/** One requires edge between two pages of a route: `source` needs `target` first. */
export interface MasteryRouteRelation {
  source: string
  target: string
  /** Why the page comes first, as the learner reads it; empty when unsaid. */
  rationale: string
}

/** A route as it was cut from a knowledge base's learning graph: the pages it
 * is for, the ground each page stands on, and what stands between them. */
export interface MasteryLearningRoute {
  /** The pages the learner asked to learn. */
  targets: MasteryRoutePage[]
  /** For each page on the route, how many generations of prerequisites stand before it. */
  layers: Record<string, number>
  relations: MasteryRouteRelation[]
  /** Pages the targets need first that the route had no room for, weakest first. */
  omitted: MasteryRoutePage[]
}

/** How the knowledge base's learning graph stood when the route was designed,
 * when that bears on the route. */
export type MasteryLearningGraphState = 'stale' | 'pending'

/** A route's standing to the route it goes on from: the learner asked to skip
 * what that one covers, and it stands as it is. */
export interface MasteryContinuation {
  fromPathId: string
  fromName: string
  /** How many wiki pages the routes before this one put on a route, and this
   * one leaves out. */
  coveredPages: number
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
  /** How the route was cut from a learning graph; absent for a route a model
   * designed. */
  learning?: MasteryLearningRoute
  /** "stale" when the graph was built before the wiki's pages changed, and
   * "pending" when none had been built in time, so the route was designed from
   * the wiki's outline. Absent when the graph was up to date. */
  learningGraph?: MasteryLearningGraphState
  /** The route this one goes on from, when it does: the learner asked to skip
   * what that one covers. Absent on every other route. */
  continuation?: MasteryContinuation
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
  | 'nothing_to_continue'

export interface MasteryRouteFailure {
  reason: MasteryRouteFailureReason | ''
  /** What the learner asked of a card — "start", "redesign", "cover" or
   * "continue" — or "" when the tutor designed a route on its own. */
  action: 'start' | 'redesign' | 'cover' | 'continue' | ''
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
  /** The version that replaced it; 0 while it is the newest, and on a route
   * that stands because a later one goes on from it. */
  supersededBy: number
  /** The name of the route designed to go on from this one. That route did
   * not replace it — the learner asked to skip what it covers — so it stands,
   * and folds to a line that says what follows it. */
  continuedBy?: string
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
  /** The newest status the conversation holds, whichever route it told of:
   * the tutor's own read, or the one a turn closed with. */
  latest: MasteryStatus | null
  /** Whether something that moves the route on — a question posed or ruled
   * on, a route designed or started — came after that status, so what it
   * says of the open question is no longer the latest word. */
  statusSuperseded: boolean
}

/** Every ruling the conversation holds on a mastery card, by question id. */
export interface MasteryRulings {
  grades: Map<string, MasteryGrade>
  skipped: Set<string>
  /** The questions a repair voided: whatever was ruled on them no longer counts. */
  voided: Set<string>
  rejections: Map<string, MasteryAnswerRejection>
  /** Every question the conversation posed, by id, as its card was posed. */
  questions: Map<string, MasteryQuestion>
  /** The question the learner can still answer, "" when none of the posed
   * questions is open: the newest one nothing has closed. */
  openQuestionId: string
  /** The question cards that only repeat one the learner already has open,
   * by the tool call that carried them: one question is one card, and a
   * second card for it is a second thing to answer. */
  repeatedQuestionCalls: Set<string>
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
  /** The standard the card shows after the correction: what the corrected key
   * holds to. A correction replaces the explanation written for the old key,
   * so one that says nothing of the corrected key leaves the card with none. */
  explanation: string
  /** Where the objective stands after the correction. */
  mastery: number
  mastered: boolean
}

/** What a chat view offers its mastery cards: what was ruled, and how to answer. */
export interface MasteryCardHost {
  rulings: Ref<MasteryRulings> | ComputedRef<MasteryRulings>
  /** A turn is running, or the composer is locked: no card can be answered now. */
  busy: Ref<boolean> | ComputedRef<boolean>
  /** The card the running turn answers, if any: its question and how. */
  pending: Ref<{ questionId: string; kind: 'answer' | 'skip' } | null>
  /**
   * Sends the card's answer as a turn. A choice is answered by the option the
   * learner confirmed (see MasteryCardSubmission); a bare string is the
   * learner's words, as a view with no options to confirm sends.
   */
  submit: (questionId: string, answer: MasteryCardSubmission | string) => boolean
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
  /** Designs the route that goes on from the one on its card: the learner
   * skips what it covers, and that one stands as it is. */
  continueRoute?: (pathId: string) => boolean
  /** Sends what the learner clicked on a card as their own message. */
  say?: (text: string) => boolean
  /** Puts text in the composer without sending it. */
  refill?: (text: string) => void
  /** Opens one of the composer's own ways to bind material to the chat. */
  bind?: (how: 'mention' | 'attachment' | 'image') => void
  /** Opens a wiki page of a knowledge base, where the learner can read what an
   * objective teaches. */
  openPage?: (knowledgeBaseId: string, slug: string) => void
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
  questions: new Map(), openQuestionId: '', repeatedQuestionCalls: new Set(),
}
const EMPTY_ROUTES: MasteryRoutes = {
  byCall: new Map(), cards: [], pending: null, designing: false, latest: null, statusSuperseded: false,
}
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
  'nothing_to_continue',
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

const REQUIREMENTS: ReadonlySet<string> = new Set(['understand', 'familiar', 'none'])

/** The requirement an objective states, or undefined when it says none this
 * reader knows — which is how an objective to master is said. */
function requirementOf(value: unknown): MasteryRequirement | undefined {
  return typeof value === 'string' && REQUIREMENTS.has(value) ? (value as MasteryRequirement) : undefined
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
  const pathId = text(raw.path_id).trim()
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
    ...(pathId ? { pathId } : {}),
  }
}

export function parseMasteryVerdict(value: unknown): MasteryGradeResult | null {
  const raw = asRecord(value)
  if (!raw) return null
  const questionId = text(raw.question_id).trim()
  if (!questionId) return null
  const result = text(raw.result)
  const reasoning = text(raw.reasoning).trim()
  const reasoningFeedback = text(raw.reasoning_feedback).trim()
  const verificationReason = text(raw.verification_reason).trim()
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
    ...(reasoning === 'sound' || reasoning === 'contradicted' || reasoning === 'unclear' ? { reasoning } : {}),
    ...(reasoningFeedback ? { reasoningFeedback } : {}),
    ...(raw.verification_required === true ? { verificationRequired: true } : {}),
    ...(VERIFICATION_REASONS.has(verificationReason)
      ? { verificationReason: verificationReason as MasteryVerificationReason }
      : {}),
  }
}

const VERIFICATION_REASONS: ReadonlySet<string> = new Set([
  'contradicted_reasoning', 'guided_question', 'answer_seen',
])

/** A mastery_grade payload: its verdict, and the objective it was ruled against. */
export function parseMasteryGrade(value: unknown): MasteryGrade | null {
  const raw = asRecord(value)
  if (!raw) return null
  const result = parseMasteryVerdict(raw.result)
  if (!result) return null
  const requirement = requirementOf(raw.requirement)
  return {
    result,
    knowledgePointId: text(raw.knowledge_point_id).trim(),
    mastery: count(raw.mastery),
    threshold: count(raw.threshold),
    gate: text(raw.gate),
    mastered: raw.mastered === true,
    ...(raw.replayed === true ? { replayed: true } : {}),
    ...(requirement ? { requirement } : {}),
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
  const page = parseRoutePointPage(next?.page)
  const aimed = asRecord(next?.unblocks)
  const unblocks = aimed && text(aimed.name).trim() ? { id: text(aimed.id).trim(), name: text(aimed.name).trim() } : null
  const nextRequirement = requirementOf(next?.requirement)
  const notRequired = count(counts?.not_required)
  const pendingQuestionId = text(asRecord(next?.pending_question)?.question_id).trim()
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
      ...(notRequired > 0 ? { notRequired } : {}),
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
      ...(nextRequirement ? { requirement: nextRequirement } : {}),
      reason: text(next?.reason),
      pendingPrompt: text(next?.pending_prompt),
      ...(pendingQuestionId ? { pendingQuestionId } : {}),
      ...(page ? { page } : {}),
      ...(unblocks ? { unblocks } : {}),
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
    explanation: text(raw.explanation),
    mastery: count(raw.mastery),
    mastered: raw.mastered === true,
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
  const stated = text(detail?.reason)
  return {
    questionId,
    message: text(event.error) || text(detail?.message),
    reason: REJECTION_REASONS.has(stated) ? (stated as MasteryRejectionReason) : '',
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
    action: action === 'start' || action === 'redesign' || action === 'cover' || action === 'continue'
      ? action
      : '',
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

/** A wiki page a route names. Null when there is no slug to open it by; a page
 * the server titled is named by that, and one it did not by its slug. */
function parseRoutePage(value: unknown): MasteryRoutePage | null {
  const raw = asRecord(value)
  if (!raw) return null
  const slug = text(raw.slug).trim()
  return slug ? { slug, title: text(raw.title).trim() || slug } : null
}

function parseRoutePointPage(value: unknown): MasteryRoutePointPage | null {
  const page = parseRoutePage(value)
  return page ? { ...page, idea: text(asRecord(value)?.idea).trim() } : null
}

/** A page's `learning` payload: how the route was cut from a learning graph.
 * Null when the route was not cut from one. */
function parseLearningRoute(value: unknown): MasteryLearningRoute | null {
  const raw = asRecord(value)
  if (!raw) return null
  const pages = (items: unknown[]) => items.map(parseRoutePage).filter((page): page is MasteryRoutePage => page !== null)
  const layers: Record<string, number> = {}
  for (const [slug, layer] of Object.entries(asRecord(raw.layers) ?? {})) {
    if (typeof layer === 'number' && Number.isFinite(layer)) layers[slug] = layer
  }
  return {
    targets: pages(Array.isArray(raw.targets) ? raw.targets : []),
    layers,
    relations: (Array.isArray(raw.relations) ? raw.relations : [])
      .map((relation) => {
        const item = asRecord(relation)
        const source = text(item?.source).trim()
        const target = text(item?.target).trim()
        return item && source && target ? { source, target, rationale: text(item.rationale).trim() } : null
      })
      .filter((relation): relation is MasteryRouteRelation => relation !== null),
    omitted: pages(Array.isArray(raw.omitted) ? raw.omitted : []),
  }
}

function parseRoutePoint(value: unknown): MasteryRoutePoint | null {
  const raw = asRecord(value)
  if (!raw) return null
  const name = text(raw.name).trim()
  if (!name) return null
  const page = parseRoutePointPage(raw.page)
  const requirement = requirementOf(raw.requirement)
  const prerequisites = (Array.isArray(raw.prerequisites) ? raw.prerequisites : [])
    .map((id) => text(id).trim())
    .filter(Boolean)
  return {
    id: text(raw.id).trim(),
    name,
    type: text(raw.type).trim(),
    ...(requirement ? { requirement } : {}),
    ...(page ? { page } : {}),
    ...(prerequisites.length ? { prerequisites } : {}),
  }
}

function parseRouteModule(value: unknown): MasteryRouteModule | null {
  const raw = asRecord(value)
  if (!raw) return null
  const name = text(raw.name).trim()
  if (!name) return null
  const stage = text(raw.stage).trim()
  const stageGoal = text(raw.stage_goal).trim()
  const pages = (Array.isArray(raw.pages) ? raw.pages : [])
    .map(parseRoutePage)
    .filter((page): page is MasteryRoutePage => page !== null)
  return {
    id: text(raw.id).trim(),
    name,
    objective: text(raw.objective).trim(),
    knowledgePoints: (Array.isArray(raw.knowledge_points) ? raw.knowledge_points : [])
      .map(parseRoutePoint)
      .filter((point): point is MasteryRoutePoint => point !== null),
    // A route from no graph carries no layer at all: 0 is the ground floor of one that does.
    ...(typeof raw.layer === 'number' && Number.isFinite(raw.layer) ? { layer: raw.layer } : {}),
    ...(stage ? { stage } : {}),
    ...(stageGoal ? { stageGoal } : {}),
    ...(pages.length ? { pages } : {}),
  }
}

/** A route's `continuation` payload: the route it goes on from, as the learner
 * asked to skip what that one covers. Null when it goes on from none. */
function parseContinuation(value: unknown): MasteryContinuation | null {
  const raw = asRecord(value)
  if (!raw) return null
  const fromPathId = text(raw.from_path_id).trim()
  return fromPathId
    ? { fromPathId, fromName: text(raw.from_name).trim(), coveredPages: count(raw.covered_pages) }
    : null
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
  const learning = parseLearningRoute(raw.learning)
  const graphState = text(raw.learning_graph).trim()
  const continuation = parseContinuation(raw.continuation)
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
    ...(learning ? { learning } : {}),
    ...(graphState === 'stale' || graphState === 'pending' ? { learningGraph: graphState } : {}),
    ...(continuation ? { continuation } : {}),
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
 *
 * The questions themselves are collected beside the rulings, and the one the
 * learner can still answer is named: the newest posed question that no final
 * grade, skip, repair or completed-elsewhere rejection has closed. That is
 * the card a reloaded conversation has to keep in front of the learner,
 * whichever turn posed it and whatever became of that turn's steps.
 */
export function collectMasteryRulings(
  messages: ReadonlyArray<{ agentEventStream?: unknown }>,
): MasteryRulings {
  const rulings: MasteryRulings = {
    grades: new Map(), skipped: new Set(), voided: new Set(), rejections: new Map(),
    questions: new Map(), openQuestionId: '', repeatedQuestionCalls: new Set(),
  }
  const posed: string[] = []
  // The corrections the conversation made, by question id: a grade given
  // after one shows the standard the correction brought, not the one the
  // card was posed with.
  const corrections = new Map<string, MasteryRepair>()
  for (const message of messages) {
    const events = message?.agentEventStream
    if (!Array.isArray(events)) continue
    for (const event of events as MasteryEventLike[]) {
      if (!event || typeof event !== 'object' || !MASTERY_TOOLS.has(String(event.tool_name ?? ''))) continue
      const question = readMasteryQuestion(event)
      if (question && !rulings.questions.has(question.questionId)) {
        rulings.questions.set(question.questionId, question)
        posed.push(question.questionId)
      } else if (question && !closedQuestion(rulings, question.questionId)) {
        // The learner already has this question open on an earlier card.
        rulings.repeatedQuestionCalls.add(text(event.tool_call_id).trim())
      }
      const repair = readMasteryRepair(event)
      if (repair?.action === 'void') {
        rulings.voided.add(repair.questionId)
        rulings.grades.delete(repair.questionId)
        rulings.rejections.delete(repair.questionId)
        continue
      }
      if (repair) {
        rulings.voided.delete(repair.questionId)
        corrections.set(repair.questionId, repair)
        const graded = rulings.grades.get(repair.questionId)
        if (graded) rulings.grades.set(repair.questionId, underCorrectedKey(graded, repair))
        continue
      }
      const grade = readMasteryGrade(event)
      if (grade) {
        const correction = corrections.get(grade.result.questionId)
        rulings.grades.set(grade.result.questionId, correction ? underCorrectedStandard(grade, correction) : grade)
        rulings.rejections.delete(grade.result.questionId)
        continue
      }
      const skipped = readMasterySkip(event)
      if (skipped) rulings.skipped.add(skipped)
      const rejection = readMasteryRejection(event)
      if (rejection) rulings.rejections.set(rejection.questionId, rejection)
    }
  }
  for (let index = posed.length - 1; index >= 0; index--) {
    const questionId = posed[index]
    if (!closedQuestion(rulings, questionId)) {
      rulings.openQuestionId = questionId
      break
    }
  }
  return rulings
}

/**
 * A verdict a correction re-graded. What the key decides is the re-grade's:
 * its result, its feedback, where the objective stands. The standard the
 * card shows is the corrected one, and what the old verdict said under the
 * key that was corrected — its explanation, and what it made of the
 * learner's reasoning — does not stand beside the new one.
 */
function underCorrectedKey(graded: MasteryGrade, repair: MasteryRepair): MasteryGrade {
  return {
    ...graded,
    mastery: repair.mastery,
    mastered: repair.mastered,
    result: {
      ...graded.result,
      isCorrect: repair.isCorrect,
      ...(repair.result ? { result: repair.result } : {}),
      feedback: repair.feedback || graded.result.feedback,
      explanation: repair.explanation,
      verificationRequired: undefined,
      verificationReason: undefined,
      reasoning: undefined,
      reasoningFeedback: undefined,
    },
  }
}

/**
 * A verdict given under a key that was corrected before it. The verdict is
 * its own; the standard it shows is the one the correction brought, so a
 * card posed with the explanation of the key that was corrected does not
 * keep showing it.
 */
function underCorrectedStandard(graded: MasteryGrade, repair: MasteryRepair): MasteryGrade {
  return { ...graded, result: { ...graded.result, explanation: repair.explanation } }
}

/** Whether nothing is left to answer on a posed question: it was ruled on
 * finally, skipped, voided, or completed somewhere the card was not. */
function closedQuestion(rulings: MasteryRulings, questionId: string): boolean {
  if (rulings.voided.has(questionId) || rulings.skipped.has(questionId)) return true
  const grade = rulings.grades.get(questionId)
  if (grade && grade.result.final) return true
  return rulings.rejections.get(questionId)?.reason === 'stale_card'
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
 *
 * The conversation is on one route at a time. A design usually replaces the
 * route it is on — the earlier designs fold away — but one that goes on from
 * it (see MasteryContinuation) does not: the learner asked to skip what that
 * route covers, not to change it, so it stands and is told what follows it.
 */
export function collectMasteryRoutes(
  messages: ReadonlyArray<{ agentEventStream?: unknown }>,
): MasteryRoutes {
  const byCall = new Map<string, MasteryRouteCard>()
  const cards: MasteryRouteCard[] = []
  const started = new Set<string>()
  const statuses = new Map<string, MasteryStatus>()
  let latest: MasteryStatus | null = null
  let statusSuperseded = false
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
      // A call that moved the route on makes whatever status came before it
      // no longer the latest word on what is open.
      if (event.pending !== true && event.success !== false &&
        MOVES_THE_ROUTE_ON.has(String(event.tool_name ?? ''))) {
        statusSuperseded = true
      }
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
      if (status?.status === 'active' && status.pathId) {
        statuses.set(status.pathId, status)
        latest = status
        statusSuperseded = false
      }
      if (event.tool_name === 'mastery_design_path' && event.pending === true) designing = true
    }
  }
  const newest = cards[cards.length - 1] ?? null
  // Which designs a later one replaced, and which stand because a later route
  // goes on from them. current is the design the conversation is on; a route
  // that goes on from an earlier one leaves that one standing, and whatever
  // the conversation was on instead — a design of the same route, since
  // replaced — is replaced like any other.
  const replaced = new Set<number>()
  const followed = new Map<number, number>()
  let current = -1
  cards.forEach((card, index) => {
    const from = card.route.continuation
    if (from && current >= 0) {
      let stood = current
      while (stood >= 0 && cards[stood].route.pathId !== from.fromPathId) stood--
      if (stood < 0) stood = current
      if (stood !== current) replaced.add(current)
      followed.set(stood, index)
    } else if (current >= 0) {
      replaced.add(current)
    }
    current = index
  })
  // What follows a standing route is named as its latest design names it: a
  // route that goes on from another may itself have been adjusted since.
  for (const [stood, by] of followed) {
    let latest = by
    for (let index = by + 1; index < cards.length; index++) {
      if (cards[index].route.pathId === cards[by].route.pathId) latest = index
    }
    if (!replaced.has(stood)) cards[stood].continuedBy = cards[latest].route.name
  }
  for (const [index, card] of cards.entries()) {
    card.started = started.has(card.route.pathId)
    card.status = statuses.get(card.route.pathId) ?? null
    card.supersededBy = card !== newest && replaced.has(index) ? newest?.version ?? 0 : 0
  }
  return {
    byCall,
    cards,
    pending: newest && !newest.started ? newest : null,
    designing,
    latest,
    statusSuperseded,
  }
}

/** The calls after which a status read no longer says what is open: a
 * question posed, ruled on, dropped or repaired, and a route designed or
 * started. */
const MOVES_THE_ROUTE_ON: ReadonlySet<string> = new Set([
  'mastery_quiz', 'mastery_grade', 'mastery_skip_question', 'mastery_repair_question',
  'mastery_design_path', 'mastery_confirm_path',
])

/** The routes of a host that offers none: no route was replaced or started. */
export function masteryRoutesOf(host: MasteryCardHost | undefined): MasteryRoutes {
  return host?.routes?.value ?? EMPTY_ROUTES
}

/** Where the chat's route stands, for the chat's heading. */
export type MasteryTagState = '' | 'designing' | 'draft' | 'active' | 'complete'

/**
 * The route the chat is on: the newest one that was started, since starting
 * a route moves the chat onto it — and whatever route was designed since
 * awaits a word of its own. null before any was started.
 */
export function masteryStartedRoute(routes: MasteryRoutes): MasteryRouteCard | null {
  for (let index = routes.cards.length - 1; index >= 0; index--) {
    if (routes.cards[index].started) return routes.cards[index]
  }
  return null
}

/**
 * Where the chat's route stands, for its heading. A route being designed or
 * awaiting a word comes first, wherever the chat was before. The route being
 * studied is in progress until its latest status says every objective of it
 * is mastered: the turn that finishes a route closes with that status, and
 * the heading keeps it until a later one says the route is not whole again.
 *
 * A long conversation keeps its route's card on a page of history that is
 * not loaded when the chat reopens. A status that is loaded — the tutor's
 * own read, or the one a turn closed with — says the chat is on a route all
 * the same, and where that route stands.
 */
export function masteryTagStateOf(routes: MasteryRoutes): MasteryTagState {
  if (routes.designing) return 'designing'
  if (routes.pending) return 'draft'
  const started = masteryStartedRoute(routes)
  const status = started ? started.status : routes.latest
  if (!started && status?.status !== 'active') return ''
  return status?.complete === true ? 'complete' : 'active'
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
