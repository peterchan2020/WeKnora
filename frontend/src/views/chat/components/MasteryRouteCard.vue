<template>
  <article class="mastery-route" :class="{ 'is-superseded': superseded || followed }" @click.stop @keydown.stop>
    <template v-if="superseded || followed">
      <button type="button" class="mastery-route__fold" :aria-expanded="oldOpen" @click="oldOpen = !oldOpen">
        <ChatTimelineIcon name="route" width="14" height="14" />
        <span>{{ foldedLine }}</span>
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
          {{ pill }}
        </span>
        <span class="mastery-route__meta">
          {{ t('agentStream.mastery.route.outline', { modules: route.modules.length, points: pointCount }) }}
        </span>
      </div>

      <div class="mastery-route__name">{{ route.name }}</div>
      <p v-if="route.description" class="mastery-route__desc">{{ route.description }}</p>
      <p v-if="continuation" class="mastery-route__change">
        <ChatTimelineIcon name="info-circle" width="14" height="14" />
        <span>{{ t('agentStream.mastery.route.continues', { name: continuation.fromName, count: continuation.coveredPages }) }}</span>
      </p>
      <p v-else-if="change" class="mastery-route__change">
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

      <div v-if="targets.length" class="mastery-route__sources">
        <span class="mastery-route__label">{{ t('agentStream.mastery.route.targets') }}</span>
        <span v-for="page in targets" :key="page.slug" class="mastery-route__source is-target" :title="page.slug">
          <ChatTimelineIcon name="target" width="14" height="14" />
          <span>{{ page.title }}</span>
        </span>
      </div>

      <p v-if="graphNote" class="mastery-route__graph">
        <ChatTimelineIcon name="info-circle" width="14" height="14" />
        <span>{{ graphNote }}</span>
      </p>

      <div v-if="tally.length" class="mastery-route__tally">
        <span class="mastery-route__label">{{ t('agentStream.mastery.requirements.title') }}</span>
        <span v-for="entry in tally" :key="entry.requirement" class="mastery-route__tally-entry"
          :title="t(`agentStream.mastery.requirements.hints.${entry.requirement}`)">
          <i class="mastery-route__requirement" :class="`is-${entry.requirement}`">{{ requirementLabel(entry.requirement) }}</i>
          <span class="mastery-route__tally-count">{{ entry.count }}</span>
        </span>
      </div>

      <div class="mastery-route__body">
        <ol class="mastery-route__modules" :class="{ 'is-layered': layered }">
          <li v-for="entry in shownModules" :key="entry.module.id || entry.index" class="mastery-route__module">
            <span v-if="entry.stage" class="mastery-route__stage" :class="{ 'is-milestone': entry.milestone }">
              {{ stageLabel(entry) }}
            </span>
            <span class="mastery-route__no" aria-hidden="true">{{ entry.index + 1 }}</span>
            <span class="mastery-route__module-name">{{ entry.module.name }}</span>
            <span v-if="entry.module.objective" class="mastery-route__objective">{{ entry.module.objective }}</span>
            <div v-if="entry.module.pages?.length" class="mastery-route__pages">
              <span class="mastery-route__label">{{ t('agentStream.mastery.route.pages') }}</span>
              <template v-for="page in entry.module.pages" :key="page.slug">
                <a v-if="canOpen" href="#" :title="pageTip(page.slug)" @click.prevent="openPage(page.slug)">
                  {{ page.title }}
                </a>
                <span v-else :title="pageTip(page.slug)">{{ page.title }}</span>
              </template>
            </div>
            <ul v-if="entry.module.knowledgePoints.length" class="mastery-route__points">
              <li v-for="(point, pointIndex) in entry.module.knowledgePoints" :key="point.id || pointIndex"
                class="mastery-route__point"
                :class="{ 'is-gate': isGate(point), 'is-linked': !!point.page && canOpen, 'is-unrequired': point.requirement === 'none' }"
                :title="pointTip(point)">
                <a v-if="point.page && canOpen" href="#" @click.prevent="openPage(point.page.slug)">
                  <span>{{ point.name }}</span>
                </a>
                <span v-else>{{ point.name }}</span>
                <i v-if="typeLabel(point.type)">{{ typeLabel(point.type) }}</i>
                <i v-if="point.requirement" class="mastery-route__requirement" :class="`is-${point.requirement}`">
                  {{ requirementLabel(point.requirement) }}
                </i>
              </li>
            </ul>
          </li>
        </ol>
        <button v-if="hiddenCount > 0" type="button" class="prompt-btn mastery-route__more" @click="expanded = true">
          {{ t('agentStream.mastery.route.moreModules', { count: hiddenCount }) }}
        </button>
      </div>

      <p v-if="route.learning && route.learning.omitted.length" class="mastery-route__unplaced">
        <span>{{ t('agentStream.mastery.route.omitted', { pages: list(route.learning.omitted.map((page) => page.title)) }) }}</span>
      </p>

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
          <span class="mastery-route__current" :class="{ 'is-step-back': stepBack }">
            <ChatTimelineIcon name="target" width="14" height="14" />
            <span>{{
              stepBack || (current ? t('agentStream.mastery.route.current', { where: current }) : t('agentStream.mastery.route.active'))
            }}</span>
          </span>
          <button type="button" class="prompt-btn" :disabled="locked" @click="progress">
            {{ t('agentStream.mastery.route.progress') }}
          </button>
          <button type="button" class="prompt-btn" @click="adjust">{{ t('agentStream.mastery.route.adjust') }}</button>
          <button type="button" class="prompt-btn" :disabled="locked" @click="goOn">
            {{ t('agentStream.mastery.route.continue') }}
          </button>
        </template>
        <template v-else>
          <button type="button" class="prompt-btn is-primary" :disabled="locked" @click="start">
            {{ t('agentStream.mastery.route.start') }}
          </button>
          <button type="button" class="prompt-btn" @click="adjust">{{ t('agentStream.mastery.route.adjust') }}</button>
          <button type="button" class="prompt-btn" :disabled="locked" @click="redesign">
            {{ t('agentStream.mastery.route.redesign') }}
          </button>
          <button type="button" class="prompt-btn" :disabled="locked" @click="goOn">
            {{ t('agentStream.mastery.route.continue') }}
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
  type MasteryRequirement,
  type MasteryRouteCard,
  type MasteryRouteModule,
  type MasteryRoutePoint,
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
// folds its steps: the way into it stays in view. A route planned by
// milestones folds inside them instead: the split is what the learner is to
// see of it, so every milestone stays in view.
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
// What a route asks of its objectives, in the order its card counts them.
const TALLY_ORDER: ReadonlyArray<'master' | MasteryRequirement> = ['master', 'understand', 'familiar', 'none']
const SOURCE_ICONS: Record<MasterySourceKind, string> = {
  knowledge_base: 'folder',
  knowledge: 'file',
  attachment: 'attach',
  image: 'image',
}

