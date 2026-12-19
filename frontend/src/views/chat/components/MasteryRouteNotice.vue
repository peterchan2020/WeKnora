<template>
  <article class="mastery-notice" :class="`is-${tone}`" role="status" @click.stop @keydown.stop>
    <ChatTimelineIcon class="mastery-notice__icon" :name="tone === 'error' ? 'error-circle' : 'info-circle'"
      width="20" height="20" />
    <div class="mastery-notice__body">
      <p class="mastery-notice__title">{{ t(`${key}.title`) }}</p>
      <p class="mastery-notice__text">{{ t(`${key}.body`) }}</p>
      <div v-if="offers.length" class="mastery-notice__actions">
        <button v-for="offer in offers" :key="offer.label" type="button" class="prompt-btn"
          :class="{ 'is-primary': offer.primary }" :disabled="locked" @click="offer.run">
          <t-icon v-if="offer.icon" :name="offer.icon" size="14px" />
          {{ t(offer.label) }}
        </button>
      </div>
    </div>
  </article>
</template>

<script setup lang="ts">
import { computed, inject } from 'vue'
import { useI18n } from 'vue-i18n'
import ChatTimelineIcon from '@/components/ChatTimelineIcon.vue'
import { type MasteryRouteFailure, masteryCardHostKey } from '@/utils/masteryCards'

const props = defineProps<{
  failure: MasteryRouteFailure
  /** What the learner wrote in the turn the failed design answered. */
  request?: string
}>()

const { t } = useI18n()
// What the conversation offers the learner from here: the composer's own ways
// to bind material, and a turn started on their behalf. A view that offers
// none says what went wrong and leaves the rest to them.
const host = inject(masteryCardHostKey, undefined)

// Each reason is said in the learner's terms, with what to do about it. The
// tutor's own message beside the card says more; the server's words for the
// reason stay between the server and the tutor.
const NOTICE_KEYS: Record<string, string> = {
  sources_missing: 'agentStream.mastery.route.notice.missing',
  sources_unreadable: 'agentStream.mastery.route.notice.unreadable',
  source_not_found: 'agentStream.mastery.route.notice.notFound',
  outline_unavailable: 'agentStream.mastery.route.notice.unavailable',
  no_outline_model: 'agentStream.mastery.route.notice.noModel',
  stale_route: 'agentStream.mastery.route.notice.stale',
  not_found: 'agentStream.mastery.route.notice.gone',
  no_outline: 'agentStream.mastery.route.notice.gone',
  action_failed: 'agentStream.mastery.route.notice.failed',
  nothing_to_continue: 'agentStream.mastery.route.notice.nothingToContinue',
}

interface Offer {
  label: string
  icon?: string
  primary?: boolean
  run: () => void
}

const locked = computed(() => host?.busy.value === true || !host)
const reason = computed(() => props.failure.reason)
const key = computed(() => NOTICE_KEYS[reason.value] ?? NOTICE_KEYS.action_failed)
// Nothing is wrong when a route has nothing after it to go on to: said as
// information is, not as a failure.
const tone = computed(() => (
  reason.value === 'sources_missing' || reason.value === 'sources_unreadable'
  || reason.value === 'source_not_found' || reason.value === 'stale_route'
  || reason.value === 'nothing_to_continue'
) ? 'info' : 'error')

// The goal the learner stated, to be put back where they write: a design
// that failed took the turn's message with it, and the material with that.
const goal = computed(() => props.request?.trim() ?? '')

// Binding material opens one of the composer's own pickers. The goal goes
// back into the composer first, so that what is left is to pick and send.
const bind = (how: 'mention' | 'attachment' | 'image', label: string, icon: string): Offer | null =>
  host?.bind ? {
    label,
    icon,
    run: () => {
      if (goal.value) host.refill?.(goal.value)
      host.bind?.(how)
    },
  } : null

