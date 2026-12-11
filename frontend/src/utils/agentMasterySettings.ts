import type { MasteryConfig } from '../api/agent'

/** 精通之路在对话模型之外发起的三类模型调用。 */
export type MasteryCallName = 'outline' | 'judge' | 'image'

/**
 * 未设置时后端使用的取值：温度与回复上限（token）。与后端
 * mastery_judge.go / mastery_build.go / mastery_design.go 的内置值保持一致。
 */
export const MASTERY_CALL_DEFAULTS: Record<MasteryCallName, { temperature: number; maxTokens: number }> = {
  outline: { temperature: 0.3, maxTokens: 8192 },
  judge: { temperature: 0.1, maxTokens: 8192 },
  image: { temperature: 0.2, maxTokens: 1500 },
}

/** 回复上限的取值范围，与后端 types.MasteryMinCallTokens / MasteryMaxCallTokens 一致。 */
export const MASTERY_MIN_CALL_TOKENS = 256
export const MASTERY_MAX_CALL_TOKENS = 131072

const MODEL_KEYS = ['outline_model_id', 'judge_model_id'] as const
const TEMPERATURE_KEYS = ['outline_temperature', 'judge_temperature', 'image_temperature'] as const
const MAX_TOKENS_KEYS = ['outline_max_tokens', 'judge_max_tokens', 'image_max_tokens'] as const

type MasteryKey = (typeof MODEL_KEYS)[number] | (typeof TEMPERATURE_KEYS)[number] | (typeof MAX_TOKENS_KEYS)[number]

const ALL_KEYS: readonly MasteryKey[] = [...MODEL_KEYS, ...TEMPERATURE_KEYS, ...MAX_TOKENS_KEYS]
// 设计路线与为它读图是一组，判定答案是一组。
const JUDGE_KEYS: ReadonlySet<string> = new Set(['judge_model_id', 'judge_temperature', 'judge_max_tokens'])

/** 这一节每个字段的初始形态：全部未设置，按内置值运行。 */
export function emptyMasteryConfig(): Required<MasteryConfig> {
  return {
    outline_model_id: '',
    judge_model_id: '',
    outline_temperature: null,
    outline_max_tokens: 0,
    judge_temperature: null,
    judge_max_tokens: 0,
    image_temperature: null,
    image_max_tokens: 0,
  }
}

/** 读回一份已保存的设置：缺的键补成未设置，早于这一节保存的智能体因此与从未设置过的一样显示。 */
export function normalizeMasteryConfig(saved?: MasteryConfig | null): Required<MasteryConfig> {
  const config = emptyMasteryConfig()
  for (const [key, value] of Object.entries(saved || {})) {
    if (value !== undefined && value !== null && key in config) {
      (config as Record<string, unknown>)[key] = value
    }
  }
  return config
}

/** 会向模型发起调用的精通之路工具：设计路线（含为设计读图），以及判定答案——更正答案 key 之后的那次重新判定也算。 */
const OUTLINE_TOOLS: ReadonlySet<string> = new Set(['mastery_design_path'])
const JUDGE_TOOLS: ReadonlySet<string> = new Set(['mastery_quiz', 'mastery_grade', 'mastery_assess', 'mastery_repair_question'])

/** 这一节里对某个智能体生效的两部分。 */
export interface MasterySections {
  outline: boolean
  judge: boolean
}

/** 挂载了哪些精通之路工具，决定这一节的哪部分对它生效：没挂的工具，其设置调了也没有效果。 */
export function masterySectionsOf(allowedTools: readonly string[] | null | undefined): MasterySections {
  const tools = allowedTools || []
  return {
    outline: tools.some(tool => OUTLINE_TOOLS.has(tool)),
    judge: tools.some(tool => JUDGE_TOOLS.has(tool)),
  }
}

/** 某一项是否算设置了：模型有名、温度是数、回复上限是正整数（0 表示取内置值）。 */
function isSet(key: MasteryKey, value: unknown): boolean {
  if (typeof value === 'string') return value.trim() !== ''
  if (typeof value !== 'number') return false
  return (MAX_TOKENS_KEYS as readonly string[]).includes(key)
    ? Number.isInteger(value) && value > 0
    : Number.isFinite(value)
}

/**
 * 保存时的 mastery：只留真正设置了的项——选了模型、定了温度、给了上限。
 * 没挂载的工具对应的项也一并丢掉：它们不生效，留着只会让一个模型显示“被占用”，
 * 而页面上已经没有可以解开它的那一行。
 *
 * 一项都不剩就不带这一节：后端按内置值运行，与这一节出现之前保存的智能体一样。
 */
export function masteryConfigToSave(
  config?: MasteryConfig | null,
  sections: MasterySections = { outline: true, judge: true },
): MasteryConfig | undefined {
  if (!config) return undefined
  const saved: MasteryConfig = {}
  for (const key of ALL_KEYS) {
    if (!sections[JUDGE_KEYS.has(key) ? 'judge' : 'outline']) continue
    const value = config[key]
    if (!isSet(key, value)) continue
    // Only a model id is a string here: what is saved is the id as the server knows it.
    (saved as Record<string, unknown>)[key] = typeof value === 'string' ? value.trim() : value
  }
  return Object.keys(saved).length > 0 ? saved : undefined
}
