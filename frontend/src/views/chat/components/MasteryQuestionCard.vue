<template>
  <div class="mastery-card mastery-question" :class="`is-${rule}`" @click.stop @keydown.stop>
    <div v-if="meta.length" class="mastery-card__meta">{{ meta.join(' · ') }}</div>
    <div v-if="promptHtml" class="mastery-card__text is-prompt" v-html="promptHtml"></div>

    <div v-if="question.options.length" class="mastery-question__options" role="radiogroup"
      :aria-label="t('agentStream.mastery.options')">
      <button v-for="(option, index) in question.options" :key="option.label" type="button" class="mastery-option"
        :class="`is-${optionState(option)}`" role="radio" :aria-checked="picked === option.label" :disabled="locked"
        @click="pick(option.label)">
        <span class="mastery-option__key">{{ option.label || letter(index) }}</span>
        <span class="mastery-option__body" v-html="optionHtml(option.body)"></span>
        <t-icon v-if="optionState(option) === 'correct'" class="mastery-option__mark" name="check" />
        <t-icon v-else-if="optionState(option) === 'wrong'" class="mastery-option__mark" name="close" />
      </button>
    </div>

    <t-textarea v-if="writing" v-model="text" class="mastery-question__input" :disabled="locked"
      :autosize="{ minRows: 2, maxRows: 8 }" :maxlength="maxTextLen"
      :placeholder="t('agentStream.mastery.answerPlaceholder')" />

    <button v-else-if="question.allowFreeText && !settled" type="button" class="mastery-option is-own"
      :disabled="locked" @click="ownWords = true">
      <span class="mastery-option__key is-own">+</span>
      <span class="mastery-option__body">{{ t('agentStream.mastery.ownWords') }}</span>
    </button>

    <MasteryGradeCard v-if="grade" :grade="grade" :question="question" :show-answers="false" />

    <div v-if="!settled" class="mastery-question__footer">
      <span class="mastery-question__note" :class="{ 'is-alert': rejection && !stale }" role="status">{{ note }}</span>
      <span v-if="host" class="mastery-question__actions">
        <button type="button" class="prompt-btn" :disabled="locked" @click="skip">
          {{ t('agentStream.mastery.skip') }}
        </button>
        <button type="button" class="prompt-btn is-primary" :disabled="locked || !answer" @click="submit">
          {{ t('agentStream.mastery.submit') }}
        </button>
      </span>
    </div>
    <div v-else-if="voided" class="mastery-card__meta" role="status">{{ t('agentStream.mastery.voidedNote') }}</div>
    <div v-else-if="skipped" class="mastery-card__meta" role="status">{{ t('agentStream.mastery.skippedNote') }}</div>
    <div v-else-if="stale" class="mastery-card__meta" role="status">{{ t('agentStream.mastery.staleNote') }}</div>
  </div>
</template>

