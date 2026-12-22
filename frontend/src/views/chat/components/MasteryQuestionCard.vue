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

    <!-- The learner's own words: the reason beside an option they tapped, or —
         written first on a choice — the words the card asks them to confirm an
         option for. What is graded is the option, never a letter the words
         happen to contain. -->
    <t-textarea v-if="writing && !settled" v-model="text" class="mastery-question__input" :disabled="locked"
      :autosize="{ minRows: 2, maxRows: 8 }" :maxlength="maxTextLen"
      :placeholder="t(isChoice && picked ? 'agentStream.mastery.reasonPlaceholder' : 'agentStream.mastery.answerPlaceholder')" />

    <button v-else-if="isChoice && picked && question.allowFreeText && !settled" type="button" class="mastery-option is-own"
      :disabled="locked" @click="writing = true">
      <span class="mastery-option__key is-own">+</span>
      <span class="mastery-option__body">{{ t('agentStream.mastery.reasonToggle') }}</span>
    </button>

    <button v-else-if="isChoice && question.allowFreeText && !settled" type="button" class="mastery-option is-own"
      :disabled="locked" @click="writing = true">
      <span class="mastery-option__key is-own">+</span>
      <span class="mastery-option__body">{{ t('agentStream.mastery.ownWords') }}</span>
    </button>

    <MasteryGradeCard v-if="grade" :grade="grade" :question="question" :show-answers="false" />

    <!-- A right answer that showed no independent understanding: what was
         right stays on the card, what was not shown is named, and what clears
         it is said — a new situation, answered on their own. -->
    <div v-if="verification" class="mastery-question__verify" role="status">
      <div class="mastery-question__verify-tags">
        <span class="mastery-question__verify-tag">{{ t('agentStream.mastery.verifyTitle') }}</span>
        <span v-if="reasonNeedsFix" class="mastery-question__verify-tag is-reason">{{ t('agentStream.mastery.reasonNeedsFix') }}</span>
      </div>
      <div v-if="grade?.result.reasoningFeedback" class="mastery-card__text">{{ grade.result.reasoningFeedback }}</div>
      <div>{{ t(`agentStream.mastery.verifyReason.${verification}`) }}</div>
    </div>

    <div v-if="!settled" class="mastery-question__footer">
      <span class="mastery-question__note" :class="{ 'is-alert': rejection && !stale }" role="status">{{ note }}</span>
      <span v-if="host" class="mastery-question__actions">
        <button type="button" class="prompt-btn" :disabled="locked" @click="skip">
          {{ t('agentStream.mastery.skip') }}
        </button>
        <button type="button" class="prompt-btn is-primary" :disabled="locked || !answer" @click="submit">
          {{ t(confirming ? 'agentStream.mastery.confirmSubmit' : 'agentStream.mastery.submit') }}
        </button>
      </span>
    </div>
    <div v-else-if="voided" class="mastery-card__meta" role="status">{{ t('agentStream.mastery.voidedNote') }}</div>
    <div v-else-if="skipped" class="mastery-card__meta" role="status">{{ t('agentStream.mastery.skippedNote') }}</div>
    <div v-else-if="stale || replayed" class="mastery-question__footer" role="status">
      <span class="mastery-question__note">
        {{ t(replayed ? 'agentStream.mastery.alreadyGradedNote' : 'agentStream.mastery.staleNote') }}
      </span>
      <span v-if="host?.say" class="mastery-question__actions">
        <button type="button" class="prompt-btn" :disabled="busy" @click="reissue">
          {{ t('agentStream.mastery.reissue') }}
        </button>
      </span>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, inject, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import MasteryGradeCard from './MasteryGradeCard.vue'
import {
  type MasteryCardSubmission, type MasteryQuestion, type MasteryQuestionOption,
  masteryCardHostKey, masteryRulingsOf,
} from '@/utils/masteryCards'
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
// The card was answered again after the engine had ruled on it — a second
// tab, a double tap, a retry: nothing was graded a second time, and what is
// shown is the result it already had.
const replayed = computed(() => grade.value?.replayed === true)
// The running turn is this card's answer on its way to the gate.
const checking = computed(() => busy.value && host?.pending.value?.questionId === props.question.questionId)
// A settled card is one the engine has closed: ruled on finally, skipped,
// voided, or completed elsewhere. A ruling that is not final hands the card back.
const settled = computed(() =>
  voided.value || skipped.value || stale.value || (grade.value !== null && grade.value.result.final))
const locked = computed(() => settled.value || busy.value || !host)
const ungraded = computed(() => grade.value?.result.result === 'ungraded')
// A right answer that did not show independent understanding: the objective
// is not mastered until a new situation is answered on their own.
const verification = computed(() =>
  grade.value?.result.verificationRequired ? grade.value.result.verificationReason ?? 'unknown' : '')
const reasonNeedsFix = computed(() => grade.value?.result.reasoning === 'contradicted')

