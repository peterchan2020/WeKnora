<template>
  <article class="mastery-route" :class="{ 'is-superseded': superseded }" @click.stop @keydown.stop>
    <template v-if="superseded">
      <button type="button" class="mastery-route__fold" :aria-expanded="oldOpen" @click="oldOpen = !oldOpen">
        <ChatTimelineIcon name="route" width="14" height="14" />
        <span>{{ t('agentStream.mastery.route.superseded', { version: card.version, by: card.supersededBy }) }}</span>
        <ChatTimelineIcon class="mastery-route__chevron" :class="{ 'is-open': oldOpen }" name="chevron-right"
          width="12" height="12" />
      </button>
      <ol v-if="oldOpen" class="mastery-route__modules is-folded">
        <li v-for="(module, index) in route.modules" :key="module.id || index" class="mastery-route__module">
          <span class="mastery-route__no" aria-hidden="true">{{ index + 1 }}</span>
          <span class="mastery-route__module-name">{{ module.name }}</span>
        </li>
      </ol>
    </template>

    <template v-else>
      <div class="mastery-route__head">
        <ChatTimelineIcon name="route" width="14" height="14" />
        <span>{{ t('agentStream.mastery.route.title') }}</span>
        <span class="mastery-route__pill" :class="{ 'is-active': card.started }">
          <ChatTimelineIcon :name="card.started ? 'check' : 'time'" width="12" height="12" />
          {{ card.started ? t('agentStream.mastery.route.active') : t('agentStream.mastery.route.awaiting') }}
        </span>
        <span class="mastery-route__meta">
          {{ t('agentStream.mastery.route.outline', { modules: route.modules.length, points: pointCount }) }}
        </span>
      </div>

      <div class="mastery-route__name">{{ route.name }}</div>
      <p v-if="route.description" class="mastery-route__desc">{{ route.description }}</p>
      <p v-if="change" class="mastery-route__change">
        <ChatTimelineIcon name="info-circle" width="14" height="14" />
        <span>{{ t('agentStream.mastery.route.changed', { request: change }) }}</span>
      </p>

      <div v-if="route.sources.length" class="mastery-route__sources">
        <span class="mastery-route__label">{{ t('agentStream.mastery.route.sources') }}</span>
        <span v-for="(source, index) in route.sources" :key="`${source.kind}-${source.id}-${index}`"
          class="mastery-route__source" :class="{ 'is-unavailable': source.unavailable }"
          :title="source.unavailable ? t('agentStream.mastery.route.sourceUnreadable') : sourceName(source)">
          <t-icon :name="sourceIcon(source.kind)" size="14px" />
          <span>{{ sourceName(source) }}</span>
        </span>
      </div>

      <div class="mastery-route__body">
        <ol class="mastery-route__modules">
          <li v-for="(module, index) in visibleModules" :key="module.id || index" class="mastery-route__module">
            <span class="mastery-route__no" aria-hidden="true">{{ index + 1 }}</span>
            <span class="mastery-route__module-name">{{ module.name }}</span>
            <span v-if="module.objective" class="mastery-route__objective">{{ module.objective }}</span>
            <ul v-if="module.knowledgePoints.length" class="mastery-route__points">
              <li v-for="(point, pointIndex) in module.knowledgePoints" :key="point.id || pointIndex"
                class="mastery-route__point" :class="{ 'is-gate': GATE_TYPES.has(point.type) }">
                <span>{{ point.name }}</span>
                <i v-if="typeLabel(point.type)">{{ typeLabel(point.type) }}</i>
              </li>
            </ul>
          </li>
        </ol>
        <button v-if="hiddenCount > 0" type="button" class="prompt-btn mastery-route__more" @click="expanded = true">
          {{ t('agentStream.mastery.route.moreModules', { count: hiddenCount }) }}
        </button>
      </div>

      <p v-if="route.unplacedThemes.length" class="mastery-route__unplaced">
        <span>{{ t('agentStream.mastery.route.unplaced', { themes: list(route.unplacedThemes) }) }}</span>
        <button v-if="!card.started" type="button" class="mastery-route__link" :disabled="locked" @click="addThemes">
          {{ t('agentStream.mastery.route.addThemes') }}
        </button>
      </p>

      <p v-if="unreadable.length" class="mastery-route__unreadable">
        <ChatTimelineIcon name="info-circle" width="14" height="14" />
        <span>{{ t('agentStream.mastery.route.unreadable', { sources: list(unreadable) }) }}</span>
      </p>

      <div v-if="coverage" class="mastery-route__coverage" :class="{ 'is-missing': gaps.length > 0 }">
        <template v-if="gaps.length === 0">
          <ChatTimelineIcon name="check" width="14" height="14" />
          <span>{{ t('agentStream.mastery.route.covered', { count: coverage.documents }) }}</span>
        </template>
        <template v-else>
          <div class="mastery-route__gaps-head">
            {{ t('agentStream.mastery.route.uncovered', { count: gaps.length }) }}
          </div>
          <ul class="mastery-route__gaps">
            <li v-for="gap in shownGaps" :key="`${gap.label}:${gap.document}`">
              <span>{{ gap.document }}</span>
              <span v-if="gap.label && gap.label !== gap.document" class="mastery-route__gap-label">
                {{ ' · ' + gap.label }}
              </span>
            </li>
            <li v-if="gaps.length > shownGaps.length" class="mastery-route__gap-more">
              {{ t('agentStream.mastery.route.moreFiles', { count: gaps.length - shownGaps.length }) }}
            </li>
          </ul>
          <button v-if="!card.started" type="button" class="mastery-route__link" :disabled="locked" @click="cover">
            {{ t('agentStream.mastery.route.cover') }}
          </button>
          <span class="mastery-route__gap-hint">{{ t('agentStream.mastery.route.coverHint') }}</span>
        </template>
      </div>

      <div class="mastery-route__foot">
        <template v-if="card.started">
          <span class="mastery-route__current">
            <ChatTimelineIcon name="target" width="14" height="14" />
            <span>{{
              current ? t('agentStream.mastery.route.current', { where: current }) : t('agentStream.mastery.route.active')
            }}</span>
          </span>
          <button type="button" class="prompt-btn" :disabled="locked" @click="progress">
            {{ t('agentStream.mastery.route.progress') }}
          </button>
          <button type="button" class="prompt-btn" @click="adjust">{{ t('agentStream.mastery.route.adjust') }}</button>
        </template>
        <template v-else>
          <button type="button" class="prompt-btn is-primary" :disabled="locked" @click="start">
            {{ t('agentStream.mastery.route.start') }}
          </button>
          <button type="button" class="prompt-btn" @click="adjust">{{ t('agentStream.mastery.route.adjust') }}</button>
          <button type="button" class="prompt-btn" :disabled="locked" @click="redesign">
            {{ t('agentStream.mastery.route.redesign') }}
          </button>
          <span class="mastery-route__meta mastery-route__version">
            {{ t('agentStream.mastery.route.version', { version: card.version }) }}
          </span>
        </template>
      </div>
    </template>
  </article>
