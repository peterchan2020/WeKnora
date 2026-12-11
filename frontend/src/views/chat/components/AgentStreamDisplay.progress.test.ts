import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { test } from 'node:test'
import vm from 'node:vm'
import ts from 'typescript'
import * as vue from 'vue'
import { computed, ref } from 'vue'
import { useDeferredTimelineCompletion } from '../../../composables/useChatScrollFollow'
import { fixture } from '../../../test-utils/vueFixture.ts'
import { foldProgressIntoThinking } from '../../../utils/agentTimelinePresentation'

const source = readFileSync(new URL('./AgentStreamDisplay.vue', import.meta.url), 'utf8')

test('delegated work keeps progress and approvals in one chronological stream and restores the completed steps fold without duplicating child entry points', () => {
  const collapse = source.slice(source.indexOf('const shouldShowCollapsedSteps ='), source.indexOf('// Once the steps collapse'))
  const display = source.slice(source.indexOf('const displayEvents ='), source.indexOf('const isPageLinkEvent ='))
  const done = ref(false)
  const delegated = ref(false)
  const expanded = ref(false)
  const readingHistory = ref(false)
  const stream = ref<any[]>([
    { type: 'thinking', event_id: 'r1', content: 'Check agents' },
    { type: 'progress', event_id: 'p1', content: '两个智能体已经并行开工了。' },
    { type: 'tool_approval_required', pending_id: 'approval', resolved: false },
  ])
  const code = ts.transpileModule(`${collapse}\n${display}\n({ shouldShowCollapsedSteps, displayEvents })`, {
    compilerOptions: { target: ts.ScriptTarget.ES2022, module: ts.ModuleKind.CommonJS },
  }).outputText
  const state = vm.runInNewContext(code, {
    computed, props: { ragMode: false }, hasCollaborationTasks: delegated, showIntermediateSteps: expanded,
    eventStream: stream, isConversationDone: done, intermediateStepsCount: ref(2), readingHistory, timelineCompleted: useDeferredTimelineCompletion(done, readingHistory),
    buildFullEventList: foldProgressIntoThinking, finalContent: ref(null),
    hideApprovalFromTimeline: (event: { type?: string; kind?: string; host?: unknown; resolved?: boolean }) => {
      if (event?.type === 'tool_approval_resolved') return true
      if (event?.type !== 'tool_approval_required') return false
      const host = event.kind === 'host_command' || event.host != null
      return host && !event.resolved
    },
  })
  for (const hasChildren of [false, true]) {
    delegated.value = hasChildren
    assert.equal(state.shouldShowCollapsedSteps.value, false)
    assert.deepEqual(Array.from(state.displayEvents.value, (e: any) => e.type), ['thinking', 'tool_approval_required'])
    assert.equal(state.displayEvents.value[0].title, '两个智能体已经并行开工了。')
    assert.equal(state.displayEvents.value[1].resolved, false)
  }
  stream.value[2].resolved = true
  assert.equal(state.displayEvents.value[1].resolved, true)
  stream.value.push({ type: 'answer', content: '完整结果' })
  stream.value.splice(2, 0, { type: 'child_task', event_id: 'child-a', task: { id: 'a' } })
  readingHistory.value = true
  done.value = true
  assert.equal(state.shouldShowCollapsedSteps.value, false, 'completion must not fold history under the reader')
  assert.ok(state.displayEvents.value.some((event: any) => event.type === 'thinking'))
  readingHistory.value = false
  assert.equal(state.shouldShowCollapsedSteps.value, true)
  assert.deepEqual(Array.from(state.displayEvents.value, (e: any) => e.type), ['answer'])
  readingHistory.value = true
  assert.equal(state.shouldShowCollapsedSteps.value, true, 'older completed timelines stay folded when reading history')
  readingHistory.value = false
  expanded.value = true
  assert.deepEqual(Array.from(state.displayEvents.value, (e: any) => e.type), ['answer'])
  expanded.value = false
  stream.value = stream.value.filter(e => e.type !== 'answer')
  assert.equal(state.displayEvents.value.length, 0)
  expanded.value = true
  assert.equal(state.displayEvents.value.length, 0)
  stream.value = [{ type: 'answer', content: '完整结果' }]
  delegated.value = false
  assert.equal(state.shouldShowCollapsedSteps.value, true)
  assert.deepEqual(Array.from(state.displayEvents.value, (e: any) => e.content), ['完整结果'])
})

test('the template has no second latest-progress outlet above the timeline', () => {
  assert.doesNotMatch(source, /CollaborationProgress|latestParentProgress/)
})


test('live child waiting uses the timeline tail icon and existing pending shimmer', () => {
  const template = source.slice(0, source.indexOf('</template>\n\n<script'))
  const tail = template.slice(template.indexOf('<!-- One live tail node'), template.indexOf('<!-- 引用 hover'))
  assert.match(tail, /v-if="showAgentActivityIndicator \|\| childActivity"/)
  assert.match(tail, /class="tree-child tree-child-last streaming-loading-node"/)
  assert.match(tail, /role="status" aria-live="polite"/)
  assert.match(tail, /class="action-card action-pending"/)
  assert.match(tail, /<ChatTimelineIcon class="action-title-icon" name="lightbulb"/)
  assert.match(tail, /class="action-name"/)
  assert.match(template, /!showAgentActivityIndicator && !childActivity && index === lastStreamingTimelineEventIndex/)
  assert.doesNotMatch(template, /agent-child-activity|child-wait-spinner|child_wait/)
})

