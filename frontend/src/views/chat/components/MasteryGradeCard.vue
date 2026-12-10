<template>
  <div class="mastery-card mastery-grade" :class="`is-${tone}`" @click.stop>
    <div class="mastery-grade__verdict">
      <ChatTimelineIcon class="mastery-grade__icon" :name="icon" width="16" height="16" />
      <span class="mastery-grade__label">{{ verdict }}</span>
      <span v-if="showAnswers && learnerAnswer" class="mastery-grade__answer">
        {{ t('agentStream.mastery.yourAnswer', { answer: learnerAnswer }) }}
      </span>
      <span v-if="showAnswers && correctAnswer" class="mastery-grade__answer">
        {{ t('agentStream.mastery.correctAnswer', { answer: correctAnswer }) }}
      </span>
    </div>

    <div v-if="explanationHtml" class="mastery-card__text" v-html="explanationHtml"></div>
    <div v-if="feedbackHtml" class="mastery-card__text is-feedback" v-html="feedbackHtml"></div>

    <div v-if="standing" class="mastery-grade__standing">
      <span class="mastery-grade__objective">{{ objectiveName }}</span>
      <span v-if="metered" class="mastery-meter" role="progressbar" aria-valuemin="0" aria-valuemax="100"
        :aria-valuenow="percent(grade.mastery)" :aria-label="t('agentStream.mastery.mastery')">
        <span class="mastery-meter__fill" :style="{ width: `${percent(grade.mastery)}%` }"></span>
        <span class="mastery-meter__mark" :style="{ left: `${percent(grade.threshold)}%` }"></span>
      </span>
      <span v-if="metered" class="mastery-grade__numbers">
        {{ percent(grade.mastery) }}%<span class="mastery-grade__threshold"> / {{ percent(grade.threshold) }}%</span>
      </span>
      <span v-else class="mastery-grade__numbers">{{ t('agentStream.mastery.qualitativeGate') }}</span>
      <span v-if="cleared" class="mastery-grade__tag">{{ cleared }}</span>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import ChatTimelineIcon from '@/components/ChatTimelineIcon.vue'
import { type MasteryGrade, type MasteryQuestion, type MasteryRequirement } from '@/utils/masteryCards'
import { renderMasteryText } from '@/utils/masteryText'

const props = withDefaults(defineProps<{
  grade: MasteryGrade
  // The question this was ruled on, when the card that asked is not the one showing it.
  question?: MasteryQuestion
  // A question card marks the picked and the correct options itself.
  showAnswers?: boolean
}>(), { question: undefined, showAnswers: true })

const { t } = useI18n()

const percent = (value: number) => Math.round(Math.min(1, Math.max(0, value)) * 100)

// An option as the learner reads it: its letter, then the text behind it.
const optionText = (label: string) => {
  const option = props.question?.options.find((entry) => entry.label === label)
  return option?.body ? `${option.label}. ${option.body}` : option?.label || ''
}

const ungraded = computed(() => props.grade.result.result === 'ungraded')

// correct, wrong, or none when the gate issued no verdict.
const tone = computed(() => {
  if (ungraded.value || props.grade.result.isCorrect === null) return 'none'
  return props.grade.result.isCorrect ? 'correct' : 'wrong'
})

const icon = computed(() => {
  if (tone.value === 'correct') return 'check-circle'
  return tone.value === 'wrong' ? 'close-circle' : 'help-circle'
})

const verdict = computed(() => {
  if (ungraded.value) return t('agentStream.mastery.ungraded')
  if (tone.value === 'none') return t('agentStream.mastery.noVerdict')
  if (props.grade.result.result === 'partial') return t('agentStream.mastery.partial')
  return tone.value === 'correct' ? t('agentStream.mastery.correct') : t('agentStream.mastery.wrong')
})

const learnerAnswer = computed(() => {
  const result = props.grade.result
  const picked = optionText(result.learnerAnswer)
  if (picked) return picked
  return result.learnerBody && result.learnerAnswer !== result.learnerBody
    ? `${result.learnerAnswer}. ${result.learnerBody}`
    : result.learnerAnswer
})

// The answer key, released with the verdict. An ungraded attempt has none,
// and a wrong pick is not worth naming as the right answer.
const correctAnswer = computed(() => {
  if (ungraded.value || tone.value === 'correct') return ''
  const result = props.grade.result
  if (!result.correctLabel) return ''
  return optionText(result.correctLabel) || (result.correctBody ? `${result.correctLabel}. ${result.correctBody}` : '')
})

const explanationHtml = computed(() => renderMasteryText(props.grade.result.explanation))
const feedbackHtml = computed(() => {
  const feedback = props.grade.result.feedback.trim()
  return feedback && feedback !== props.grade.result.explanation.trim() ? renderMasteryText(feedback) : ''
})

// A quantitative gate is a meter; a qualitative one is a judgement no meter shows.
const metered = computed(() => props.grade.gate === 'quantitative' && props.grade.threshold > 0)
const standing = computed(() => metered.value || props.grade.gate === 'qualitative')
const objectiveName = computed(() =>
  props.question?.objectiveName || (standing.value ? t('agentStream.mastery.mastery') : ''))

// A cleared objective is named by what cleared it. Where the route asked for
// less than mastery, that is one right answer or the lesson itself.
const CLEARED_KEYS: Record<MasteryRequirement, string | undefined> = {
  understand: 'agentStream.mastery.requirements.understood',
  familiar: 'agentStream.mastery.requirements.taught',
  none: undefined,
}
const cleared = computed(() => {
  if (!props.grade.mastered) return ''
  const requirement = props.grade.requirement
  return t((requirement && CLEARED_KEYS[requirement]) || 'agentStream.mastery.mastered')
})
</script>

<style lang="less" scoped>
@import './mastery-card.less';

.mastery-grade__verdict {
  display: flex;
  flex-wrap: wrap;
  align-items: baseline;
  column-gap: 8px;
  row-gap: 2px;
}

.mastery-grade__icon {
  position: relative;
  top: 3px;
  flex-shrink: 0;
  color: var(--td-text-color-secondary);
}

.mastery-grade__label {
  font-weight: 600;
}

.is-correct .mastery-grade__icon,
.is-correct .mastery-grade__label {
  color: var(--td-success-color);
}

.is-wrong .mastery-grade__icon,
.is-wrong .mastery-grade__label {
  color: var(--td-error-color);
}

.mastery-grade__answer {
  color: var(--td-text-color-secondary);
}

.mastery-grade__text.is-feedback {
  color: var(--td-text-color-secondary);
}

.mastery-grade__standing {
  display: flex;
  align-items: center;
  gap: 10px;
  padding-top: 8px;
  border-top: 1px solid var(--td-component-stroke);
  font-size: var(--app-text-sm);
}

.mastery-grade__objective {
  flex-shrink: 0;
  max-width: 45%;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  color: var(--td-text-color-secondary);
}

.mastery-grade__numbers {
  flex-shrink: 0;
  color: var(--td-text-color-secondary);
  font-variant-numeric: tabular-nums;
}

.mastery-grade__threshold {
  color: var(--td-text-color-placeholder);
}

.mastery-grade__tag {
  flex-shrink: 0;
  margin-left: auto;
  padding: 0 6px;
  border-radius: var(--app-radius-sm, 4px);
  background: var(--td-success-color);
  color: var(--td-text-color-anti);
  font-size: var(--app-text-xs, 12px);
  line-height: 20px;
}
</style>