<script setup lang="ts">
import { computed, inject, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import MasteryGradeCard from './MasteryGradeCard.vue'
import { type MasteryQuestion, type MasteryQuestionOption, masteryCardHostKey, masteryRulingsOf } from '@/utils/masteryCards'
import { renderMasteryText } from '@/utils/masteryText'

const props = defineProps<{ question: MasteryQuestion }>()

const { t } = useI18n()
// What the conversation has ruled on this card, and how a turn is started
// from it. A view that offers none — an embedded chat, a child agent's trace —
// shows the question and takes no answer.
const host = inject(masteryCardHostKey, undefined)

const DIFFICULTY_KEYS: Record<string, string> = {
  easy: 'agentStream.mastery.difficulty.easy',
  medium: 'agentStream.mastery.difficulty.medium',
  hard: 'agentStream.mastery.difficulty.hard',
}
const maxTextLen = 4000

const rulings = computed(() => masteryRulingsOf(host))
const busy = computed(() => host?.busy.value === true)
const grade = computed(() => rulings.value.grades.get(props.question.questionId) ?? null)
const skipped = computed(() => rulings.value.skipped.has(props.question.questionId))
// Voided by a repair: the question is closed, and nothing ruled on it counts.
const voided = computed(() => rulings.value.voided.has(props.question.questionId))
const rejection = computed(() => rulings.value.rejections.get(props.question.questionId) ?? null)
// The question was completed before this card's reply reached the engine, so
// there is nothing left on it to send.
const stale = computed(() => rejection.value?.reason === 'stale_card')
// The running turn is this card's answer on its way to the gate.
const checking = computed(() => busy.value && host?.pending.value?.questionId === props.question.questionId)
// A settled card is one the engine has closed: ruled on finally, skipped,
// voided, or completed elsewhere. A ruling that is not final hands the card back.
const settled = computed(() =>
  voided.value || skipped.value || stale.value || (grade.value !== null && grade.value.result.final))
const locked = computed(() => settled.value || busy.value || !host)
const ungraded = computed(() => grade.value?.result.result === 'ungraded')

const picked = ref('')
const text = ref('')
const ownWords = ref(false)
// A ruling that is not final hands the card back with the attempt on it.
watch(grade, (ruled) => {
  if (!ruled || ruled.result.final || !ruled.result.learnerAnswer) return
  if (props.question.options.some((option) => option.label === ruled.result.learnerAnswer)) {
    picked.value = ruled.result.learnerAnswer
    ownWords.value = false
  } else if (props.question.allowFreeText) {
    ownWords.value = true
    text.value = ruled.result.learnerAnswer
  }
}, { immediate: true })

const usesText = computed(() => ownWords.value || !props.question.options.length)
const writing = computed(() => props.question.allowFreeText && !settled.value && usesText.value)
// A choice is sent as its letter, which is what the stored key is written
// against; anything else is the learner's own words.
const answer = computed(() => (usesText.value ? text.value.trim() : picked.value))

const pick = (label: string) => {
  if (locked.value) return
  ownWords.value = false
  picked.value = label
}

const submit = () => {
  if (locked.value || !answer.value || !host) return
  host.submit(props.question.questionId, answer.value)
}

const skip = () => {
  if (locked.value || !host) return
  host.skip(props.question.questionId)
}

const letter = (index: number) => String.fromCharCode(65 + index)

// The marker carries the state on its own: outline, filled with the brand
// colour when picked, with the verdict's colour once the gate has ruled.
const optionState = (option: MasteryQuestionOption): 'idle' | 'picked' | 'correct' | 'wrong' => {
  const ruled = grade.value
  if (ruled) {
    if (ungraded.value) return 'idle'
    // An absent key marks no option.
    if (ruled.result.correctLabel && option.label === ruled.result.correctLabel) return 'correct'
    if (option.label === ruled.result.learnerAnswer && ruled.result.isCorrect === false) return 'wrong'
    return 'idle'
  }
  // Set aside without a verdict (skipped, or completed elsewhere): what this
  // page remembers picking is shown, and nothing claims it was right.
  if (!ownWords.value && option.label === picked.value) return 'picked'
  return 'idle'
}

// The rule down the left margin is the whole status indicator.
const rule = computed(() => {
  if (grade.value) {
    if (ungraded.value || grade.value.result.isCorrect === null) return 'none'
    return grade.value.result.isCorrect ? 'correct' : 'wrong'
  }
  return settled.value ? 'set-aside' : 'none'
})

const meta = computed(() => {
  const difficulty = DIFFICULTY_KEYS[props.question.difficulty]
  return [
    props.question.objectiveName,
    difficulty ? t(difficulty) : '',
    props.question.attempt > 1 ? t('agentStream.mastery.attempt', { count: props.question.attempt }) : '',
  ].filter(Boolean)
})

const note = computed(() => {
  if (checking.value) return t('agentStream.mastery.checking')
  // A rejection is not a grade: the answer never reached the gate, and the
  // card is told so and left answerable.
  if (rejection.value) return t('agentStream.mastery.rejected')
  return usesText.value || !props.question.options.length
    ? t('agentStream.mastery.writeHint')
    : t('agentStream.mastery.pickHint')
})

const promptHtml = computed(() => renderMasteryText(props.question.prompt))
// An option is one line of text, not a paragraph of its own.
const optionHtml = (body: string) => renderMasteryText(body).replace(/^<p>([\s\S]*)<\/p>\n?$/, '$1')
</script>

<style lang="less" scoped>
@import './agent-interaction-card.less';
@import './mastery-card.less';

.mastery-card__text.is-prompt {
  font-weight: 500;
}

.mastery-question__options {
  display: flex;
  flex-direction: column;
  gap: 2px;
  margin: 0 -8px;
}

.mastery-option {
  appearance: none;
  display: flex;
  align-items: baseline;
  gap: 10px;
  width: 100%;
  padding: 6px 8px;
  border: 0;
  border-radius: var(--app-radius-md);
  background: transparent;
  font: inherit;
  text-align: left;
  color: inherit;
  cursor: pointer;
  transition: background var(--app-motion-fast) ease;

  &:hover:not(:disabled),
  &:focus-visible {
    background: var(--td-bg-color-container-hover);
    outline: none;
  }

  &:disabled {
    cursor: default;
  }
}

.mastery-option__key {
  position: relative;
  top: 1px;
  display: inline-flex;
  flex-shrink: 0;
  align-items: center;
  justify-content: center;
  width: 20px;
  height: 20px;
  border: 1px solid var(--td-component-border);
  border-radius: 50%;
  font-size: var(--app-text-xs, 12px);
  font-weight: 600;
  line-height: 1;
  color: var(--td-text-color-secondary);
  transition: background var(--app-motion-fast) ease, border-color var(--app-motion-fast) ease, color var(--app-motion-fast) ease;

  &.is-own {
    border-style: dashed;
  }
}

.mastery-option__body {
  flex: 1;
  min-width: 0;
  line-height: 1.6;
}

.mastery-option__mark {
  position: relative;
  top: 3px;
  flex-shrink: 0;
}

.mastery-option.is-picked {
  .mastery-option__key {
    border-color: var(--td-brand-color);
    background: var(--td-brand-color);
    color: var(--td-text-color-anti);
  }
}

.mastery-option.is-correct {
  .mastery-option__key {
    border-color: var(--td-success-color);
    background: var(--td-success-color);
    color: var(--td-text-color-anti);
  }

  .mastery-option__mark {
    color: var(--td-success-color);
  }
}

.mastery-option.is-wrong {
  .mastery-option__key {
    border-color: var(--td-error-color);
    background: var(--td-error-color);
    color: var(--td-text-color-anti);
  }

  .mastery-option__body {
    color: var(--td-text-color-secondary);
  }

  .mastery-option__mark {
    color: var(--td-error-color);
  }
}

.mastery-question__input {
  :deep(.t-textarea__inner) {
    border-color: transparent;
    border-radius: var(--app-radius-md);
    background: var(--td-bg-color-container);
    font-size: var(--app-text-base, 14px);
    resize: none;
  }

  // The limit is far above a typical answer; the counter is noise here.
  :deep(.t-textarea__info_wrapper) {
    display: none;
  }
}

// The ruling, as prose under a hairline — not another card in the card.
.mastery-question > .mastery-grade {
  width: auto;
  margin: 4px -14px -10px -16px;
  padding: 10px 14px 10px 16px;
  border: 0;
  border-top: 1px solid var(--td-component-stroke);
  border-radius: 0 0 var(--app-radius-md) 0;
  background: transparent;
}

.mastery-question__footer {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
}

.mastery-question__note {
  min-width: 0;
  color: var(--td-text-color-secondary);
  font-size: var(--app-text-xs, 12px);
  line-height: 1.6;

  &.is-alert {
    color: var(--td-error-color);
  }
}

.mastery-question__actions {
  display: flex;
  flex-shrink: 0;
  align-items: center;
  gap: 4px;
}
</style>