test('thinking resumes after child waiting and resolved approval', () => {
  const snippet = source.slice(source.indexOf('const hasPendingStreamingActivity ='), source.indexOf('const isStreamingTimelineEvent ='))
  const events = ref<any[]>([]), done = ref(false), wait = ref('finished'), answering = ref(false)
  const code = ts.transpileModule(`${snippet}\n({ showAgentActivityIndicator })`, {
    compilerOptions: { target: ts.ScriptTarget.ES2022, module: ts.ModuleKind.CommonJS },
  }).outputText
  const state = vm.runInNewContext(code, {
    computed, displayEvents: events, isSegmentDone: done, hasCollaborationTasks: ref(true),
    props: { ragMode: false }, hasAnswerStarted: answering, collaborationWait: wait,
    isThinkingActive: () => false,
    isUnresolvedCollaborationPrompt: (event: any) => event.type === 'tool_approval_required' && !event.resolved,
  })
  assert.equal(state.showAgentActivityIndicator.value, true)
  events.value = [{ type: 'tool_approval_required', resolved: true }]
  assert.equal(state.showAgentActivityIndicator.value, true)
  events.value[0].resolved = false
  assert.equal(state.showAgentActivityIndicator.value, false)
  events.value = []
  wait.value = 'waiting'
  assert.equal(state.showAgentActivityIndicator.value, false)
  wait.value = 'finished'
  answering.value = true
  assert.equal(state.showAgentActivityIndicator.value, false)
  answering.value = false
  done.value = true
  assert.equal(state.showAgentActivityIndicator.value, false)
})

test('a turn the learner stopped keeps its steps instead of taking the whole message down', (t) => {
  const { evaluate } = fixture(t)
  const part = (from: string, to: string) => source.slice(source.indexOf(from), source.indexOf(to))
  const route = { type: 'tool_call', tool_name: 'mastery_design_path', tool_call_id: 'route-1', pending: false, success: true }
  const code = [
    "import { computed, ref } from 'vue'",
    'const stream = ref<any[]>([])',
    'const done = ref(true)',
    'const props = { ragMode: false }',
    'const eventStream = computed(() => stream.value)',
    'const isConversationDone = computed(() => done.value)',
    'const isSegmentDone = computed(() => done.value)',
    'const timelineCompleted = isConversationDone',
    'const hasCollaborationTasks = ref(false)',
    "const hasAnswerStarted = computed(() => eventStream.value.some((e: any) => e.type === 'answer' && !e.superseded && e.content?.trim()))",
    "const finalContent = computed(() => hasAnswerStarted.value ? { type: 'answer' } : null)",
    'const hiddenThinkingEventIds = computed(() => new Set<string>())',
    'const hideApprovalFromTimeline = () => false',
    'const buildFullEventList = (events: any[]) => events',
    "const isMasteryRouteEvent = (event: any) => event?.tool_name === 'mastery_design_path'",
    part('const shouldShowCollapsedSteps =', '// Once the steps collapse'),
    part('const displayEvents =', 'const isPageLinkEvent ='),
    part('const pinnedAnswerEvent =', 'const pinnedPageLinks ='),
    part('const foregroundRouteEvents =', 'const showMasteryRouteInStep ='),
    part('const intermediateEvents = computed', '// Keep reasoning in the same compact timeline'),
    part('const intermediateStepsCount =', '// Number of reasoning rounds'),
    'export { stream, done, displayEvents, shouldShowCollapsedSteps, intermediateEvents, intermediateStepsCount, pinnedAnswerEvent, keptRouteEvents }',
  ].join('\n')
  const state = evaluate(code, { vue })

  const stopped = [
    { type: 'thinking', event_id: 'think-1', content: '先判一下这一题' },
    { type: 'tool_call', tool_name: 'mastery_grade', tool_call_id: 'grade-1', pending: false, success: true },
    { type: 'agent_complete' },
    { type: 'stop', reason: 'user_requested' },
  ]
  state.stream.value = stopped
  // The template reads this first; it must not be asked while it is being worked out.
  assert.deepEqual(Array.from(state.displayEvents.value), [])
  assert.equal(state.intermediateStepsCount.value, 2)
  assert.equal(state.shouldShowCollapsedSteps.value, true)
  assert.equal(state.pinnedAnswerEvent.value, null)
  assert.deepEqual(Array.from(state.keptRouteEvents.value), [])

  state.stream.value = [...stopped, { type: 'answer', content: '判完了', done: true }]
  assert.equal(state.pinnedAnswerEvent.value.content, '判完了')
  assert.deepEqual(Array.from(state.keptRouteEvents.value), [])
  assert.deepEqual(Array.from(state.displayEvents.value, (e: any) => e.type), ['answer'])

  state.stream.value = [route, { type: 'agent_complete' }, { type: 'stop', reason: 'user_requested' }]
  assert.equal(state.pinnedAnswerEvent.value, null)
  // With no answer to sit under, the route is what the turn had to show: it leaves the steps.
  // The stream wraps its events in reactive proxies, so the route is matched by its call id.
  const isRoute = (event: any) => event.tool_call_id === route.tool_call_id
  assert.equal(state.keptRouteEvents.value.length, 1)
  assert.ok(state.keptRouteEvents.value.every(isRoute))
  assert.ok(!state.intermediateEvents.value.some(isRoute))
  assert.equal(state.intermediateStepsCount.value, 0)
  assert.ok(state.displayEvents.value.some(isRoute))

  state.stream.value = [route, { type: 'thinking', event_id: 'think-2', content: '设计路线' }]
  state.done.value = false
  assert.equal(state.pinnedAnswerEvent.value, null)
  assert.deepEqual(Array.from(state.keptRouteEvents.value), [])
  assert.deepEqual(state.intermediateEvents.value.map((e: any) => e.type), ['tool_call', 'thinking'])
})
