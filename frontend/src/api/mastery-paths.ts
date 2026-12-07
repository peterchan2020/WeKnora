// API client for mastery paths: a learner's route through a knowledge base,
// built, confirmed and studied (see internal/handler/mastery_path.go).
//
// The backend scopes a path to the (user, tenant) pair the auth middleware
// set, so nothing here passes either, and a path is only ever its builder's.

import { get, post, del } from '@/utils/request'

export type MasteryPathStatus = 'draft' | 'active'

export interface MasteryObjectiveView {
  id: string
  name: string
  type: string
}

export interface MasteryModuleView {
  id: string
  name: string
  order: number
  objective: string
  knowledge_points: MasteryObjectiveView[]
}

/** A path as the learner reads it: the route with none of the progress on it. */
export interface MasteryPathView {
  id: string
  name: string
  goal: string
  description: string
  status: MasteryPathStatus
  knowledge_base_id: string
  modules: MasteryModuleView[]
  revision: number
  created_at: string
  updated_at: string
}

/** A path as designing it left the draft. */
export interface MasteryPathDesign extends MasteryPathView {
  /** Concept-page themes of the knowledge base that no module says it is built from. */
  unplaced_themes: string[]
}

/**
 * Designing a route is a model call — sometimes a repair and a fallback after
 * it — which is well past the 30s an ordinary JSON call gets. A client that
 * gave up early would leave a path it never saw behind.
 */
export const MASTERY_DRAFT_TIMEOUT_MS = 5 * 60 * 1000

const paths = '/api/v1/mastery/paths'
const path = (id: string) => `${paths}/${encodeURIComponent(id)}`

/** Builds a draft: what the knowledge base holds is read, the model designs a route, and the draft is created with it. */
export function draftMasteryPath(
  body: { knowledge_base_id: string; goal: string; name?: string },
  signal?: AbortSignal,
) {
  return post<{ success: boolean; data: MasteryPathDesign }>(`${paths}/draft`, body, {
    timeout: MASTERY_DRAFT_TIMEOUT_MS,
    signal,
  })
}

export function listMasteryPaths() {
  return get<{ success: boolean; data: MasteryPathView[] }>(paths)
}

export function getMasteryPath(id: string) {
  return get<{ success: boolean; data: MasteryPathView }>(path(id))
}

/** Makes a drafted path studiable. */
export function activateMasteryPath(id: string) {
  return post<{ success: boolean; data: MasteryPathView }>(`${path(id)}/activate`, {})
}

/** Opens a chat that studies the path: the mastery tutor and the path's knowledge base selected. */
export function startMasterySession(id: string) {
  return post<{ success: boolean; data: { id: string } }>(`${path(id)}/sessions`, {})
}

/** Detaches a chat from the path it studied. The chat stays, as an ordinary one. */
export function detachMasterySession(pathId: string, sessionId: string) {
  return del<{ success: boolean }>(`${path(pathId)}/sessions/${encodeURIComponent(sessionId)}`)
}