const route = computed(() => props.card.route)
const superseded = computed(() => props.card.supersededBy > 0)
// A route a later design replaced folds to one line. So does one a later route
// goes on from — the learner asked to skip what it covers — but that one was
// not replaced: it stands as it is, and its line says what follows it.
const followed = computed(() => !superseded.value && !!props.card.continuedBy)
const foldedLine = computed(() => (superseded.value
  ? t('agentStream.mastery.route.superseded', { version: props.card.version, by: props.card.supersededBy })
  : t('agentStream.mastery.route.continued', { name: route.value.name, next: props.card.continuedBy })))
const locked = computed(() => host?.busy.value === true || !host)
const expanded = ref(false)
const oldOpen = ref(false)

const pointCount = computed(() =>
  route.value.modules.reduce((total, module) => total + module.knowledgePoints.length, 0))
// A route planned by milestones, folded, keeps every milestone: each with as
// many of its first series as the fold has room for, and never fewer than one.
const foldedMilestones = (modules: MasteryRouteModule[]) => {
  const milestones = new Set(modules.map((module) => module.stage)).size
  const keeps = Math.max(1, Math.floor(FOLD_AFTER / milestones))
  let milestone = '', kept = 0
  return modules.filter((module) => {
    if ((module.stage ?? '') !== milestone) {
      milestone = module.stage ?? ''
      kept = 0
    }
    kept++
    return kept <= keeps
  })
}
const visibleModules = computed(() => {
  const modules = route.value.modules
  if (expanded.value) return modules
  return modules.some((module) => module.stage) ? foldedMilestones(modules) : modules.slice(0, FOLD_AFTER)
})
const hiddenCount = computed(() => route.value.modules.length - visibleModules.value.length)