</template>

<script setup lang="ts">
import { computed, inject, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import ChatTimelineIcon from '@/components/ChatTimelineIcon.vue'
import {
  type MasteryRouteCard,
  type MasteryRouteSource,
  type MasterySourceKind,
  masteryCardHostKey,
} from '@/utils/masteryCards'

const props = defineProps<{
  card: MasteryRouteCard
  /** What the learner wrote in the turn this design answered. */
  request?: string
}>()

const { t, locale } = useI18n()
// What the conversation offers a route's card: a way to start the route, to
// have it designed again, and to speak or write for the learner. A view that
// offers none — an embedded chat, a child agent's trace — shows the route
// and takes no action.
const host = inject(masteryCardHostKey, undefined)

// A long route shows its opening and folds the rest, the way a long answer
// folds its steps: the way into it stays in view.
const FOLD_AFTER = 6
// How many left-out files the card names; the rest are counted.
const SHOWN_GAPS = 8
// What a knowledge point asks of the learner, as its type is read.
const TYPE_KEYS: Record<string, string> = {
  memory: 'agentStream.mastery.types.memory',
  concept: 'agentStream.mastery.types.concept',
  procedure: 'agentStream.mastery.types.procedure',
  design: 'agentStream.mastery.types.design',
}
// The types a knowledge point is examined on, rather than only recalled.
const GATE_TYPES: ReadonlySet<string> = new Set(['concept', 'design'])
const SOURCE_ICONS: Record<MasterySourceKind, string> = {
  knowledge_base: 'folder',
  knowledge: 'file',
  attachment: 'attach',
  image: 'image',
}

const route = computed(() => props.card.route)
const superseded = computed(() => props.card.supersededBy > 0)
const locked = computed(() => host?.busy.value === true || !host)
const expanded = ref(false)
const oldOpen = ref(false)

const pointCount = computed(() =>
  route.value.modules.reduce((total, module) => total + module.knowledgePoints.length, 0))
const visibleModules = computed(() =>
  expanded.value ? route.value.modules : route.value.modules.slice(0, FOLD_AFTER))
const hiddenCount = computed(() => route.value.modules.length - visibleModules.value.length)

const typeLabel = (type: string) => {
  const key = TYPE_KEYS[type]
  return key ? t(key) : ''
}
const sourceIcon = (kind: MasterySourceKind) => SOURCE_ICONS[kind] ?? 'file'
// An upload was named by its file; a source recorded only by its id is named
// by what it is.
const sourceName = (source: MasteryRouteSource) =>
  source.label || t(`agentStream.mastery.route.kinds.${source.kind}`)

// Several themes are one sentence, in the language's own way of listing them.
const list = (items: string[]) =>
  new Intl.ListFormat(locale?.value ?? undefined, { style: 'long', type: 'conjunction' }).format(items)

// An adjusted route says what it was adjusted for: what the learner asked in
// the turn that produced it. One designed again from scratch was not asked
// into being, and has no change to speak of.
const change = computed(() =>
  props.card.version > 1 && !props.card.restart && props.request?.trim() ? props.request.trim() : '')

// Where the studied route stands, as its latest status said: the module and
// the knowledge point the learner is on.
const current = computed(() => {
  const status = props.card.status
  if (!status || status.status !== 'active') return ''
  if (status.next.action === 'complete') return t('agentStream.mastery.complete')
  return [status.next.moduleName, status.next.knowledgePointName].filter(Boolean).join(' · ')
})

// Only the newest card acts: a route a later design replaced is no longer the
// conversation's, and one being studied is past its start.
const newest = computed(() => !locked.value && !superseded.value)
const start = () => newest.value && !props.card.started && !!host?.start?.(route.value.pathId)
const redesign = () => newest.value && !props.card.started && !!host?.redesign?.(route.value.pathId)
const progress = () => newest.value && props.card.started && !!host?.say?.(t('agentStream.mastery.route.progressQuestion'))
// A route being studied is adjusted in the learner's words; a theme at a
// time is a thing to ask of one still awaiting confirmation.
const addThemes = () => newest.value && !props.card.started
  && !!host?.say?.(t('agentStream.mastery.route.addThemesMessage', { themes: list(route.value.unplacedThemes) }))

// A design names what it could not read: the route is not built from it.
const unreadable = computed(() => route.value.sources.filter((source) => source.unavailable).map(sourceName))
// Whether the route accounted for the files it was shown. One that named no
// material has told nothing about that — silence, not every file called missed.
const coverage = computed(() => {
  const shown = route.value.coverage
  return shown && shown.reported && shown.documents > 0 ? shown : null
})
const gaps = computed(() => coverage.value?.missing ?? [])
const shownGaps = computed(() => gaps.value.slice(0, SHOWN_GAPS))
// The files left out are asked for by the card's own names: a turn the engine
// opens by designing the route again, so no tutor has to copy them.
const cover = () => newest.value && !props.card.started && gaps.value.length > 0
  && !!host?.cover?.(route.value.pathId, gaps.value.map((gap) => gap.document))
// Adjusting is the learner's own sentence, so it is put where they write it
// rather than sent: a turn may be running, and the composer still takes it.
const adjust = () => host?.refill?.(t('agentStream.mastery.route.adjustPrefix'))
</script>

<style lang="less" scoped>
@import './agent-interaction-card.less';

// A white card with a hairline: the language of the input box and the
// popovers. Its state is said by the pill in its head — an icon and a word —
// never by a coloured edge.
.mastery-route {
  box-sizing: border-box;
  display: flex;
  flex-direction: column;
  width: min(640px, 100%);
  margin-top: 8px;
  border: 1px solid var(--td-component-stroke);
  border-radius: var(--td-radius-extraLarge);
  background: var(--td-bg-color-container);
  color: var(--td-text-color-primary);
  font-size: var(--app-text-base, 14px);
  line-height: 1.6;
  overflow-wrap: anywhere;
}

.mastery-route__head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
  padding: 12px 16px 0;
  color: var(--td-text-color-secondary);
  font-size: var(--app-text-xs, 12px);
  letter-spacing: 0.01em;
}

