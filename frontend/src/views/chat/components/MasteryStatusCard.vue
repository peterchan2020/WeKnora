<template>
  <div class="mastery-card mastery-status" @click.stop>
    <div class="mastery-status__head">
      <ChatTimelineIcon class="mastery-status__icon" name="task" width="16" height="16" />
      <span class="mastery-status__name">{{ status.pathName || t('agentStream.mastery.path') }}</span>
      <span v-if="status.counts.total" class="mastery-status__progress">
        {{ t('agentStream.mastery.progress', { mastered: status.counts.mastered, total: status.counts.total }) }}
      </span>
    </div>

    <div v-if="status.counts.total" class="mastery-meter" role="progressbar" aria-valuemin="0" aria-valuemax="100"
      :aria-valuenow="percent" :aria-label="t('agentStream.mastery.progress', { mastered: status.counts.mastered, total: status.counts.total })">
      <span class="mastery-meter__fill" :class="{ 'is-complete': status.complete }"
        :style="{ width: `${percent}%` }"></span>
    </div>

    <div v-if="status.goal" class="mastery-card__meta mastery-status__goal" :title="status.goal">{{ status.goal }}</div>

    <div class="mastery-status__next">
      <span class="mastery-status__label">{{ t('agentStream.mastery.next') }}</span>
      <span class="mastery-status__step">{{ nextText }}</span>
      <i v-if="nextRequirement" class="mastery-status__requirement" :class="`is-${status.next.requirement}`"
        :title="t(`agentStream.mastery.requirements.hints.${status.next.requirement}`)">{{ nextRequirement }}</i>
      <span v-if="status.counts.notRequired" class="mastery-card__meta">
        {{ t('agentStream.mastery.requirements.notCounted', { count: status.counts.notRequired }) }}
      </span>
      <span v-if="status.dueReviews > 0" class="mastery-card__meta">
        {{ t('agentStream.mastery.dueReviews', { count: status.dueReviews }) }}
      </span>
    </div>

    <div v-if="stepBack" class="mastery-card__meta mastery-status__step-back">{{ stepBack }}</div>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import ChatTimelineIcon from '@/components/ChatTimelineIcon.vue'
import { type MasteryStatus } from '@/utils/masteryCards'

const props = defineProps<{ status: MasteryStatus }>()

const { t } = useI18n()

// What the tutor is to do with the next objective, as the learner reads it.
// Spelled out rather than built from the action, so every label is a key.
const ACTION_KEYS: Record<string, string> = {
  answer_pending: 'agentStream.mastery.action.answer_pending',
  probe: 'agentStream.mastery.action.probe',
  teach: 'agentStream.mastery.action.teach',
  practice: 'agentStream.mastery.action.practice',
  assess: 'agentStream.mastery.action.assess',
  review: 'agentStream.mastery.action.review',
  complete: 'agentStream.mastery.action.complete',
}

const total = computed(() => props.status.counts.total)
const percent = computed(() => total.value > 0
  ? Math.round((props.status.counts.mastered / total.value) * 100)
  : 0)

const nextText = computed(() => {
  if (props.status.status !== 'active') return t('agentStream.mastery.emptyPath')
  const next = props.status.next
  if (next.action === 'complete') return t('agentStream.mastery.complete')
  const action = ACTION_KEYS[next.action]
  const objective = [next.moduleName, next.knowledgePointName].filter(Boolean).join(' · ')
  if (!action) return objective
  return objective ? `${t(action)} · ${objective}` : t(action)
})

// What the next objective asks, where it is not mastery: the learner sees
// that the step is one to be told about rather than worked until it is solid.
const nextRequirement = computed(() => {
  const requirement = props.status.next.requirement
  return requirement ? t(`agentStream.mastery.requirements.${requirement}`) : ''
})

// A route may take a step back: the engine sends the learner to a prerequisite
// of an objective that keeps missing its gate. The card says which and why.
const stepBack = computed(() => {
  const next = props.status.next
  if (props.status.status !== 'active' || !next.unblocks?.name) return ''
  const where = [next.moduleName, next.knowledgePointName].filter(Boolean).join(' · ')
  return where ? t('agentStream.mastery.route.stepBack', { where, aim: next.unblocks.name }) : ''
})
</script>

<style lang="less" scoped>
@import './mastery-card.less';

.mastery-status {
  gap: 6px;
}

.mastery-status__head {
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
}

.mastery-status__icon {
  position: relative;
  top: 3px;
  flex-shrink: 0;
  color: var(--td-text-color-secondary);
}

.mastery-status__name {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-weight: 600;
}

.mastery-status__progress {
  flex-shrink: 0;
  color: var(--td-text-color-secondary);
  font-size: var(--app-text-sm);
  font-variant-numeric: tabular-nums;
}

.mastery-meter__fill.is-complete {
  background: var(--td-success-color);
}

.mastery-status__goal {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.mastery-status__next {
  display: flex;
  flex-wrap: wrap;
  align-items: baseline;
  gap: 8px;
}

.mastery-status__label {
  flex-shrink: 0;
  color: var(--td-text-color-placeholder);
  font-size: var(--app-text-xs, 12px);
}

.mastery-status__step {
  min-width: 0;
}

// What the next objective asks, where it is not mastery.
.mastery-status__requirement {
  flex-shrink: 0;
  padding: 0 6px;
  border: 1px solid var(--td-component-stroke);
  border-radius: var(--td-radius-round);
  color: var(--td-text-color-secondary);
  font-size: var(--app-text-xs, 12px);
  font-style: normal;
  line-height: 18px;
  white-space: nowrap;

  &.is-none {
    border-style: dashed;
    color: var(--td-text-color-placeholder);
  }
}

.mastery-status__step-back {
  color: var(--td-text-color-secondary);
}
</style>
