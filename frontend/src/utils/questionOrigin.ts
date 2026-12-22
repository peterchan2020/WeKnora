import type { SuggestedQuestion } from '@/api/agent/index'

// The knowledge source a suggested question was generated from. Sent with the
// picked question so the agent searches that source before answering; the
// backend treats it as a hint inside the turn's search targets.
export interface QuestionOrigin {
  knowledge_base_id: string
  knowledge_id?: string
}

/**
 * 精通之路答题卡的作答，随这一条消息走。选择题以学员确认的选项计分
 * （`choice_label`），`text` 同样带确认后的标签，旧服务端仍能识别；
 * 学员写的话作为 `rationale` 单独传给导师，不参与判分。
 */
export interface MasteryAnswerPayload {
  question_id: string
  text: string
  choice_label?: string
  rationale?: string
  /** 答题卡所在路线，仅用于校验，不用于切换路线。 */
  path_id?: string
}

// Options bound to one send, carried from the composer to the page that
// issues the request. Keeping them on the send itself (rather than in shared
// "pending" state) means a send that never happens, or a second pick before
// the first one goes out, cannot attach them to the wrong question.
export interface SendMessageOptions {
  questionOrigin?: QuestionOrigin
  /** 精通之路答题卡的作答，随这一条消息走。 */
  masteryAnswer?: MasteryAnswerPayload
  /** 精通之路答题卡的跳过。 */
  masterySkip?: { question_id: string }
  /** 精通之路路线卡片上的动作（开始学习、重新设计、覆盖文件）。 */
  masteryPathAction?: { action: string; path_id?: string; documents?: string[] }
  /** 本条消息固定使用的智能体（路线动作强制走导师）。 */
  agentId?: string
}

// Agent-authored starters have no knowledge source and yield undefined.
export function questionOriginFromSuggestion(
  item: Pick<SuggestedQuestion, 'knowledge_base_id' | 'knowledge_id'> | null | undefined,
): QuestionOrigin | undefined {
  const knowledgeBaseId = item?.knowledge_base_id?.trim()
  if (!item || !knowledgeBaseId) {
    return undefined
  }
  const origin: QuestionOrigin = { knowledge_base_id: knowledgeBaseId }
  const knowledgeId = item.knowledge_id?.trim()
  if (knowledgeId) {
    origin.knowledge_id = knowledgeId
  }
  return origin
}