.mastery-route__pill {
  display: inline-flex;
  flex-shrink: 0;
  align-items: center;
  gap: 4px;
  height: 22px;
  padding: 0 8px;
  border-radius: var(--td-radius-round);
  background: var(--td-bg-color-secondarycontainer);
  color: var(--td-text-color-secondary);
  font-weight: 500;
  white-space: nowrap;

  &.is-active {
    background: var(--td-success-color-light);
    color: var(--td-success-color-7);
  }
}

.mastery-route__meta {
  margin-left: auto;
  color: var(--td-text-color-secondary);
  font-size: var(--app-text-xs, 12px);
  white-space: nowrap;
}

.mastery-route__name {
  padding: 2px 16px 0;
  font-size: var(--td-font-size-title-medium);
  font-weight: 600;
  line-height: 1.5;
}

.mastery-route__desc {
  margin: 2px 16px 0;
  color: var(--td-text-color-secondary);
}

.mastery-route__change {
  display: flex;
  align-items: flex-start;
  gap: 8px;
  margin: 12px 16px 0;
  padding: 8px 12px;
  border-radius: var(--td-radius-medium);
  background: var(--td-bg-color-secondarycontainer);
  font-size: var(--app-text-sm, 13px);

  .chat-timeline-icon {
    flex-shrink: 0;
    margin-top: 3px;
    color: var(--td-text-color-secondary);
  }
}