const offers = computed<Offer[]>(() => {
  if (!host) return []
  switch (reason.value) {
    case 'sources_missing':
      return [
        bind('mention', 'agentStream.mastery.route.bindMention', 'folder'),
        bind('attachment', 'agentStream.mastery.route.bindAttachment', 'attach'),
        bind('image', 'agentStream.mastery.route.bindImage', 'image'),
      ].filter((offer): offer is Offer => offer !== null)
    case 'sources_unreadable':
      return [
        bind('mention', 'agentStream.mastery.route.bindMention', 'folder'),
        bind('attachment', 'agentStream.mastery.route.bindAttachment', 'attach'),
      ].filter((offer): offer is Offer => offer !== null)
    case 'source_not_found':
      return [bind('mention', 'agentStream.mastery.route.bindMention', 'folder')]
        .filter((offer): offer is Offer => offer !== null)
    case 'outline_unavailable':
      // A route the learner asked to have designed again is asked again as
      // it was; a first design has to be asked for by hand, material bound.
      if (props.failure.pathId && host.redesign) {
        return [{
          label: 'agentStream.mastery.route.retry',
          primary: true,
          run: () => { host.redesign?.(props.failure.pathId) },
        }]
      }
      return [
        goal.value && host.refill ? {
          label: 'agentStream.mastery.route.restoreGoal',
          primary: true,
          run: () => { host.refill?.(goal.value) },
        } : null,
        host.refill ? { label: 'agentStream.mastery.route.rephrase', run: () => { host.refill?.(t('agentStream.mastery.route.rephrasePrefix')) } } : null,
      ].filter((offer): offer is Offer => offer !== null)
    case 'nothing_to_continue':
      // The material is all on this route and the ones before it: the way on
      // is to learn it differently, which is asked of the route in words.
      return [
        host.refill ? { label: 'agentStream.mastery.route.adjust', run: () => { host.refill?.(t('agentStream.mastery.route.adjustPrefix')) } } : null,
      ].filter((offer): offer is Offer => offer !== null)
    default:
      return []
  }
})
</script>

<style lang="less" scoped>
@import './agent-interaction-card.less';

// A route that could not be made is said the way any other stopped thing in
// the conversation is: an icon and a word for how it stands, then what to do.
.mastery-notice {
  box-sizing: border-box;
  display: grid;
  grid-template-columns: 20px minmax(0, 1fr);
  gap: 8px;
  width: min(640px, 100%);
  margin-top: 8px;
  padding: 16px;
  border: 1px solid var(--td-component-stroke);
  border-radius: var(--td-radius-extraLarge);
  background: var(--td-bg-color-container);
  color: var(--td-text-color-primary);
  font-size: var(--app-text-base, 14px);
  line-height: 1.6;
  overflow-wrap: anywhere;

  &.is-info .mastery-notice__icon {
    color: var(--td-text-color-secondary);
  }

  &.is-error .mastery-notice__icon {
    color: var(--td-error-color);
  }
}

.mastery-notice__icon {
  margin-top: 2px;
}

.mastery-notice__body {
  min-width: 0;
}

.mastery-notice__title {
  margin: 0;
  font-size: var(--td-font-size-title-medium);
  font-weight: 600;
  line-height: 1.5;
}

.mastery-notice__text {
  margin: 2px 0 0;
  color: var(--td-text-color-secondary);
}

.mastery-notice__actions {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  margin-top: 12px;

  .prompt-btn {
    gap: 6px;
    border: 1px solid var(--td-component-border);
    background: var(--td-bg-color-container);

    &:hover:not(:disabled) {
      border-color: transparent;
      background: var(--td-bg-color-container-hover);
    }

    &.is-primary {
      border-color: transparent;
      background: var(--td-brand-color);

      &:hover:not(:disabled) {
        background: var(--td-brand-color-hover);
      }
    }
  }
}

@media (max-width: 640px) {
  .mastery-notice__actions .prompt-btn {
    flex: 1 1 auto;
  }
}
</style>