const picked = ref('')
const text = ref('')
// writing is the learner's own words being written: the answer where the
// question has no options, a reason beside the option they tapped, or words
// written first on a choice.
const writing = ref(props.question.options.length === 0)
// A ruling that is not final hands the card back with the attempt on it.
watch(grade, (ruled) => {
  if (!ruled || ruled.result.final || !ruled.result.learnerAnswer) return
  if (props.question.options.some((option) => option.label === ruled.result.learnerAnswer)) {
    picked.value = ruled.result.learnerAnswer
  } else if (props.question.allowFreeText) {
    writing.value = true
    text.value = ruled.result.learnerAnswer
  }
}, { immediate: true })
// Words the engine could not read as a pick are the learner's still: the card
// asks them to confirm an option beside them, and nothing is sent until they do.
watch(rejection, (rejected) => {
  if (rejected?.reason === 'choice_confirmation_required') writing.value = true
}, { immediate: true })

const isChoice = computed(() => props.question.options.length > 0)
// On a choice, words written with no option tapped name none: the learner
// confirms one here, and only then is anything sent.
const confirming = computed(() => isChoice.value && writing.value && !picked.value)
// A reply of words alone is pre-matched only where they are one option's full
// text, exactly; the learner still confirms it.
watch(text, (words) => {
  if (!isChoice.value || picked.value) return
  const folded = words.trim().replace(/\s+/g, ' ').toLowerCase()
  if (!folded) return
  const matches = props.question.options.filter((option) => option.body.trim().replace(/\s+/g, ' ').toLowerCase() === folded)
  if (matches.length === 1) picked.value = matches[0].label
}, { flush: 'sync' })
// What the card was told of its last reply is said until the learner answers
// it: once they pick an option again, the card asks for the answer as before.
const answered = ref(false)
watch(rejection, () => { answered.value = false })

// A choice is sent as its label, which is what the stored key is written
// against, with the learner's words as the reason beside it; anything else is
// the learner's own words alone.
const answer = computed<MasteryCardSubmission | ''>(() => {
  const words = text.value.trim()
  const path = props.question.pathId ? { pathId: props.question.pathId } : {}
  if (!isChoice.value) return words ? { text: words, ...path } : ''
  if (!picked.value) return ''
  const body = props.question.options.find((option) => option.label === picked.value)?.body ?? ''
  return {
    text: words,
    choiceLabel: picked.value,
    shown: [`${picked.value}. ${body}`.trim(), words].filter(Boolean).join('\n\n'),
    ...path,
  }
})

const pick = (label: string) => {
  if (locked.value) return
  // Tapping an option confirms it; words already written stay as its reason.
  picked.value = label
  answered.value = true
}

const submit = () => {
  if (locked.value || !answer.value || !host) return
  host.submit(props.question.questionId, answer.value)
}

const skip = () => {
  if (locked.value || !host) return
  host.skip(props.question.questionId)
}

// A card the conversation has left asks for a question of its own: the tutor
// poses one in a new situation for the objective, as it would for any request.
const reissue = () => {
  if (busy.value || !host?.say) return
  host.say(t('agentStream.mastery.reissueMessage'))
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
  if (option.label === picked.value) return 'picked'
  return 'idle'
}

// The rule down the left margin is the whole status indicator.
const rule = computed(() => {
  if (grade.value) {
    if (verification.value) return 'verify'
    if (ungraded.value || grade.value.result.isCorrect === null) return 'none'
    return grade.value.result.isCorrect ? 'correct' : 'wrong'
  }
  return settled.value ? 'set-aside' : 'none'
})

// An objective is named "what is judged: by what rule", and the rule is often
// the answer its question asks for. Until the gate has ruled, the card names
// the objective by what is judged alone; the ruling names it in full.
const objectiveName = computed(() => {
  const name = props.question.objectiveName
  if (grade.value || settled.value) return name
  return name.split(/[:：]/, 1)[0].trim() || name
})

const meta = computed(() => {
  const difficulty = DIFFICULTY_KEYS[props.question.difficulty]
  return [
    objectiveName.value,
    difficulty ? t(difficulty) : '',
    props.question.attempt > 1 ? t('agentStream.mastery.attempt', { count: props.question.attempt }) : '',
  ].filter(Boolean)
})

const note = computed(() => {
  if (checking.value) return t('agentStream.mastery.checking')
  // A rejection is not a grade: the answer never reached the gate, and the
  // card is told why, where the server said, and left answerable.
  if (rejection.value && !answered.value) {
    const reason = rejection.value.reason
    return reason && reason !== 'stale_card'
      ? t(`agentStream.mastery.rejectedReason.${reason}`)
      : t('agentStream.mastery.rejected')
  }
  if (confirming.value) return t('agentStream.mastery.confirmHint')
  // The option is the answer once picked: the reason beside it is theirs to
  // write or leave.
  if (picked.value) return t('agentStream.mastery.pickedHint')
  return !isChoice.value || writing.value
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

// What a right answer left waiting: named, not left for the green rule to
// contradict.
.mastery-question__verify {
  display: flex;
  flex-direction: column;
  gap: 4px;
  padding-top: 8px;
  border-top: 1px solid var(--td-component-stroke);
  color: var(--td-text-color-secondary);
  font-size: var(--app-text-xs, 12px);
  line-height: 1.6;
}

.mastery-question__verify-tags {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}

.mastery-question__verify-tag {
  padding: 0 6px;
  border: 1px solid var(--td-warning-color);
  border-radius: var(--app-radius-sm);
  color: var(--td-warning-color);
  font-weight: 600;

  &.is-reason {
    border-color: var(--td-error-color);
    color: var(--td-error-color);
  }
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