const typeLabel = (type: string) => {
  const key = TYPE_KEYS[type]
  return key ? t(key) : ''
}
// What an objective asks of the learner. Only one that asks for less than
// mastery says so on its chip: an objective with no requirement is one to
// master.
const requirementLabel = (requirement: 'master' | MasteryRequirement) =>
  t(`agentStream.mastery.requirements.${requirement}`)
const requirementHint = (requirement: MasteryRequirement) =>
  t(`agentStream.mastery.requirements.hints.${requirement}`)
// A type is examined where the objective is: one only to be taught, or not
// required at all, is no gate however its type is read.
const isGate = (point: MasteryRoutePoint) =>
  GATE_TYPES.has(point.type) && point.requirement !== 'none' && point.requirement !== 'familiar'
// What the route asks of its objectives, counted. Said of a route that
// classifies them alone: one designed before that asks mastery of all of them,
// and has nothing to tally.
const tally = computed(() => {
  const counts: Record<'master' | MasteryRequirement, number> = { master: 0, understand: 0, familiar: 0, none: 0 }
  let classified = false
  for (const module of route.value.modules) {
    for (const point of module.knowledgePoints) {
      classified ||= !!point.requirement
      counts[point.requirement ?? 'master']++
    }
  }
  if (!classified) return []
  return TALLY_ORDER
    .filter((requirement) => requirement === 'master' || counts[requirement] > 0)
    .map((requirement) => ({ requirement, count: counts[requirement] }))
})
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
// into being, and has no change to speak of. The card's own button put
// "调整路线：" in the composer for the learner to finish; what follows it is
// the request, and the words put there are not said twice. A route that goes
// on from another says that instead (see continuation): it is a route of its
// own, not a new version of the one before it.
const change = computed(() => {
  if (props.card.version <= 1 || props.card.restart || route.value.continuation) return ''
  const request = props.request?.trim() ?? ''
  const prefix = t('agentStream.mastery.route.adjustPrefix')
  return request.startsWith(prefix) ? request.slice(prefix.length).trim() : request
})

// The route this one goes on from, when the learner asked to skip what it
// covers: said on the card, since the two read as one way otherwise.
const continuation = computed(() => route.value.continuation)

// A started route is finished when its latest status says every objective of
// it is mastered — the status the turn that finished the route closed with.
const finished = computed(() => props.card.started && props.card.status?.complete === true)
const pill = computed(() => t(finished.value ? 'agentStream.mastery.route.complete'
  : props.card.started ? 'agentStream.mastery.route.active' : 'agentStream.mastery.route.awaiting'))

// Where the studied route stands, as its latest status said: the module and
// the knowledge point the learner is on.
const current = computed(() => {
  const status = props.card.status
  if (!status || status.status !== 'active') return ''
  if (status.next.action === 'complete') return t('agentStream.mastery.complete')
  return [status.next.moduleName, status.next.knowledgePointName].filter(Boolean).join(' · ')
})

// A route may take a step back: the engine sends the learner to a prerequisite
// of an objective that keeps missing its gate, and the card says which and why.
const stepBack = computed(() => {
  const status = props.card.status
  const aim = status?.status === 'active' ? status.next.unblocks?.name : ''
  return aim && current.value ? t('agentStream.mastery.route.stepBack', { where: current.value, aim }) : ''
})