.mastery-route__sources {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px;
  padding: 8px 16px 12px;
  color: var(--td-text-color-secondary);
  font-size: var(--app-text-xs, 12px);
  letter-spacing: 0.01em;
}

.mastery-route__label {
  font-weight: 500;
  letter-spacing: 0.02em;
}

.mastery-route__source {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  max-width: 100%;
  padding: 2px 6px;
  border-radius: var(--td-radius-default);
  background: var(--td-bg-color-secondarycontainer);
  color: var(--td-text-color-primary);

  > span {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
}

.mastery-route__body {
  padding: 12px 16px;
  border-top: 1px solid var(--td-component-stroke);
}

.mastery-route__modules {
  list-style: none;
  margin: 0;
  padding: 0;
}

.mastery-route__module {
  display: grid;
  grid-template-columns: 24px minmax(0, 1fr);
  column-gap: 4px;
  padding: 12px 0;
  border-top: 1px solid var(--td-component-stroke);

  &:first-child {
    padding-top: 0;
    border-top: 0;
  }

  &:last-child {
    padding-bottom: 0;
  }
}

.mastery-route__no {
  color: var(--td-text-color-secondary);
  font-size: var(--app-text-sm, 13px);
  line-height: 22px;
  font-variant-numeric: tabular-nums;
}

.mastery-route__module-name {
  font-weight: 500;
  line-height: 22px;
}

.mastery-route__objective {
  grid-column: 2;
  color: var(--td-text-color-secondary);
  font-size: var(--app-text-xs, 12px);
  letter-spacing: 0.01em;
}

.mastery-route__points {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
  grid-column: 2;
  list-style: none;
  margin: 6px 0 0;
  padding: 0;
}

.mastery-route__point {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  min-height: 24px;
  padding: 2px 8px;
  border: 1px solid var(--td-component-stroke);
  border-radius: var(--td-radius-default);
  font-size: var(--app-text-xs, 12px);
  line-height: 1.5;
  letter-spacing: 0.01em;
  text-align: left;

  i {
    color: var(--td-text-color-secondary);
    font-style: normal;
  }

  &.is-gate {
    border-color: var(--td-component-border);
    background: var(--td-bg-color-secondarycontainer);

    i {
      color: var(--td-text-color-primary);
    }
  }
}

// The rest of a long route: outlined, so it reads as a button on the white.
.mastery-route__body .mastery-route__more {
  margin-top: 12px;
  border: 1px solid var(--td-component-border);
  background: var(--td-bg-color-container);

  &:hover:not(:disabled) {
    border-color: transparent;
    background: var(--td-bg-color-container-hover);
  }
}

.mastery-route__unplaced {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 4px;
  margin: 0;
  padding: 0 16px 12px;
  color: var(--td-text-color-secondary);
  font-size: var(--app-text-xs, 12px);
  letter-spacing: 0.01em;
}

// A material the design could not read: struck through, and said below.
.mastery-route__source.is-unavailable {
  color: var(--td-text-color-placeholder);
  text-decoration: line-through;
}

.mastery-route__unreadable {
  display: flex;
  align-items: flex-start;
  gap: 8px;
  margin: 0;
  padding: 0 16px 12px;
  color: var(--td-warning-color-7);
  font-size: var(--app-text-xs, 12px);
  line-height: 1.6;

  .chat-timeline-icon {
    flex-shrink: 0;
    margin-top: 3px;
  }
}

// Whether the route accounted for the learner's files: said when every one has
// its place, and named when some do not — with one way to ask for them.
.mastery-route__coverage {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 4px 8px;
  margin: 0 16px 12px;
  padding: 8px 12px;
  border-radius: var(--td-radius-medium);
  background: var(--td-success-color-light);
  color: var(--td-success-color-7);
  font-size: var(--app-text-xs, 12px);

  .chat-timeline-icon {
    flex-shrink: 0;
  }

  &.is-missing {
    background: var(--td-warning-color-light);
    color: var(--td-text-color-primary);
  }
}

.mastery-route__gaps-head {
  flex-basis: 100%;
  font-size: var(--app-text-sm, 13px);
  font-weight: 500;
}

.mastery-route__gaps {
  flex-basis: 100%;
  margin: 0;
  padding: 0;
  list-style: none;

  li {
    overflow: hidden;
    color: var(--td-text-color-secondary);
    text-overflow: ellipsis;
    white-space: nowrap;
  }
}

.mastery-route__gap-label {
  color: var(--td-text-color-placeholder);
}

.mastery-route__gap-hint {
  flex-basis: 100%;
  color: var(--td-text-color-secondary);
}

.mastery-route__link {
  appearance: none;
  min-height: 24px;
  margin: 0 -4px;
  padding: 0 6px;
  border: 0;
  border-radius: var(--td-radius-small);
  background: transparent;
  color: var(--td-text-color-primary);
  font: inherit;
  font-weight: 500;
  cursor: pointer;

  &:hover:not(:disabled),
  &:focus-visible {
    background: var(--td-bg-color-container-hover);
    outline: none;
  }

  &:disabled {
    color: var(--td-text-color-disabled);
    cursor: not-allowed;
  }
}

.mastery-route__foot {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
  padding: 12px 16px;
  border-top: 1px solid var(--td-component-stroke);
  border-radius: 0 0 var(--td-radius-extraLarge) var(--td-radius-extraLarge);
  background: var(--td-bg-color-secondarycontainer);

  // The foot is grey, where a bare button's hover would not show: the
  // secondary actions are outlined instead.
  .prompt-btn:not(.is-primary) {
    border: 1px solid var(--td-component-border);
    background: var(--td-bg-color-container);

    &:hover:not(:disabled) {
      border-color: transparent;
      background: var(--td-bg-color-container-hover);
    }
  }
}

.mastery-route__current {
  display: inline-flex;
  flex: 1 1 200px;
  align-items: center;
  gap: 8px;
  min-width: 0;
  color: var(--td-text-color-primary);

  > span {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
}

// A route a later design replaced is one line that opens to its modules.
.mastery-route__fold {
  appearance: none;
  display: flex;
  align-items: center;
  gap: 8px;
  width: 100%;
  padding: 12px 16px;
  border: 0;
  background: transparent;
  color: var(--td-text-color-secondary);
  font: inherit;
  font-size: var(--app-text-xs, 12px);
  letter-spacing: 0.01em;
  text-align: left;
  cursor: pointer;

  &:hover,
  &:focus-visible {
    color: var(--td-text-color-primary);
    outline: none;
  }

  > span {
    flex: 1;
    min-width: 0;
  }
}

.mastery-route__chevron {
  flex-shrink: 0;
  transition: transform var(--app-motion-fast) ease;

  &.is-open {
    transform: rotate(90deg);
  }
}

.mastery-route__modules.is-folded {
  padding: 0 16px 12px;
}

@media (max-width: 640px) {
  .mastery-route__foot {
    .prompt-btn {
      flex: 1 1 auto;
    }

    .mastery-route__meta {
      flex-basis: 100%;
      margin-left: 0;
    }
  }
}
</style>
