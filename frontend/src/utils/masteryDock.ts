/**
 * The reminder a chat keeps above its composer while a learning route awaits
 * the learner's word.
 *
 * The route's card carries its own actions. They are repeated above the
 * composer only while the card's foot has scrolled out of view, so the same
 * button is never on screen twice.
 */

export interface MasteryDockRect {
  top: number
  bottom: number
}

export interface MasteryDockState {
  visible: boolean
  pathId: string
}

export function masteryDockState(input: {
  /** The newest route, while no later word has started it; null otherwise. */
  pending: { route: { pathId: string } } | null
  /** A turn is running, or the composer is locked. */
  busy: boolean
  /** The card's foot — where its actions are — in viewport coordinates. */
  foot?: MasteryDockRect | null
  /** The scrolling message area, in the same coordinates. */
  viewport?: MasteryDockRect | null
}): MasteryDockState {
  const pathId = input.pending?.route.pathId ?? ''
  if (!pathId || input.busy) return { visible: false, pathId }
  // Nothing to measure: no card is on screen to repeat the actions of.
  if (!input.foot || !input.viewport) return { visible: false, pathId }
  const inView = input.foot.top >= input.viewport.top && input.foot.bottom <= input.viewport.bottom
  return { visible: !inView, pathId }
}