// A route cut from a knowledge base's learning graph climbs in stages — each
// module stands on the ones before it — and names the wiki pages it teaches.
// The route says which it is: one cut from a graph carries what it was cut
// from. The service writes a module's layer from the second up — the first is
// the ground floor, and carries none. A route a model designed reads as it
// always did: no module opens a stage. A route so large it was planned by
// milestones has a name for each stage — the milestone its series are of —
// and what the milestone is done by.
const layered = computed(() => !!route.value.learning)
// The stages are numbered as this route climbs them: one that had to leave
// pages out before its first still opens on the first stage.
const firstLayer = computed(() => {
  const layers = route.value.modules.map((module) => module.layer ?? 0)
  return layers.length ? Math.min(...layers) : 0
})
const shownModules = computed(() => {
  // Where the module before stands: its ground, and the milestone it is of.
  let previous: { layer: number | undefined; milestone: string } | undefined
  let last = 0
  return visibleModules.value.map((module, index) => {
    const layer = layered.value ? (module.layer ?? 0) - firstLayer.value : undefined
    const milestone = module.stage ?? ''
    // A module opens a stage when it climbs to a new ground, or when a new
    // milestone starts on it.
    const opens = layer !== undefined
      && (previous === undefined || previous.layer !== layer || previous.milestone !== milestone)
    const stage = opens ? last + 1 : 0
    if (opens) last = stage
    previous = { layer, milestone }
    return { module, index, stage, milestone: opens ? milestone : '', goal: opens ? (module.stageGoal ?? '') : '' }
  })
})
// What a stage is called where a module opens it: by the milestone it is, and
// what the learner can do once it is done, where the route was planned by
// them; by its number otherwise.
const stageLabel = (entry: { stage: number; milestone: string; goal: string }) => entry.milestone
  ? t('agentStream.mastery.route.milestone', { n: entry.stage, name: entry.milestone })
    + (entry.goal ? ` · ${entry.goal}` : '')
  : t('agentStream.mastery.route.layer', { n: entry.stage })

// The pages the learner asked to learn, and what became of the graph the route
// was cut from, when that bears on the route.
const targets = computed(() => route.value.learning?.targets ?? [])
const graphNote = computed(() => route.value.learningGraph
  ? t(route.value.learningGraph === 'pending'
    ? 'agentStream.mastery.route.graphPending'
    : 'agentStream.mastery.route.graphStale')
  : '')

// A page opens in the wiki of the knowledge base the route was cut from, and
// only where the conversation offers a way to open one.
const baseId = computed(() =>
  route.value.sources.find((source) => source.kind === 'knowledge_base' && source.id)?.id ?? '')
const canOpen = computed(() => !!host?.openPage && !!baseId.value)
const openPage = (slug: string) => {
  if (canOpen.value) host?.openPage?.(baseId.value, slug)
}

// A page's title as the card names it, wherever on the route it stands.
const pageTitles = computed(() => {
  const titles = new Map<string, string>()
  const learning = route.value.learning
  for (const page of [...(learning?.targets ?? []), ...(learning?.omitted ?? [])]) titles.set(page.slug, page.title)
  for (const module of route.value.modules) for (const page of module.pages ?? []) titles.set(page.slug, page.title)
  return titles
})
const pageTitle = (slug: string) => pageTitles.value.get(slug) ?? slug

// Why a page comes where it does: what the graph says it needs first.
const pageTip = (slug: string) => {
  const needs = (route.value.learning?.relations ?? []).filter((relation) => relation.source === slug)
  if (!needs.length) return ''
  const reason = needs.length === 1 ? needs[0].rationale : ''
  return t('agentStream.mastery.route.needsFirst', {
    pages: list(needs.map((relation) => pageTitle(relation.target))),
    reason,
  }).trim()
}

// What an objective needs first, by the objectives the card names — what it
// asks of the learner, and, when it opens its page, that it does.
const pointTip = (point: MasteryRoutePoint) => {
  const names = new Map<string, string>()
  for (const module of route.value.modules) for (const other of module.knowledgePoints) names.set(other.id, other.name)
  const needs = (point.prerequisites ?? []).map((id) => names.get(id)).filter((name): name is string => !!name)
  const said = [
    needs.length ? t('agentStream.mastery.route.prerequisites', { points: list(needs) }) : '',
    point.requirement ? requirementHint(point.requirement) : '',
  ]
  if (point.page && canOpen.value) said.push(t('agentStream.mastery.route.opensPage'))
  return said.filter(Boolean).join(' · ')
}

// Only the newest card acts: a route a later design replaced is no longer the
// conversation's, nor is one a later route goes on from, and one being studied
// is past its start.
const newest = computed(() => !locked.value && !superseded.value && !followed.value)
const start = () => newest.value && !props.card.started && !!host?.start?.(route.value.pathId)
const redesign = () => newest.value && !props.card.started && !!host?.redesign?.(route.value.pathId)
// Going on from the route is asked in the card's own words, sent as the
// learner's line: the engine designs what comes after it as a route of its own
// before the tutor reads, and the route on this card stands.
const goOn = () => newest.value && !!host?.continueRoute?.(route.value.pathId)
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

// The pages the route is for: said the way a stage reached is said.
.mastery-route__source.is-target {
  background: var(--td-success-color-light);
  color: var(--td-success-color-7);
}

// What became of the learning graph the route was cut from: a note under the
// material, in the voice of the card's other explanations.
.mastery-route__graph {
  display: flex;
  align-items: flex-start;
  gap: 8px;
  margin: 0;
  padding: 0 16px 12px;
  color: var(--td-text-color-secondary);
  font-size: var(--app-text-xs, 12px);
  line-height: 1.6;

  .chat-timeline-icon {
    flex-shrink: 0;
    margin-top: 3px;
  }
}

// What the route asks of its objectives, counted: the tags its points wear,
// each with how many there are.
.mastery-route__tally {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px 10px;
  padding: 0 16px 12px;
  color: var(--td-text-color-secondary);
  font-size: var(--app-text-xs, 12px);
  letter-spacing: 0.01em;
}

.mastery-route__tally-entry {
  display: inline-flex;
  align-items: center;
  gap: 4px;
}

.mastery-route__tally-count {
  color: var(--td-text-color-primary);
  font-variant-numeric: tabular-nums;
}

// What an objective asks, where it is not mastery: a small outlined word
// beside the objective's type. Mastery is said by weight alone.
.mastery-route__requirement {
  padding: 0 6px;
  border: 1px solid var(--td-component-stroke);
  border-radius: var(--td-radius-round);
  background: var(--td-bg-color-container);
  color: var(--td-text-color-secondary);
  font-style: normal;
  line-height: 16px;
  white-space: nowrap;

  &.is-master {
    padding-left: 0;
    border-color: transparent;
    background: none;
    color: var(--td-text-color-primary);
    font-weight: 500;
  }

  &.is-none {
    border-style: dashed;
    border-color: var(--td-component-border);
    color: var(--td-text-color-placeholder);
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

// The stage of a layered route a module opens: a quiet heading over its row.
.mastery-route__stage {
  grid-column: 1 / -1;
  margin-bottom: 6px;
  color: var(--td-text-color-placeholder);
  font-size: var(--app-text-xs, 12px);
  font-weight: 500;
  letter-spacing: 0.02em;
}

// A stage the route was planned by is a milestone, and is named: said where it
// can be read, not only seen.
.mastery-route__stage.is-milestone {
  color: var(--td-text-color-secondary);
}

// The wiki pages a module teaches, each opening in the wiki it belongs to: a
// way into the wiki, and saying so where it stands.
.mastery-route__pages {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 2px 8px;
  grid-column: 2;
  margin: 2px 0 0;
  color: var(--td-text-color-secondary);
  font-size: var(--app-text-xs, 12px);
  line-height: 1.6;

  a {
    color: inherit;
    text-decoration: underline dotted;
    text-decoration-color: var(--td-text-color-placeholder);
    text-underline-offset: 3px;

    &:hover,
    &:focus-visible {
      color: var(--td-text-color-primary);
      text-decoration-color: currentColor;
      outline: none;
    }
  }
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

    // What the objective asks is not its type: the tag keeps its own voice.
    .mastery-route__requirement {
      color: var(--td-text-color-secondary);
    }
  }

  // An objective the route does not require is on it to be seen, not studied:
  // it is dimmed, and named as left out on purpose.
  &.is-unrequired {
    border-style: dashed;
    color: var(--td-text-color-placeholder);

    a {
      color: inherit;
    }

    i {
      color: inherit;
    }
  }

  // An objective that teaches a page of the wiki opens it.
  &.is-linked {
    border-color: var(--td-component-border);
  }

  a {
    color: inherit;
    text-decoration: none;

    &:hover,
    &:focus-visible {
      text-decoration: underline;
      outline: none;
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

// A step back is an explanation, not a place: it is said whole, on a row of
// its own above the actions, whatever the objective is called.
.mastery-route__current.is-step-back {
  flex-basis: 100%;

  > span {
    overflow: visible;
    text-overflow: clip;
    white-space: normal;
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
